package cmdutil

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"getarcane.dev/cli/v3/internal/client"
	clitypes "getarcane.dev/cli/v3/internal/types"
	"getarcane.dev/types/v3"
)

type (
	EventStreamSpec struct {
		Connected func() error
		Handle    func(types.StreamEvent) error
		Channel   string
		Limit     int
	}
)

func FollowEvents(ctx context.Context, c *client.Client, spec EventStreamSpec) error {
	c.SetTimeout(0)
	resp, err := c.Request(ctx, http.MethodGet, AppendQuery(clitypes.Stream(), url.Values{
		"channels": {spec.Channel},
		"limit":    {strconv.Itoa(spec.Limit)},
	}), nil, http.Header{"Accept": {"text/event-stream"}})
	if err != nil {
		return fmt.Errorf("failed to watch %s: %w", spec.Channel, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if statusErr := EnsureSuccessStatus(resp); statusErr != nil {
		return fmt.Errorf("failed to watch %s: %w", spec.Channel, statusErr)
	}
	if spec.Connected != nil {
		if connectedErr := spec.Connected(); connectedErr != nil {
			return connectedErr
		}
	}
	reader := bufio.NewReader(resp.Body)
	for {
		line, readErr := reader.ReadString('\n')
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(readErr, io.EOF) {
			return errors.New("the server closed the stream; run the command again to reconnect")
		}
		if readErr != nil {
			return fmt.Errorf("stream interrupted: %w", readErr)
		}
		data, found := strings.CutPrefix(line, "data:")
		if !found {
			continue
		}
		var event types.StreamEvent
		if decodeErr := json.Unmarshal([]byte(data), &event); decodeErr != nil {
			return fmt.Errorf("failed to decode stream event: %w", decodeErr)
		}
		if event.Channel != spec.Channel {
			continue
		}
		if handleErr := spec.Handle(event); handleErr != nil {
			if ctx.Err() != nil {
				return nil
			}
			return handleErr
		}
	}
}
