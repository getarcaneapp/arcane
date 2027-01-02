package bootstrap

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/pires/go-proxyproto"
	"go.uber.org/fx"
	"google.golang.org/grpc"

	mobyClient "github.com/moby/moby/client"

	"getarcane.dev/arcane/v3/internal/config"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/httpx"
	tunnelpb "getarcane.dev/arcane/v3/proto/tunnel/v1"
)

type (
	HTTPServerParams struct {
		fx.In

		AppCtx          context.Context
		Config          *config.Config
		Router          *echo.Echo
		TunnelServer    *agent.TunnelServer
		SettingsService *settingsInternal.SettingsService
		KV              *kvInternal.KVService
	}
)

func serverOptions(agentEnabled bool) fx.Option {
	return fx.Options(
		fx.Provide(
			func(cfg *config.Config) *agent.MTLS {
				return buildAgentRuntimeConfig(cfg, "", agent.AgentHostInfo{}).MTLS
			},
			routerProvider(agentEnabled),
			newTunnelServer,
			NewHTTPServer,
		),
	)
}

func NewHTTPServer(lc fx.Lifecycle, p HTTPServerParams) (*http.Server, error) {
	if p.Config.AgentEnabled {
		return newAgentHealthServer(lc, p), nil
	}
	listenAddr := p.Config.ListenAddr()
	useTLS, tlsCertFile, tlsKeyFile, agentTLSConfig, err := prepareServerTLS(p.AppCtx, p.Config, p.TunnelServer.MTLS, p.KV)
	if err != nil {
		return nil, err
	}

	// Both listeners share the same tunnel sessions and gRPC lifecycle.
	//nolint:contextcheck // Stream interceptors receive request-scoped context from grpc.ServerStream.
	grpcServer := grpc.NewServer(p.TunnelServer.GRPCServerOptions()...)
	tunnelpb.RegisterTunnelServiceServer(grpcServer, p.TunnelServer)
	lc.Append(fx.Hook{OnStop: func(ctx context.Context) error {
		stopped := make(chan struct{})
		go func() {
			grpcServer.GracefulStop()
			close(stopped)
		}()
		select {
		case <-stopped:
		case <-time.After(2 * time.Second):
			grpcServer.Stop()
			<-stopped
		case <-ctx.Done():
			grpcServer.Stop()
			return ctx.Err()
		}
		return nil
	}})
	tunnelHandler := agent.GRPCTunnelHandler(agent.GRPCTunnelHandlerConfig{
		GRPC:      grpcServer,
		Next:      p.Router,
		ExtractIP: p.Router.IPExtractor,
	})
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(useTLS)
	protocols.SetUnencryptedHTTP2(!useTLS)
	httpHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// go1.26.6 never clears ReadHeaderTimeout after the h2c handoff.
		if r.ProtoMajor == 2 && r.TLS == nil {
			httpx.ClearReadDeadline(r.Context())
		}
		tunnelHandler.ServeHTTP(w, r)
	})

	trustedProxyRanges := strings.Fields(strings.ReplaceAll(p.Config.TrustedProxies, ",", " "))
	proxyPolicy, proxyPolicyErr := proxyproto.PolicyFromRanges(trustedProxyRanges, proxyproto.USE, proxyproto.SKIP)
	if len(trustedProxyRanges) > 0 && proxyPolicyErr != nil {
		slog.WarnContext(p.AppCtx, "Invalid ARCANE_TRUSTED_PROXIES; PROXY protocol is disabled", "error", proxyPolicyErr)
	}

	var tlsConfig *tls.Config
	if useTLS {
		certificate, loadErr := tls.LoadX509KeyPair(tlsCertFile, tlsKeyFile)
		if loadErr != nil {
			return nil, loadErr
		}
		tlsConfig = cmp.Or(agentTLSConfig, &tls.Config{})
		tlsConfig.Certificates = []tls.Certificate{certificate}
		// ServeTLS adds ALPN to its own clone, but GetConfigForClient also needs it.
		tlsConfig.NextProtos = []string{"h2", "http/1.1"}
	}

	http2Window := p.SettingsService.GetSettingsConfig().HTTP2ReceiveWindowMb.AsInt() << 20
	registerServer := func(addr string, handler http.Handler) *http.Server {
		// Request contexts deliberately do not inherit the app lifecycle marker.
		baseCtx, cancelBase := context.WithCancel(context.Background()) //nolint:forbidigo // HTTP requests need a root without the application lifecycle marker.
		srv := &http.Server{
			Addr:              addr,
			Handler:           handler,
			Protocols:         &protocols,
			TLSConfig:         tlsConfig.Clone(),
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       120 * time.Second,
			BaseContext: func(listener net.Listener) context.Context {
				if addr != p.Config.AgentListen {
					return baseCtx
				}
				_, port, _ := net.SplitHostPort(listener.Addr().String())
				return context.WithValue(baseCtx, agent.DedicatedListenerPortKey{}, port)
			},
			// Long-lived stream handlers tune dead-peer detection per connection; see handlerutil.SetDeadPeerTimeout.
			ConnContext: httpx.WithConn,
			HTTP2: &http.HTTP2Config{
				MaxReceiveBufferPerStream:     http2Window,
				MaxReceiveBufferPerConnection: 2 * http2Window,
				SendPingTimeout:               30 * time.Second,
				PingTimeout:                   10 * time.Second,
			},
		}

		lc.Append(fx.Hook{
			OnStart: func(ctx context.Context) error {
				listener, listenErr := new(net.ListenConfig).Listen(ctx, "tcp", addr)
				if listenErr != nil {
					cancelBase()
					return listenErr
				}
				srv.Addr = listener.Addr().String()
				if len(trustedProxyRanges) > 0 && proxyPolicyErr == nil {
					listener = &proxyproto.Listener{
						Listener:   listener,
						ConnPolicy: proxyPolicy,
					}
				}

				slog.InfoContext(ctx, "Starting HTTP server", "addr", srv.Addr, "agentOnly", addr == p.Config.AgentListen, "tlsEnabled", useTLS)
				go func() {
					defer func() { _ = listener.Close() }()
					var serveErr error
					if useTLS {
						serveErr = srv.ServeTLS(listener, "", "")
					} else {
						serveErr = srv.Serve(listener)
					}
					if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
						slog.ErrorContext(p.AppCtx, "HTTP server exited with error", "error", serveErr)
					}
				}()
				return nil
			},
			OnStop: func(ctx context.Context) error {
				shutdownDone := make(chan error, 1)
				go func() { shutdownDone <- srv.Shutdown(ctx) }()
				drainTimer := time.NewTimer(3 * time.Second)
				var shutdownErr error
				select {
				case shutdownErr = <-shutdownDone:
					drainTimer.Stop()
					cancelBase()
				case <-drainTimer.C:
					cancelBase()
					shutdownErr = <-shutdownDone
				}
				if shutdownErr != nil {
					slog.ErrorContext(ctx, "Server forced to shutdown", "error", shutdownErr)
				} else {
					slog.InfoContext(ctx, "Server stopped gracefully")
				}
				return shutdownErr
			},
		})

		return srv
	}

	main := registerServer(listenAddr, httpHandler)
	if p.Config.AgentListen != "" {
		registerServer(p.Config.AgentListen, agentOnlyHandler(httpHandler))
	}
	return main, nil
}

// Gate both gRPC and HTTP before dispatch, including the frontend fallback.
func agentOnlyHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.EscapedPath() {
		case "POST /api/agents/enroll", "POST /api/managers/join", "POST /api/agents/pair", "POST /api/tunnel/mtls/enroll",
			"GET /api/tunnel/connect", "POST /api/tunnel/connect", "POST " + tunnelpb.TunnelService_Connect_FullMethodName,
			"POST /api/events", "GET /api/agents/install.sh":
			next.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func newAgentHealthServer(lc fx.Lifecycle, p HTTPServerParams) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("/api/health", p.Router)
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			if mkdirErr := os.MkdirAll(filepath.Dir(config.AgentHealthSocket), cmp.Or(p.Config.DirPerm, 0o755)); mkdirErr != nil {
				slog.ErrorContext(ctx, "Failed to create agent health socket directory", "path", config.AgentHealthSocket, "error", mkdirErr)
				return nil
			}
			_ = os.Remove(config.AgentHealthSocket)
			listener, err := new(net.ListenConfig).Listen(ctx, "unix", config.AgentHealthSocket)
			if err != nil {
				slog.ErrorContext(ctx, "Failed to listen on agent health socket", "path", config.AgentHealthSocket, "error", err)
				return nil
			}
			go func() {
				if serveErr := srv.Serve(listener); !errors.Is(serveErr, http.ErrServerClosed) {
					slog.ErrorContext(p.AppCtx, "Agent health server exited with error", "error", serveErr)
				}
			}()
			return nil
		},
		OnStop: srv.Shutdown,
	})
	return srv
}

func prepareServerTLS(ctx context.Context, cfg *config.Config, mtls *agent.MTLS, store agent.Store) (bool, string, string, *tls.Config, error) {
	useTLS := cfg.TLSEnabled
	tlsCertFile := strings.TrimSpace(cfg.TLSCertFile)
	tlsKeyFile := strings.TrimSpace(cfg.TLSKeyFile)
	if useTLS && (tlsCertFile == "" || tlsKeyFile == "") {
		return false, "", "", nil, errors.New("ARCANE_TLS_ENABLED requires both ARCANE_TLS_CERT_FILE and ARCANE_TLS_KEY_FILE")
	}

	if strings.HasPrefix(cfg.DatabaseURL, "postgres") {
		if err := mtls.ShareCA(ctx, store); err != nil {
			return false, "", "", nil, err
		}
	}
	agentTLSConfig, err := mtls.Server(ctx)
	if err != nil {
		return false, "", "", nil, err
	}
	return useTLS, tlsCertFile, tlsKeyFile, agentTLSConfig, nil
}

func buildAgentRuntimeConfig(cfg *config.Config, agentToken string, hostInfo agent.AgentHostInfo) *agent.Config {
	return &agent.Config{
		MTLS: agent.NewMTLS(agent.MTLSConfig{
			Mode:       cfg.AgentMTLSMode,
			CAFile:     cfg.AgentMTLSCAFile,
			CertFile:   cfg.AgentMTLSCertFile,
			KeyFile:    cfg.AgentMTLSKeyFile,
			ServerName: cfg.AgentMTLSServerName,
			AssetsDir:  cfg.AgentMTLSAssetsDir,
			AppURL:     cfg.GetAppURL(),
			ManagerURL: cfg.ManagerApiUrl,
		}),
		AgentEnabled:           cfg.AgentEnabled,
		AgentTransport:         cfg.AgentTransport,
		AgentReconnectInterval: cfg.AgentReconnectInterval,
		AgentToken:             agentToken,
		HostInfo:               hostInfo,
	}
}

func agentHostInfo(ctx context.Context, dockerService *dockerInternal.DockerClientService) agent.AgentHostInfo {
	infoCtx, cancel := context.WithTimeout(ctx, startupTaskTimeout)
	defer cancel()
	dockerClient, err := dockerService.GetClient(infoCtx)
	if err != nil {
		slog.WarnContext(ctx, "Failed to connect to Docker for agent host info", "error", err)
		return agent.AgentHostInfo{AgentVersion: config.Version}
	}
	result, err := dockerClient.Info(infoCtx, mobyClient.InfoOptions{})
	if err != nil {
		slog.WarnContext(ctx, "Failed to read Docker info for agent host info", "error", err)
		return agent.AgentHostInfo{AgentVersion: config.Version}
	}
	return agent.AgentHostInfo{
		Hostname:      result.Info.Name,
		OS:            result.Info.OperatingSystem,
		KernelVersion: result.Info.KernelVersion,
		Architecture:  result.Info.Architecture,
		DockerVersion: result.Info.ServerVersion,
		AgentVersion:  config.Version,
		MemoryBytes:   result.Info.MemTotal,
		CPUs:          int32(result.Info.NCPU),
	}
}
