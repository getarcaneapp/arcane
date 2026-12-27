package ws

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/labstack/echo/v5"

	containerInternal "getarcane.dev/arcane/v3/internal/container"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/ws"
	"getarcane.dev/types/v3"
)

type (
	terminalWriter struct {
		ctx  context.Context
		conn *websocket.Conn
	}

	execWriter struct {
		ctx    context.Context
		conn   *websocket.Conn
		window chan struct{}
		stream byte
	}
)

func (w terminalWriter) Write(data []byte) (int, error) {
	if err := w.conn.Write(w.ctx, websocket.MessageBinary, data); err != nil {
		return 0, fmt.Errorf("websocket write: %w", err)
	}
	return len(data), nil
}

func (w execWriter) Write(data []byte) (int, error) {
	select {
	case w.window <- struct{}{}:
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	}
	if err := w.conn.Write(w.ctx, websocket.MessageBinary, append([]byte{w.stream}, data...)); err != nil {
		return 0, fmt.Errorf("websocket write: %w", err)
	}
	return len(data), nil
}

func (h *WebSocketHandler) ContainerTerminal(c *echo.Context) error {
	containerID, ok, err := requireWSParam(c, "containerId", "Container ID")
	if !ok {
		return err
	}
	if accessErr := h.containerService.CheckContainerAccess(c.Request().Context(), c.Param("id"), authz.PermContainersExec, containerID); accessErr != nil {
		return c.JSON(http.StatusForbidden, map[string]any{"success": false, "error": "permission denied: " + authz.PermContainersExec})
	}

	conn, unregister, ok := h.acceptWS(c, types.WSKindContainerExec, containerID)
	if !ok {
		return nil
	}
	defer unregister()
	defer func() { _ = conn.CloseNow() }()
	// Allow large terminal pastes; coder/websocket's default limit is 32KB.
	conn.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancelCause(c.Request().Context())
	defer cancel(nil)
	started := time.Now()
	go ws.KeepAlive(ctx, func() { cancel(errors.New("websocket ping failed")) }, conn)
	isExec := strings.HasSuffix(c.Path(), "/exec")
	session, err := h.openTerminal(ctx, c, conn, containerID)
	if err != nil && isExec {
		closeExec(ctx, conn, containerID, "", started, 1, err)
		return nil
	}
	if err != nil {
		wctx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		_ = conn.Write(wctx, websocket.MessageText, []byte(err.Error()+"\r\n"))
		closeTerminal(ctx, conn, containerID, "", started, err)
		return nil
	}
	cleanup := func() {
		cleanupCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		if closeErr := session.Close(cleanupCtx); closeErr != nil { //nolint:contextcheck
			slog.WarnContext(ctx, "Failed to clean up terminal session", "execId", session.ExecID, "error", closeErr)
		}
	}
	defer cleanup()
	stopCleanup := context.AfterFunc(ctx, cleanup)
	defer stopCleanup()
	if isExec {
		window := make(chan struct{}, types.ContainerExecWindow)
		go h.pipeExecInput(ctx, cancel, conn, session, window)
		exitCode, waitErr := session.Wait(ctx,
			execWriter{ctx: ctx, conn: conn, window: window, stream: types.ContainerExecStdout},
			execWriter{ctx: ctx, conn: conn, window: window, stream: types.ContainerExecStderr})
		closeExec(ctx, conn, containerID, session.ExecID, started, exitCode, waitErr)
		return nil
	}
	go h.pipeTerminalInput(ctx, cancel, conn, session)
	output := terminalWriter{ctx: ctx, conn: conn}
	cause := session.CopyOutput(output, output)
	if ctxCause := context.Cause(ctx); ctxCause != nil {
		cause = ctxCause
	}
	closeTerminal(ctx, conn, containerID, session.ExecID, started, cause)
	return nil
}

func (h *WebSocketHandler) openTerminal(ctx context.Context, c *echo.Context, conn *websocket.Conn, containerID string) (*containerInternal.TerminalSession, error) {
	switch {
	case strings.HasSuffix(c.Path(), "/attach"):
		return h.containerService.AttachContainer(ctx, containerID)
	case strings.HasSuffix(c.Path(), "/exec"):
		readCtx, stop := context.WithTimeout(ctx, 30*time.Second)
		defer stop()
		_, body, err := conn.Read(readCtx)
		if err != nil {
			return nil, fmt.Errorf("failed to read the command: %w", err)
		}
		var request types.ContainerExecRequest
		if json.Unmarshal(body, &request) != nil || len(request.Command) == 0 && request.Shell == "" {
			return nil, errors.New("a command or a shell is required")
		}
		return h.containerService.StartExec(ctx, containerID, containerInternal.ExecOptions{
			Shell:   request.Shell,
			User:    request.User,
			Command: request.Command,
			Cols:    request.Cols,
			Rows:    request.Rows,
			TTY:     request.TTY,
		})
	}
	cols, _ := strconv.ParseUint(c.QueryParam("cols"), 10, 16)
	rows, _ := strconv.ParseUint(c.QueryParam("rows"), 10, 16)
	return h.containerService.StartExec(ctx, containerID, containerInternal.ExecOptions{
		Shell: c.QueryParam("shell"),
		User:  c.QueryParam("user"),
		Cols:  uint(cols),
		Rows:  uint(rows),
		TTY:   true,
	})
}

func closeExec(ctx context.Context, conn *websocket.Conn, containerID, execID string, started time.Time, exitCode int, cause error) {
	disconnected := ctx.Err() != nil
	if !disconnected {
		result := types.ContainerExecResult{
			Type:     types.ContainerExecTypeExit,
			ExitCode: exitCode,
		}
		if cause != nil {
			result.Error = cause.Error()
		}
		if err := writeWSJSON(ctx, conn, result); err != nil {
			slog.DebugContext(ctx, "Failed to send the exit code of a container command", "execId", execID, "error", err)
		}
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}
	slog.InfoContext(ctx, "Container command ended",
		"containerId", containerID,
		"execId", execID,
		"exitCode", exitCode,
		"disconnected", disconnected,
		"duration", time.Since(started),
	)
}

func (h *WebSocketHandler) pipeExecInput(ctx context.Context, cancel context.CancelCauseFunc, conn *websocket.Conn, session *containerInternal.TerminalSession, window <-chan struct{}) {
	input := make(chan []byte, types.ContainerExecWindow)
	defer close(input)
	go func() {
		for data := range input {
			if data == nil {
				_ = session.CloseInput()
				continue
			}
			_, _ = session.Stdin.Write(data)
			_ = writeWSJSON(ctx, conn, types.ContainerExecControl{Type: types.ContainerExecTypeAck})
		}
	}()
	for {
		msgType, data, err := conn.Read(ctx)
		if err != nil {
			cancel(fmt.Errorf("websocket read: %w", err))
			return
		}
		var control types.ContainerExecControl
		if msgType == websocket.MessageText {
			_ = json.Unmarshal(data, &control)
		}
		switch control.Type {
		case types.ContainerExecTypeEOF:
			data = nil
		case types.ContainerExecTypeAck:
			select {
			case <-window:
			default:
			}
			continue
		case types.ContainerExecTypeResize:
			if resizeErr := h.containerService.ResizeTerminal(ctx, session, control.Cols, control.Rows); resizeErr != nil {
				slog.DebugContext(ctx, "Failed to resize terminal", "execId", session.ExecID, "error", resizeErr)
			}
			continue
		default:
			if msgType == websocket.MessageText {
				continue
			}
		}
		select {
		case input <- data:
		case <-ctx.Done():
			return
		}
	}
}

func closeTerminal(ctx context.Context, conn *websocket.Conn, containerID, execID string, started time.Time, cause error) {
	status, reason, level := websocket.StatusNormalClosure, "shell exited", slog.LevelInfo
	if execID == "" {
		reason = "detached"
	}
	switch {
	case cause == nil:
	case ws.IsExpectedClose(cause):
		reason, level = "", slog.LevelDebug
	case errors.Is(cause, context.Canceled):
		status, reason = websocket.StatusGoingAway, "server shutting down"
	default:
		status, reason, level = websocket.StatusInternalError, cause.Error(), slog.LevelWarn
	}
	if len(reason) > 123 {
		reason = reason[:123]
	}
	closeErr := conn.Close(status, reason)
	slog.Log(ctx, level, "Container terminal session ended",
		"containerId", containerID,
		"execId", execID,
		"status", int(status),
		"reason", reason,
		"cause", cause,
		"duration", time.Since(started),
		"closeError", closeErr,
	)
}

func (h *WebSocketHandler) pipeTerminalInput(ctx context.Context, cancel context.CancelCauseFunc, conn *websocket.Conn, session *containerInternal.TerminalSession) {
	for {
		msgType, data, err := conn.Read(ctx)
		if err != nil {
			cancel(fmt.Errorf("websocket read: %w", err))
			return
		}
		var control struct {
			Type string `json:"type"`
			Cols uint   `json:"cols"`
			Rows uint   `json:"rows"`
		}
		if msgType == websocket.MessageText && json.Unmarshal(data, &control) == nil && control.Type == "resize" {
			if resizeErr := h.containerService.ResizeTerminal(ctx, session, control.Cols, control.Rows); resizeErr != nil {
				slog.DebugContext(ctx, "Failed to resize terminal", "execId", session.ExecID, "error", resizeErr)
			}
			continue
		}
		if _, writeErr := session.Stdin.Write(data); writeErr != nil {
			cancel(fmt.Errorf("terminal input write: %w", writeErr))
			return
		}
	}
}
