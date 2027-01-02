package standby

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"kit.getarcane.app/concurrency"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/types/v3"
)

func Wait(ctx context.Context, cfg *config.Config) (*Lock, error) {
	lock, err := NewLock(cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	var server *http.Server
	defer func() {
		if server != nil {
			_ = server.Close()
		}
	}()
	backoff := concurrency.Backoff{
		Base: checkInterval,
		Max:  5 * time.Second,
	}
	deadline := time.Now().Add(startupTimeout)
	failures := 0
	for {
		held, tryErr := lock.Try(ctx)
		switch {
		case held:
			slog.InfoContext(ctx, "This manager is active")
			return lock, nil
		case ctx.Err() != nil:
			return nil, errors.Join(ctx.Err(), lock.Close(ctx))
		case tryErr != nil && time.Now().After(deadline):
			return nil, errors.Join(tryErr, lock.Close(ctx))
		case tryErr != nil:
			slog.WarnContext(ctx, "Cannot reach the database to check for an active manager", "error", tryErr)
			_ = backoff.Sleep(ctx, failures)
			failures++
			continue
		}
		failures = 0
		deadline = time.Now().Add(startupTimeout)
		if server == nil {
			slog.InfoContext(ctx, "Another manager is active; this one is on standby")
			if server, err = serve(ctx, cfg); err != nil {
				return nil, errors.Join(err, lock.Close(ctx))
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(checkInterval):
		}
	}
}

func serve(ctx context.Context, cfg *config.Config) (*http.Server, error) {
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.ListenAddr())
	if err != nil {
		return nil, fmt.Errorf("listen on standby: %w", err)
	}
	server := &http.Server{
		Handler:           http.HandlerFunc(handle),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		defer func() { _ = listener.Close() }()
		var serveErr error
		if cfg.TLSEnabled {
			serveErr = server.ServeTLS(listener, cfg.TLSCertFile, cfg.TLSKeyFile)
		} else {
			serveErr = server.Serve(listener)
		}
		if !errors.Is(serveErr, http.ErrServerClosed) {
			slog.ErrorContext(ctx, "Standby HTTP server exited with error", "error", serveErr)
		}
	}()
	return server, nil
}

func handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path != "/api/health" {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	_ = json.MarshalWrite(w, types.HealthResponse{Status: "STANDBY"})
}
