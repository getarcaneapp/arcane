package cmdutil

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/coder/websocket"
	"github.com/spf13/cobra"

	kit "kit.getarcane.app"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/cli/v3/internal/output"
	"getarcane.dev/cli/v3/internal/runtime"
	"getarcane.dev/types/v3"
)

type (
	LogOptions struct {
		Tail       string
		Since      string
		Follow     bool
		Timestamps bool
	}

	LogStream struct {
		Edit func(*types.LogMessage)
		Path string
		Kind string
		LogOptions
	}

	LiveItem struct {
		Value any
		Row   []string
	}

	LiveSource struct {
		Subscription any
		Query        url.Values
		Parse        func([]byte) ([]LiveItem, error)
		Path         string
	}

	LiveSpec struct {
		Open         func(ctx context.Context, agentID string) (LiveSource, error)
		Empty        string
		Headers      []string
		WarmupFrames int
		Once         bool
	}

	liveView struct {
		cmd      *cobra.Command
		agents   []types.Environment
		latest   [][]LiveItem
		failures []error
		spec     LiveSpec
		mu       sync.Mutex
		merged   bool
	}
)

const LogKindProject = "project"

var errLiveDone = errors.New("one sample received")

func ReadStream(ctx context.Context, conn *websocket.Conn, handle func(websocket.MessageType, []byte) error) error {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close(websocket.StatusNormalClosure, "") })
	defer func() {
		if stop() {
			_ = conn.Close(websocket.StatusNormalClosure, "")
		}
	}()
	for {
		kind, data, err := conn.Read(context.WithoutCancel(ctx))
		if ctx.Err() != nil {
			return nil
		}
		if closed, ok := errors.AsType[websocket.CloseError](err); ok {
			if closed.Code == websocket.StatusNormalClosure || closed.Code == websocket.StatusNoStatusRcvd {
				return nil
			}
			return fmt.Errorf("stream closed by the server: %s", cmp.Or(closed.Reason, closed.Code.String()))
		}
		if err != nil {
			return fmt.Errorf("stream interrupted: %w", err)
		}
		if handleErr := handle(kind, data); handleErr != nil {
			return handleErr
		}
	}
}

func AddLogFlags(cmd *cobra.Command, opts *LogOptions) {
	cmd.Flags().BoolVarP(&opts.Follow, "follow", "f", false, "Keep streaming new lines until interrupted")
	cmd.Flags().StringVar(&opts.Tail, "tail", "100", "Number of recent lines to show, or all")
	cmd.Flags().StringVar(&opts.Since, "since", "", "Only show lines after a time (2026-01-02T15:04:05Z) or for a duration (10m)")
	cmd.Flags().BoolVarP(&opts.Timestamps, "timestamps", "t", false, "Show the time of each line")
}

func StreamLogs(cmd *cobra.Command, c *client.Client, spec LogStream) error {
	jsonMode := JSONOutputEnabled(cmd)
	structured := jsonMode || spec.Kind == LogKindProject || spec.Edit != nil
	conn, err := c.DialWebSocket(cmd.Context(), spec.Path, url.Values{
		"format":     {kit.Ternary(structured, "json", "text")},
		"follow":     {strconv.FormatBool(spec.Follow)},
		"tail":       {spec.Tail},
		"since":      {spec.Since},
		"timestamps": {strconv.FormatBool(spec.Timestamps)},
	})
	if err != nil {
		return fmt.Errorf("failed to stream %s logs: %w", spec.Kind, err)
	}
	failurePrefix := "Failed to stream " + spec.Kind + " logs: "
	var held string
	streamErr := ReadStream(cmd.Context(), conn, func(_ websocket.MessageType, data []byte) error {
		if !structured {
			if held != "" {
				if _, printErr := fmt.Fprintln(output.Stdout(), held); printErr != nil {
					return printErr
				}
				held = ""
			}
			line, isStderr := strings.CutPrefix(string(data), "[STDERR] ")
			if !isStderr && strings.HasPrefix(line, failurePrefix) {
				held = line
				return nil
			}
			_, printErr := fmt.Fprintln(kit.Ternary(isStderr, output.Stderr(), output.Stdout()), line)
			return printErr
		}
		var entry types.LogMessage
		if decodeErr := json.Unmarshal(data, &entry); decodeErr != nil {
			return fmt.Errorf("failed to decode %s log line: %w", spec.Kind, decodeErr)
		}
		if message, failed := strings.CutPrefix(entry.Message, failurePrefix); failed && entry.Level == "error" {
			return fmt.Errorf("failed to stream %s logs: %s", spec.Kind, message)
		}
		if spec.Edit != nil {
			spec.Edit(&entry)
		}
		if jsonMode && spec.Edit != nil {
			return PrintJSONLine(entry)
		}
		if jsonMode {
			_, printErr := fmt.Fprintln(output.Stdout(), string(data))
			return printErr
		}
		line := entry.Message
		if spec.Timestamps {
			line = entry.Timestamp + " " + line
		}
		if entry.Service != "" {
			line = entry.Service + " | " + line
		}
		_, printErr := fmt.Fprintln(kit.Ternary(entry.Level == "stderr", output.Stderr(), output.Stdout()), line)
		return printErr
	})
	if held != "" && cmd.Context().Err() == nil {
		return fmt.Errorf("failed to stream %s logs: %s", spec.Kind, strings.TrimPrefix(held, failurePrefix))
	}
	if held != "" {
		_, printErr := fmt.Fprintln(output.Stdout(), held)
		return printErr
	}
	if errors.Is(streamErr, io.EOF) {
		return nil
	}
	return streamErr
}

func RunLive(cmd *cobra.Command, c *client.Client, spec LiveSpec) error {
	view := &liveView{
		cmd:    cmd,
		spec:   spec,
		agents: []types.Environment{{ID: c.EnvID()}},
	}
	if app, _ := runtime.From(cmd.Context()); app.AllEnvironments() {
		environments, err := app.Environments(cmd.Context())
		if err != nil {
			return err
		}
		if len(environments) == 0 {
			return errors.New("no enabled agents available")
		}
		view.agents, view.merged = environments, true
	}
	view.latest = make([][]LiveItem, len(view.agents))
	view.failures = make([]error, len(view.agents))

	var group sync.WaitGroup
	for i, agent := range view.agents {
		group.Go(func() {
			err := followLive(cmd.Context(), c, agent.ID, spec, func(items []LiveItem) error { return view.publish(i, items) })
			if err != nil {
				view.fail(i, err)
			}
		})
	}
	group.Wait()
	idle := !slices.ContainsFunc(view.latest, func(items []LiveItem) bool { return len(items) > 0 })
	if (spec.Once || idle) && !JSONOutputEnabled(cmd) && cmd.Context().Err() == nil {
		if err := view.render(); err != nil {
			return err
		}
	}
	return errors.Join(view.failures...)
}

func (v *liveView) publish(agent int, items []LiveItem) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.latest[agent] = items
	if JSONOutputEnabled(v.cmd) {
		for _, item := range items {
			if err := PrintJSONLine(item.Value); err != nil {
				return err
			}
		}
		return nil
	}
	if v.spec.Once {
		return nil
	}
	if output.IsTerminal(output.Stdout()) {
		if _, err := fmt.Fprint(output.Stdout(), "\x1b[H\x1b[2J"); err != nil {
			return err
		}
	}
	if err := v.render(); err != nil {
		return err
	}
	for _, failure := range v.failures {
		if failure != nil {
			_, _ = fmt.Fprintln(output.Stderr(), failure)
		}
	}
	return nil
}

func (v *liveView) fail(agent int, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.latest[agent], v.failures[agent] = nil, err
	if v.merged {
		v.failures[agent] = fmt.Errorf("%s (%s): %w", cmp.Or(v.agents[agent].Name, v.agents[agent].ID), v.agents[agent].ID, err)
	}
}

func (v *liveView) render() error {
	headers := v.spec.Headers
	if v.merged {
		headers = slices.Concat([]string{"AGENT"}, headers)
	}
	var rows [][]string
	for i, items := range v.latest {
		for _, item := range items {
			row := item.Row
			if v.merged {
				row = slices.Concat([]string{cmp.Or(v.agents[i].Name, v.agents[i].ID)}, row)
			}
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 && errors.Join(v.failures...) == nil {
		output.Info("%s", v.spec.Empty)
		return nil
	}
	if len(rows) == 0 {
		return nil
	}
	return PrintTable(v.cmd, headers, rows)
}

func followLive(ctx context.Context, c *client.Client, agentID string, spec LiveSpec, publish func([]LiveItem) error) error {
	source, err := spec.Open(ctx, agentID)
	if err != nil {
		return err
	}
	if source.Path == "" {
		return nil
	}
	conn, err := c.DialWebSocket(ctx, source.Path, source.Query)
	if err != nil {
		return err
	}
	if source.Subscription != nil {
		body, marshalErr := json.Marshal(source.Subscription)
		if marshalErr != nil {
			return errors.Join(marshalErr, conn.CloseNow())
		}
		if writeErr := conn.Write(ctx, websocket.MessageText, body); writeErr != nil {
			return errors.Join(fmt.Errorf("failed to subscribe: %w", writeErr), conn.CloseNow())
		}
	}
	frames := 0
	streamErr := ReadStream(ctx, conn, func(_ websocket.MessageType, data []byte) error {
		items, parseErr := source.Parse(data)
		if parseErr != nil {
			return parseErr
		}
		frames++
		if spec.Once && frames <= spec.WarmupFrames {
			return nil
		}
		if publishErr := publish(items); publishErr != nil || !spec.Once {
			return publishErr
		}
		return errLiveDone
	})
	if errors.Is(streamErr, errLiveDone) {
		return nil
	}
	return streamErr
}
