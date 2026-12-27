package ws

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/ws"
	"getarcane.dev/types/v3"
)

type (
	wsLogStream struct {
		hub             *ws.Hub
		cancel          context.CancelFunc
		firstSubscriber chan struct{}
		format          string
		key             string
		refs            int
		done            bool
		seq             atomic.Uint64
	}

	logStreamParams struct {
		format  string
		stream  types.LogStreamOptions
		batched bool
	}
)

const serviceLogTaskDetail = "com.docker.swarm.task.id="

func (h *WebSocketHandler) getOrCreateLogStream(key string, create func(onEmpty func(*wsLogStream)) *wsLogStream) *wsLogStream {
	h.logStreamsMu.Lock()
	defer h.logStreamsMu.Unlock()

	if stream, ok := h.logStreams[key]; ok {
		if !stream.done {
			stream.refs++
			return stream
		}
	}

	stream := create(func(stream *wsLogStream) {
		h.releaseLogStream(key, stream, true)
	})
	stream.key = key
	stream.refs = 1
	h.logStreams[key] = stream
	return stream
}

func (h *WebSocketHandler) releaseLogStream(key string, stream *wsLogStream, done bool) {
	var cancel context.CancelFunc

	h.logStreamsMu.Lock()
	if done {
		stream.done = true
	} else {
		stream.refs = max(stream.refs-1, 0)
	}
	if stream.refs == 0 {
		if current, ok := h.logStreams[key]; ok && current == stream {
			delete(h.logStreams, key)
		}
		cancel, stream.cancel = stream.cancel, nil
	}
	h.logStreamsMu.Unlock()

	if cancel != nil {
		cancel()
	}
}

func parseLogStreamParams(c *echo.Context) logStreamParams {
	return logStreamParams{
		stream: types.LogStreamOptions{
			Tail:       cmp.Or(c.QueryParam("tail"), "100"),
			Since:      c.QueryParam("since"),
			Follow:     cmp.Or(c.QueryParam("follow"), "true") == "true",
			Timestamps: c.QueryParam("timestamps") == "true",
		},
		format:  cmp.Or(c.QueryParam("format"), "text"),
		batched: c.QueryParam("batched") == "true",
	}
}

func (h *WebSocketHandler) serveLogStream(
	c *echo.Context,
	kind, resourceID string,
	params logStreamParams,
	hubBuilder func(streamKey string, onEmpty func(*wsLogStream)) *wsLogStream,
) {
	conn, unregister, ok := h.acceptWS(c, kind, resourceID)
	if !ok {
		return
	}

	streamKey := strings.Join([]string{
		c.Param("id"),
		kind,
		resourceID,
		params.format,
		strconv.FormatBool(params.batched),
		strconv.FormatBool(params.stream.Follow),
		params.stream.Tail,
		params.stream.Since,
		c.QueryParam("resume"),
		strconv.FormatBool(params.stream.Timestamps),
	}, "|")
	stream := h.getOrCreateLogStream(streamKey, func(onEmpty func(*wsLogStream)) *wsLogStream {
		return hubBuilder(streamKey, onEmpty)
	})
	release := func() {
		unregister()
		h.releaseLogStream(streamKey, stream, false)
	}
	// The hub owns connection cleanup, so it outlives the request and ends with the app.
	if !ws.ServeClientWithOnRemove(h.ctx, stream.hub, conn, release) {
		slog.DebugContext(c.Request().Context(), "log stream hub stopped before client registration", "streamKey", streamKey)
		_ = conn.CloseNow()
		release()
	}
}

func broadcastLogStreamError(ctx context.Context, label, resourceID, format string, err error, ls *wsLogStream) {
	slog.WarnContext(ctx, "log stream failed", "kind", label, "resourceId", resourceID, "error", err)
	errorPrefix := "Failed to stream " + label + " logs: "

	if format == "json" {
		msg := types.LogMessage{
			Seq:       ls.seq.Add(1),
			Level:     "error",
			Message:   errorPrefix + err.Error(),
			Service:   "arcane",
			Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		}
		if b, marshalErr := json.Marshal(msg); marshalErr == nil {
			ls.hub.Broadcast(b)
		}
		return
	}

	ls.hub.Broadcast([]byte(errorPrefix + err.Error()))
}

func (h *WebSocketHandler) ProjectLogs(c *echo.Context) error {
	projectID, ok, err := requireWSParam(c, "projectId", "Project ID")
	if !ok {
		return err
	}
	if ps, _ := middleware.PermissionsFromContext(c.Request().Context()); !ps.AllowsResource(authz.PermProjectsLogs, c.Param("id"), authz.ResourceTypeProject, projectID) {
		return c.JSON(http.StatusForbidden, map[string]any{"success": false, "error": "permission denied: " + authz.PermProjectsLogs})
	}

	streamLogs := h.projectLogStreamer
	if streamLogs == nil {
		streamLogs = h.projectService.StreamProjectLogs
	}

	params := parseLogStreamParams(c)
	if resume := c.QueryParam("resume"); resume != "" {
		if decodeErr := json.Unmarshal([]byte(resume), &params.stream.SinceBySource); decodeErr != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "Invalid project log cursors")
		}
		for _, since := range params.stream.SinceBySource {
			if _, parseErr := time.Parse(time.RFC3339Nano, since); parseErr != nil {
				return echo.NewHTTPError(http.StatusBadRequest, "Invalid project log timestamp")
			}
		}
	}
	h.serveLogStream(c, types.WSKindProjectLogs, projectID, params, func(streamKey string, onEmpty func(*wsLogStream)) *wsLogStream {
		return h.startLogHub(
			streamKey,
			projectID,
			"project",
			params,
			streamLogs,
			func(line string) types.LogMessage {
				level, service, message, timestamp := ws.NormalizeProjectLine(line)
				return types.LogMessage{
					Level:     level,
					Message:   message,
					Service:   service,
					Timestamp: timestamp,
				}
			},
			func(line string) string {
				_, _, message, _ := ws.NormalizeProjectLine(line)
				return message
			},
			onEmpty,
		)
	})
	return nil
}

func normalizeContainerLogMessage(line string) types.LogMessage {
	level, message, timestamp := ws.NormalizeContainerLine(line)
	return types.LogMessage{
		Level:     level,
		Message:   message,
		Timestamp: timestamp,
	}
}

func (h *WebSocketHandler) startLogHub(
	key, resourceID, label string,
	params logStreamParams,
	stream func(context.Context, string, chan<- string, types.LogStreamOptions) error,
	normalizeJSON func(string) types.LogMessage,
	normalizeText func(string) string,
	onEmptyHook func(*wsLogStream),
) *wsLogStream {
	ctx, cancel := context.WithCancel(h.ctx) //nolint:gosec // Cancel is stored on the stream and runs on idle teardown.
	ls := &wsLogStream{
		hub:             ws.NewHub(1024),
		firstSubscriber: make(chan struct{}),
		format:          params.format,
		key:             key,
		cancel:          cancel,
	}
	ls.hub.SetOnFirstClient(func() {
		close(ls.firstSubscriber)
	})
	go ls.hub.Run(ctx)

	ls.hub.SetOnEmpty(func() {
		if onEmptyHook != nil {
			onEmptyHook(ls)
		}
		slog.DebugContext(ctx, "client disconnected, cleaning up log hub", "kind", label, "resourceId", resourceID)
	})

	lines := h.startLogSource(ctx, cancel, key, resourceID, label, params, stream, ls)
	startLogForwarders(ctx, ls, lines, params, normalizeJSON, normalizeText)

	return ls
}

func (h *WebSocketHandler) startLogSource(
	ctx context.Context,
	cancel context.CancelFunc,
	key, resourceID, label string,
	params logStreamParams,
	stream func(context.Context, string, chan<- string, types.LogStreamOptions) error,
	ls *wsLogStream,
) <-chan string {
	lines := make(chan string, 256)
	go func() {
		defer close(lines)
		// The Docker log stream is only started once someone is listening.
		select {
		case <-ctx.Done():
			return
		case <-ls.firstSubscriber:
		}

		if err := stream(ctx, resourceID, lines, params.stream); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return
			}

			h.releaseLogStream(key, ls, true)
			broadcastLogStreamError(ctx, label, resourceID, params.format, err, ls)
			time.AfterFunc(streamEndDrainGrace, cancel)
			return
		}

		if ctx.Err() == nil {
			h.releaseLogStream(key, ls, true)
			time.AfterFunc(streamEndDrainGrace, cancel)
		}
	}()

	return lines
}

func startLogForwarders(
	ctx context.Context,
	ls *wsLogStream,
	lines <-chan string,
	params logStreamParams,
	normalizeJSON func(string) types.LogMessage,
	normalizeText func(string) string,
) {
	if params.format == "json" {
		messages := mapLogLines(ctx, lines, func(line string) types.LogMessage {
			message := normalizeJSON(line)
			return types.LogMessage{
				Seq:         ls.seq.Add(1),
				Level:       message.Level,
				Message:     message.Message,
				Timestamp:   cmp.Or(message.Timestamp, time.Now().UTC().Format(time.RFC3339Nano)),
				Service:     message.Service,
				ContainerID: message.ContainerID,
			}
		})

		if params.batched {
			go ws.ForwardLogJSONBatched(ctx, ls.hub, messages, 50, 400*time.Millisecond)
		} else {
			go ws.ForwardLogJSON(ctx, ls.hub, messages)
		}

		return
	}

	textLines := lines
	if normalizeText != nil {
		textLines = mapLogLines(ctx, lines, normalizeText)
	}
	go ws.ForwardLines(ctx, ls.hub, textLines)
}

func mapLogLines[T any](ctx context.Context, lines <-chan string, transform func(string) T) <-chan T {
	mapped := make(chan T, 256)
	go func() {
		defer close(mapped)
		for {
			select {
			case <-ctx.Done():
				return
			case line, ok := <-lines:
				if !ok {
					return
				}

				select {
				case <-ctx.Done():
					return
				case mapped <- transform(line):
				}
			}
		}
	}()

	return mapped
}

func (h *WebSocketHandler) ContainerLogs(c *echo.Context) error {
	containerID, ok, err := requireWSParam(c, "containerId", "Container ID")
	if !ok {
		return err
	}
	if accessErr := h.containerService.CheckContainerAccess(c.Request().Context(), c.Param("id"), authz.PermContainersLogs, containerID); accessErr != nil {
		return c.JSON(http.StatusForbidden, map[string]any{"success": false, "error": "permission denied: " + authz.PermContainersLogs})
	}

	streamLogs := h.containerLogStreamer
	if streamLogs == nil {
		streamLogs = h.containerService.StreamLogs
	}

	params := parseLogStreamParams(c)
	h.serveLogStream(c, types.WSKindContainerLogs, containerID, params, func(streamKey string, onEmpty func(*wsLogStream)) *wsLogStream {
		return h.startLogHub(
			streamKey,
			containerID,
			"container",
			params,
			streamLogs,
			normalizeContainerLogMessage,
			nil,
			onEmpty,
		)
	})
	return nil
}

func (h *WebSocketHandler) serviceLogNormalizers(serviceID string) (func(string) types.LogMessage, func(string) string) {
	names := map[string]string{}
	normalizeJSON := func(line string) types.LogMessage {
		message := normalizeContainerLogMessage(line)
		details, text, _ := strings.Cut(message.Message, " ")
		_, taskID, found := strings.Cut(details, serviceLogTaskDetail)
		if !found {
			return message
		}
		taskID, _, _ = strings.Cut(taskID, ",")
		if _, known := names[taskID]; !known {
			names[taskID] = taskID[:min(len(taskID), 12)]
			taskNames, err := h.swarmService.ServiceTaskNames(h.ctx, serviceID)
			if err != nil {
				slog.DebugContext(h.ctx, "Could not read the task names of a service", "serviceId", serviceID, "error", err)
			}
			maps.Copy(names, taskNames)
		}
		return types.LogMessage{
			Level:     message.Level,
			Message:   text,
			Service:   names[taskID],
			Timestamp: message.Timestamp,
		}
	}
	normalizeText := func(line string) string {
		details, _, _ := strings.Cut(normalizeContainerLogMessage(line).Message, " ")
		if !strings.Contains(details, serviceLogTaskDetail) {
			return line
		}
		before, after, _ := strings.Cut(line, details)
		return before + strings.TrimPrefix(after, " ")
	}
	return normalizeJSON, normalizeText
}

func (h *WebSocketHandler) ServiceLogs(c *echo.Context) error {
	serviceID, ok, err := requireWSParam(c, "serviceId", "Service ID")
	if !ok {
		return err
	}

	params := parseLogStreamParams(c)
	normalizeJSON, normalizeText := h.serviceLogNormalizers(serviceID)
	h.serveLogStream(c, types.WSKindServiceLogs, serviceID, params, func(streamKey string, onEmpty func(*wsLogStream)) *wsLogStream {
		return h.startLogHub(
			streamKey,
			serviceID,
			"service",
			params,
			h.swarmService.StreamServiceLogs,
			normalizeJSON,
			normalizeText,
			onEmpty,
		)
	})
	return nil
}
