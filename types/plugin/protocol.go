package plugin

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
)

// The plugin and host exchange one JSON message per line. ID scopes API calls
// and cancellation to the invocation that owns them. Zero belongs to Run.
type (
	Message struct {
		Data      map[string]any `json:"data"`
		Request   *Request       `json:"request,omitempty"`
		Invoke    *Context       `json:"invoke,omitempty"`
		Kind      string         `json:"kind"`
		Socket    string         `json:"socket,omitempty"`
		ID        uint64         `json:"id"`
		RequestID uint64         `json:"requestId,omitzero"`
	}
	Stream struct {
		Writer io.Writer
		mu     sync.Mutex
	}
	session struct {
		stream  *Stream
		cancel  context.CancelFunc
		replies sync.Map
		next    atomic.Uint64
		id      uint64
		mu      sync.Mutex
	}
)

func (s *Stream) Send(m Message) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.Writer.Write(append(data, '\n'))
	return err
}

func Receive(input io.Reader, handle func(Message)) error {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(nil, 8<<20)
	for scanner.Scan() {
		var msg Message
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			return err
		}
		handle(msg)
	}
	return scanner.Err()
}

func (c Context) Call(r Request) (any, error) {
	s := c.session
	// The host answers one request at a time per invocation. Run and HTTP handlers have no such limit.
	if s.id != 0 {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	if err := c.Err(); err != nil {
		return nil, err
	}
	// A cancelled call can still receive a reply while the invocation retries.
	requestID := s.next.Add(1)
	reply := make(chan map[string]any, 1)
	s.replies.Store(requestID, reply)
	defer s.replies.Delete(requestID)
	if err := s.stream.Send(Message{Kind: "request", ID: s.id, RequestID: requestID, Request: &r}); err != nil {
		return nil, err
	}
	select {
	case <-c.Done():
		return nil, c.Err()
	case response := <-reply:
		status, _ := response["status"].(float64)
		if status >= 400 {
			body, _ := response["body"].(map[string]any)
			for _, key := range []string{"detail", "message"} {
				if msg, ok := body[key].(string); ok {
					return nil, fmt.Errorf("%s: %s", r.Operation, msg)
				}
			}
			return nil, fmt.Errorf("%s: HTTP %.0f", r.Operation, status)
		}
		return response["body"], nil
	}
}

func (c Context) Progress(percent int, message string) error {
	_, err := c.Call(Request{Operation: "activity.progress", Progress: &Progress{Percent: percent, Message: message}})
	return err
}

func serve(p Plugin, hooks map[string]Handler) error {
	root, stop := context.WithCancel(context.Background()) //nolint:forbidigo // Root of the standalone plugin process.
	defer stop()
	stream := &Stream{Writer: os.Stdout}
	var sessions sync.Map
	var workers sync.WaitGroup
	err := Receive(os.Stdin, func(msg Message) {
		switch msg.Kind {
		case "cancel", "reply":
			if raw, ok := sessions.Load(msg.ID); ok {
				active := raw.(*session)
				if msg.Kind == "cancel" {
					active.cancel()
				} else if reply, found := active.replies.LoadAndDelete(msg.RequestID); found {
					reply.(chan map[string]any) <- msg.Data
				}
			}
		case "start":
			active := &session{stream: stream, cancel: stop}
			sessions.Store(msg.ID, active)
			//exhaustruct:enforce
			ctx := Context{
				Context: root,
				session: active,
				Config:  msg.Invoke.Config,
				Params:  msg.Invoke.Params,
				Method:  msg.Invoke.Method,
				Hook:    msg.Invoke.Hook,
				Result:  make(map[string]any),
			}
			// Setup can call Arcane, and only this reader delivers the replies.
			workers.Go(func() {
				if err := p.start(ctx, msg.Socket); err != nil && ctx.Err() == nil {
					panic(err)
				}
			})
		case "invoke":
			fn := p.Commands[msg.Invoke.Method]
			if msg.Invoke.Hook != "" {
				fn = hooks[msg.Invoke.Method]
			}
			ctx, cancel := context.WithCancel(root)
			active := &session{id: msg.ID, stream: stream, cancel: cancel}
			sessions.Store(msg.ID, active)
			workers.Go(func() {
				defer sessions.Delete(msg.ID)
				defer cancel()
				//exhaustruct:enforce
				Context{
					Context: ctx,
					session: active,
					Config:  msg.Invoke.Config,
					Params:  msg.Invoke.Params,
					Method:  msg.Invoke.Method,
					Hook:    msg.Invoke.Hook,
					Result:  make(map[string]any),
				}.dispatch(fn, msg)
			})
		}
	})
	stop()
	workers.Wait()
	return err
}

func (p Plugin) start(ctx Context, socket string) error {
	if p.HTTP != nil && socket != "" {
		if err := p.HTTP(ctx, socket); err != nil {
			return err
		}
	}
	if err := ctx.session.stream.Send(Message{Kind: "ready"}); err != nil {
		return err
	}
	if p.Run == nil {
		return nil
	}
	return p.Run(ctx)
}

func (c Context) dispatch(fn Handler, msg Message) {
	var runErr error
	if fn == nil {
		runErr = errors.New("unknown plugin command")
	} else {
		runErr = fn(c)
	}
	result := c.Result
	if runErr != nil {
		result = map[string]any{"error": runErr.Error()}
	}
	if err := c.session.stream.Send(Message{Kind: "result", ID: msg.ID, Data: result}); err != nil {
		panic(err)
	}
}
