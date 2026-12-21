package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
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
	connection struct {
		command *exec.Cmd
		input   io.WriteCloser
		stream  *plugin.Stream
	}
)

func (s *Service) launch(ctx context.Context, p installed) error {
	w := p.worker
	path, err := filepath.Abs(filepath.Join(w.dir, "bin", w.target))
	if err != nil {
		return err
	}
	if modeErr := os.Chmod(path, 0o700); modeErr != nil {
		return fmt.Errorf("prepare plugin: %w", modeErr)
	}
	cmd := &exec.Cmd{
		Path:   path,
		Args:   []string{path},
		Dir:    w.dir,
		Stderr: os.Stderr,
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return err
	}
	if startErr := cmd.Start(); startErr != nil {
		return fmt.Errorf("start plugin: %w", startErr)
	}
	ready := make(chan struct{}, 1)
	stream := &plugin.Stream{Writer: input}
	w.current.Store(&connection{command: cmd, input: input, stream: stream})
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
					_ = stream.Send(plugin.Message{Kind: "reply", Data: reply})
				}()
			default:
				if value, ok := w.calls.Load(msg.ID); ok {
					select {
					case value.(chan plugin.Message) <- msg:
					default:
					}
				}
			}
		})
		if readErr != nil {
			_ = cmd.Process.Kill()
		}
		if waitErr := cmd.Wait(); waitErr != nil || readErr != nil {
			slog.ErrorContext(s.deps.Context, "Plugin stopped", "pluginId", p.info.ID, "error", errors.Join(readErr, waitErr))
		}
	}()
	if sendErr := stream.Send(plugin.Message{Kind: "start", Invoke: &plugin.Context{Config: p.config}}); sendErr != nil {
		w.stop()
		return sendErr
	}
	select {
	case <-ready:
		return nil
	case <-w.done:
		return errors.New("plugin exited during startup")
	case <-ctx.Done():
		w.stop()
		return ctx.Err()
	case <-time.After(5 * time.Second):
		w.stop()
		return errors.New("plugin did not start in time")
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
	w.calls.Store(id, replies)
	defer w.calls.Delete(id)
	if err := conn.stream.Send(plugin.Message{Kind: "invoke", ID: id, Invoke: &call}); err != nil {
		return nil, errUnavailable
	}
	for {
		select {
		case <-ctx.Done():
			_ = conn.stream.Send(plugin.Message{Kind: "cancel", ID: id})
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
			if err := conn.stream.Send(plugin.Message{Kind: "reply", ID: id, Data: result}); err != nil {
				return nil, errUnavailable
			}
		}
	}
}
