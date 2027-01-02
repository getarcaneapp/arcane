package standby

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/types/v3"
)

const (
	healthPath      = "/api/health"
	forwardedHeader = "X-Arcane-Standby"
	headStart       = 3 * time.Second
)

func Wait(ctx context.Context, cfg *config.Config, managers *Managers) (*Lock, error) {
	lock, err := NewLock(cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	lock.manager, lock.managers = cfg, managers
	if cfg.ManagerURL != "" && !cfg.LocalDockerEnabled {
		time.Sleep(headStart)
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
		var held bool
		var tryErr error
		if !slices.ContainsFunc(kit.FromPtr(managers.Known.Load()), func(other Manager) bool {
			return !cfg.LocalDockerEnabled && other.LocalDocker && other.Online && !other.Active
		}) {
			held, tryErr = lock.Try(ctx)
		}
		switch {
		case held:
			slog.InfoContext(ctx, "This manager is active")
			lock.announced = time.Time{}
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
			if server, err = serve(ctx, cfg, managers); err != nil {
				return nil, errors.Join(err, lock.Close(ctx))
			}
		}
		for _, other := range lock.refresh(ctx, false) {
			if cfg.LocalDockerEnabled && other.Active && other.LocalDocker && other.URL != cfg.ManagerURL {
				slog.WarnContext(ctx, "Another manager already manages its local Docker; this manager does not manage the Docker of its own host", "manager", other.URL)
				cfg.LocalDockerEnabled = false
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(checkInterval):
		}
	}
}

func serve(ctx context.Context, cfg *config.Config, managers *Managers) (*http.Server, error) {
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.ListenAddr())
	if err != nil {
		return nil, fmt.Errorf("listen on standby: %w", err)
	}
	server := &http.Server{
		Handler:           Handler(cfg, managers),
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

func Handler(cfg *config.Config, managers *Managers) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		known := kit.FromPtr(managers.Known.Load())
		active := slices.IndexFunc(known, func(manager Manager) bool { return manager.Active && manager.Online })
		if active < 0 || r.Method == "PRI" || r.Header.Get(forwardedHeader) != "" || strings.HasPrefix(r.URL.Path, healthPath) {
			respond(w, kit.Ternary(r.URL.Path == healthPath, http.StatusOK, http.StatusServiceUnavailable))
			return
		}
		target, err := url.Parse(known[active].URL)
		if err != nil || (r.TLS != nil && target.Scheme != "https") {
			respond(w, http.StatusServiceUnavailable)
			return
		}
		peer, _ := netip.ParseAddrPort(r.RemoteAddr)
		trusted := slices.ContainsFunc(strings.Split(cfg.TrustedProxies, ","), func(cidr string) bool {
			prefix, prefixErr := netip.ParsePrefix(strings.TrimSpace(cidr))
			return prefixErr == nil && prefix.Contains(peer.Addr().Unmap())
		})
		proxy := &httputil.ReverseProxy{
			FlushInterval: -1,
			Rewrite: func(request *httputil.ProxyRequest) {
				request.SetURL(target)
				if trusted {
					request.Out.Header["X-Forwarded-For"] = request.In.Header["X-Forwarded-For"]
				}
				request.SetXForwarded()
				if proto := request.In.Header.Get("X-Forwarded-Proto"); trusted && proto != "" {
					request.Out.Header.Set("X-Forwarded-Proto", proto)
				}
				request.Out.Host = request.In.Host
				request.Out.Header.Set(forwardedHeader, "true")
			},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, proxyErr error) {
				slog.WarnContext(r.Context(), "Cannot reach the active manager", "manager", target.Host, "error", proxyErr)
				respond(w, http.StatusServiceUnavailable)
			},
		}
		proxy.ServeHTTP(w, r)
	})
}

func respond(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if status != http.StatusOK {
		w.Header().Set("Retry-After", "5")
	}
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, types.HealthResponse{Status: "STANDBY"})
}
