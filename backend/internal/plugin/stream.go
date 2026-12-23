package plugin

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"getarcane.dev/types/v3/plugin"
)

// serveAPI streams responses that do not fit in a plugin message.
func (s *Service) serveAPI(ctx context.Context, p installed) (*http.Server, error) {
	socket := filepath.Join(p.worker.dir, plugin.APISocket)
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := new(net.ListenConfig).Listen(ctx, "unix", socket)
	if err != nil {
		return nil, err
	}
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.streamOperation(w, r, p)
		}),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		if serveErr := server.Serve(listener); !errors.Is(serveErr, http.ErrServerClosed) {
			slog.ErrorContext(s.deps.Context, "Plugin API socket stopped", "pluginId", p.info.ID, "error", serveErr)
		}
	}()
	return server, nil
}

func (s *Service) streamOperation(w http.ResponseWriter, r *http.Request, p installed) {
	var input plugin.Request
	problem := failure(http.StatusForbidden, "invocation has ended")
	ctx, active := s.invocationContext(r.Header.Get("X-Arcane-Invocation"), p)
	if active {
		problem = nil
		if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, maxHookBody), &input); err != nil {
			problem = failure(http.StatusBadRequest, "invalid plugin request")
		}
	}
	var req *http.Request
	if problem == nil {
		streamCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(r.Context(), cancel)()
		req, problem = s.operationRequest(streamCtx, input)
	}
	if problem != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(problem["status"].(int))
		if err := json.MarshalWrite(w, problem["body"]); err != nil {
			slog.WarnContext(r.Context(), "Cannot write plugin API error", "pluginId", p.info.ID, "error", err)
		}
		return
	}
	s.api.Adapter().ServeHTTP(w, req)
}

// Invocation 0 belongs to Run and HTTP handlers, which use background permissions.
func (s *Service) invocationContext(raw string, p installed) (context.Context, bool) {
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return nil, false
	}
	if id == 0 {
		return s.backgroundContext(s.deps.Context, p), true
	}
	value, ok := p.worker.calls.Load(id)
	if !ok {
		return nil, false
	}
	call := value.(pendingCall)
	return call.ctx, call.allowed
}
