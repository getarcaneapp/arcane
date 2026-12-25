package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/types/v3/plugin"
)

type (
	process struct {
		current atomic.Pointer[connection]
		calls   sync.Map
		done    chan struct{}
		dir     string
		target  string
		next    atomic.Uint64
	}
	pendingCall struct {
		ctx     context.Context //nolint:containedctx // Streamed requests borrow the grants and lifetime of their invocation.
		replies chan plugin.Message
		allowed bool // Sign-in hooks cannot call Arcane.
	}
	connection struct {
		command *exec.Cmd
		input   io.WriteCloser
		http    *http.Transport
		stream  *plugin.Stream
		writing chan struct{}
	}
)

func (c *connection) send(ctx context.Context, msg plugin.Message) error {
	writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case c.writing <- struct{}{}:
		defer func() { <-c.writing }()
	case <-writeCtx.Done():
		return writeCtx.Err()
	}
	if err := writeCtx.Err(); err != nil {
		return err
	}
	writeCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// A partial JSON frame cannot be resumed safely. Stop the stalled reader.
	stop := context.AfterFunc(writeCtx, func() {
		_ = c.command.Process.Kill()
		_ = c.input.Close()
	})
	err := c.stream.Send(msg)
	if !stop() {
		return writeCtx.Err()
	}
	return err
}

func (s *Service) launch(ctx context.Context, p installed) error {
	w := p.worker
	path, err := filepath.Abs(filepath.Join(w.dir, "bin", w.target))
	if err != nil {
		return err
	}
	if modeErr := os.Chmod(path, 0o700); modeErr != nil {
		return fmt.Errorf("prepare plugin: %w", modeErr)
	}
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return !slices.Contains([]string{"PATH", "HOME", "TMPDIR", "TZ", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR"}, strings.ToUpper(name))
	})
	transport, socket, err := s.httpSocket(p)
	if err != nil {
		return err
	}
	output, sink := io.Pipe()
	cmd := &exec.Cmd{
		Path:   path,
		Args:   []string{path},
		Env:    env,
		Dir:    w.dir,
		Stdout: sink,
		Stderr: os.Stderr,
		// A child of the plugin can keep stdout open after the plugin exits.
		WaitDelay: time.Second,
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	api, err := s.serveAPI(ctx, p)
	if err != nil {
		return fmt.Errorf("open plugin API socket: %w", err)
	}
	if startErr := cmd.Start(); startErr != nil {
		_ = api.Close()
		return fmt.Errorf("start plugin: %w", startErr)
	}
	ready := make(chan struct{}, 1)
	conn := &connection{
		command: cmd,
		input:   input,
		http:    transport,
		stream:  &plugin.Stream{Writer: input},
		writing: make(chan struct{}, 1),
	}
	w.current.Store(conn)
	exited := make(chan error, 1)
	go func() {
		waitErr := cmd.Wait()
		_ = sink.Close()
		exited <- waitErr
	}()
	go func() {
		defer close(w.done)
		defer w.current.Store(nil)
		readErr := plugin.Receive(output, func(msg plugin.Message) {
			switch {
			case msg.Kind == "ready":
				select {
				case ready <- struct{}{}:
				default:
				}
			case msg.ID == 0 && msg.Request != nil:
				go func() {
					runCtx := s.backgroundContext(s.deps.Context, p)
					reply := s.request(runCtx, p.info.ID, *msg.Request, "")
					_ = conn.send(runCtx, plugin.Message{Kind: "reply", RequestID: msg.RequestID, Data: reply})
				}()
			default:
				if value, ok := w.calls.Load(msg.ID); ok {
					select {
					case value.(pendingCall).replies <- msg:
					default:
					}
				}
			}
		})
		if readErr != nil {
			_ = cmd.Process.Kill()
		}
		_ = api.Close()
		_ = output.Close()
		if waitErr := <-exited; waitErr != nil || readErr != nil {
			slog.ErrorContext(s.deps.Context, "Plugin stopped", "pluginId", p.info.ID, "error", errors.Join(readErr, waitErr))
		}
	}()
	startup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if sendErr := conn.send(startup, plugin.Message{Kind: "start", Socket: socket, Invoke: &plugin.Context{Config: p.config}}); sendErr != nil {
		w.stop()
		return sendErr
	}
	select {
	case <-ready:
		return nil
	case <-w.done:
		return errors.New("plugin exited during startup")
	case <-startup.Done():
		w.stop()
		return startup.Err()
	}
}

func (w *process) stop() {
	conn := w.current.Load()
	if conn == nil {
		return
	}
	_ = conn.input.Close()
	select {
	case <-w.done:
	case <-time.After(3 * time.Second):
		_ = conn.command.Process.Kill()
		<-w.done
	}
}

func (s *Service) execute(ctx context.Context, p installed, call plugin.Context, activityID string) (map[string]any, error) {
	w := p.worker
	conn := w.current.Load()
	if conn == nil {
		return nil, errUnavailable
	}
	id := w.next.Add(1)
	replies := make(chan plugin.Message, 1)
	w.calls.Store(id, pendingCall{ctx: ctx, replies: replies, allowed: call.Hook != signInHook})
	defer w.calls.Delete(id)
	if err := conn.send(ctx, plugin.Message{Kind: "invoke", ID: id, Invoke: &call}); err != nil {
		return nil, common.Classify(common.ErrUnavailable, err)
	}
	defer func() {
		if ctx.Err() != nil {
			go func() { _ = conn.send(context.WithoutCancel(ctx), plugin.Message{Kind: "cancel", ID: id}) }()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-w.done:
			return nil, common.Classify(common.ErrUnavailable, errors.New("plugin exited"))
		case msg := <-replies:
			if msg.Kind == "result" {
				if message, _ := msg.Data["error"].(string); message != "" && (call.Hook != "" || activityID != "") {
					return nil, errors.New(message)
				}
				return msg.Data, nil
			}
			if msg.Request == nil {
				return nil, errors.New("invalid plugin message")
			}
			result := failure(403, "bridge unavailable during sign-in")
			if call.Hook != signInHook {
				result = s.request(ctx, p.info.ID, *msg.Request, activityID)
			}
			if err := conn.send(ctx, plugin.Message{Kind: "reply", ID: id, RequestID: msg.RequestID, Data: result}); err != nil {
				return nil, common.Classify(common.ErrUnavailable, err)
			}
		}
	}
}
