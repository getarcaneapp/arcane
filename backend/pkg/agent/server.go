package agent

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v5"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"

	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/logging"
	"getarcane.dev/arcane/v3/pkg/ws"
	tunnelpb "getarcane.dev/arcane/v3/proto/tunnel/v1"
	certgen "getarcane.dev/cli/v3/pkg/generate"
)

type (
	DedicatedListenerPortKey struct{}

	EnvironmentResolver func(ctx context.Context, token string) (environmentID string, err error)

	StatusUpdateCallback func(ctx context.Context, environmentID string, state ConnectionState)

	EventCallback func(ctx context.Context, environmentID string, event *TunnelEvent) error
)

const (
	TunnelStaleTimeout       = 2 * time.Minute
	tunnelStaleSweepInterval = time.Minute
	errAgentTokenRequired    = "agent token required"
)

var observeAgentsOnce sync.Once

func NewTunnelServer(opts TunnelServerOptions) *TunnelServer {
	observeAgentsOnce.Do(func() {
		if _, err := opts.Registry.ObserveAgents(otel.Meter(logging.InstrumentationName)); err != nil {
			otel.Handle(err)
		}
	})

	return &TunnelServer{
		MTLS:            opts.MTLS,
		registry:        opts.Registry,
		resolver:        opts.Resolver,
		statusCallback:  opts.StatusCallback,
		eventCallback:   opts.EventCallback,
		streamWindowMiB: opts.StreamWindowMiB,
		managerURLs:     opts.ManagerURLs,
	}
}

func (s *TunnelServer) GRPCServerOptions() []grpc.ServerOption {
	recovery := func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
		defer func() {
			if panicErr := concurrency.PanicToError(recover()); panicErr != nil {
				slog.ErrorContext(ss.Context(), "panic in gRPC tunnel stream", "method", info.FullMethod, "error", panicErr)
				err = status.Error(codes.Internal, "internal tunnel error")
			}
		}()
		return handler(srv, ss)
	}

	logStream := func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		start := time.Now()
		err := handler(srv, ss)
		duration := time.Since(start)
		switch {
		case err == nil:
			slog.DebugContext(ss.Context(), "gRPC stream completed", "method", info.FullMethod, "duration", duration)
		case isExpectedReceiveError(err):
			slog.DebugContext(ss.Context(), "gRPC stream closed", "method", info.FullMethod, "duration", duration, "error", err)
		default:
			slog.WarnContext(ss.Context(), "gRPC stream failed", "method", info.FullMethod, "duration", duration, "error", err)
		}
		return err
	}

	auth := func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if info.FullMethod != tunnelpb.TunnelService_Connect_FullMethodName {
			return handler(srv, ss)
		}

		ctx := ss.Context()
		md, _ := metadata.FromIncomingContext(ctx)
		token, _ := agentToken(md.Get)
		if token == "" {
			return status.Error(codes.Unauthenticated, errAgentTokenRequired)
		}
		p, _ := peer.FromContext(ctx)
		tlsInfo, isTLS := kit.FromPtr(p).AuthInfo.(credentials.TLSInfo)
		state := kit.Ternary(isTLS, &tlsInfo.State, nil)
		identity, err := s.resolveEnvironment(ctx, token, state)
		if err != nil {
			return status.Error(codes.Unauthenticated, "invalid agent token")
		}
		defer s.registry.pending.Delete(identity)
		if identityErr := s.requireCertificateIdentity(state, identity.environmentID); identityErr != nil {
			return status.Error(codes.Unauthenticated, identityErr.Error())
		}

		return handler(srv, &contextualServerStream{
			ServerStream: ss,
			ctx:          context.WithValue(ctx, streamIdentityKey{}, identity),
		})
	}

	return []grpc.ServerOption{
		grpc.MaxRecvMsgSize(maxGRPCTunnelMessageSize),
		grpc.ForceServerCodecV2(tunnelCodec),
		grpc.ChainStreamInterceptor(recovery, logStream, auth),
	}
}

func GRPCTunnelHandler(cfg GRPCTunnelHandlerConfig) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, tunnelpb.TunnelService_Connect_FullMethodName) &&
			!strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type"))), "application/grpc") {
			cfg.Next.ServeHTTP(w, r)
			return
		}

		_, methodSuffix, hasMethod := strings.Cut(r.URL.Path, tunnelpb.TunnelService_Connect_FullMethodName)
		path := cmp.Or(
			kit.Ternary(strings.HasSuffix(r.URL.Path, tunnelConnectPath), tunnelpb.TunnelService_Connect_FullMethodName, ""),
			kit.Ternary(hasMethod, tunnelpb.TunnelService_Connect_FullMethodName+methodSuffix, ""),
			r.URL.Path,
		)
		_, port, splitErr := net.SplitHostPort(r.RemoteAddr)
		remoteAddr := kit.Ternary(splitErr == nil, net.JoinHostPort(cfg.ExtractIP(r), port), r.RemoteAddr)
		if path == r.URL.Path && remoteAddr == r.RemoteAddr {
			cfg.GRPC.ServeHTTP(w, r)
			return
		}

		routed := r.Clone(r.Context())
		routed.URL.Path = path
		routed.RequestURI = kit.Ternary(path == r.URL.Path, r.RequestURI, path)
		routed.RemoteAddr = remoteAddr
		cfg.GRPC.ServeHTTP(w, routed)
	})
}

func (s *TunnelServer) HandleConnect(c *echo.Context) error {
	req := c.Request()
	ctx := req.Context()

	conn, err := ws.Accept(c.Response(), req, nil)
	if err != nil {
		slog.ErrorContext(ctx, "Failed to upgrade agent tunnel connection", "error", err)
		return nil
	}

	tunnelConn := NewWebSocketTunnelConn(conn)
	// Unauthenticated peers only get to send a small register message.
	conn.SetReadLimit(maxWebSocketRegisterMessageSize)
	reject := func(reason string) error {
		if reason != "" {
			_ = tunnelConn.Send(&TunnelMessage{Type: MessageTypeRegisterResponse, Error: reason})
		}
		_ = tunnelConn.Close()
		return nil
	}

	registerMsg, err := tunnelConn.Receive()
	if err != nil {
		slog.WarnContext(ctx, "Failed to receive websocket agent tunnel registration", "error", err)
		return reject("")
	}
	if registerMsg == nil || registerMsg.Type != MessageTypeRegister {
		slog.WarnContext(ctx, "Websocket agent tunnel missing register message")
		return reject("")
	}

	// Proxies can drop upgrade headers or consume the client certificate, so the register message's token is the fallback claim.
	headerToken, _ := agentToken(req.Header.Values)
	token := cmp.Or(headerToken, strings.TrimSpace(registerMsg.AgentToken))
	if token == "" {
		slog.WarnContext(ctx, "Agent tunnel connection attempt without token")
		return reject(errAgentTokenRequired)
	}

	identity, err := s.resolveEnvironment(ctx, token, req.TLS)
	if err != nil {
		slog.WarnContext(ctx, "Failed to resolve agent token", "error", err)
		return reject("invalid agent token")
	}
	defer s.registry.pending.Delete(identity)
	if identityErr := s.requireCertificateIdentity(req.TLS, identity.environmentID); identityErr != nil {
		slog.WarnContext(ctx, "Rejected websocket agent tunnel with mismatched client certificate", "environmentId", identity.environmentID, "error", identityErr)
		return reject("client certificate does not match environment")
	}
	conn.SetReadLimit(maxWebSocketTunnelMessageSize)

	s.manageConnectedTunnel(context.WithValue(ctx, streamIdentityKey{}, identity), registerMsg, AgentTunnelConfig{
		Conn:          tunnelConn,
		EnvironmentID: identity.environmentID,
		SecurityMode:  identity.securityMode,
		currentCA:     identity.currentCA,
		RemoteAddr:    c.RealIP(),
	})
	return nil
}

func (s *TunnelServer) Connect(stream grpc.BidiStreamingServer[tunnelpb.AgentMessage, tunnelpb.ManagerMessage]) error {
	ctx := stream.Context()

	firstMsg, err := stream.Recv()
	switch {
	case errors.Is(err, io.EOF):
		return status.Error(codes.Unauthenticated, "register message required")
	case err != nil:
		return err
	}

	registerMsg, err := agentProtoToTunnelMessage(firstMsg)
	if err != nil || registerMsg.Type != MessageTypeRegister {
		return status.Error(codes.Unauthenticated, "first message must be register")
	}

	identity, _ := ctx.Value(streamIdentityKey{}).(*streamIdentity)
	if identity == nil || strings.TrimSpace(identity.environmentID) == "" {
		return status.Error(codes.Unauthenticated, "authenticated environment is missing from stream context")
	}

	s.manageConnectedTunnel(ctx, registerMsg, AgentTunnelConfig{
		Conn:          NewGRPCManagerTunnelConn(stream),
		EnvironmentID: identity.environmentID,
		SecurityMode:  identity.securityMode,
		currentCA:     identity.currentCA,
		RemoteAddr:    grpcPeerHost(ctx),
	})
	return nil
}

func grpcPeerHost(ctx context.Context) string {
	p, ok := peer.FromContext(ctx)
	if !ok || p.Addr == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(p.Addr.String())
	if err != nil {
		return p.Addr.String()
	}
	return host
}

func (s *TunnelServer) resolveEnvironment(ctx context.Context, token string, state *tls.ConnectionState) (*streamIdentity, error) {
	if s.resolver == nil {
		return nil, errors.New("agent resolver is not configured")
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New(errAgentTokenRequired)
	}
	for {
		revision := s.registry.deletions.Load()
		envID, err := s.resolver(ctx, token)
		if err != nil {
			return nil, err
		}
		identity := &streamIdentity{
			environmentID: envID,
			securityMode:  kit.Ternary(hasVerifiedPeerCertificate(state), "mtls", "token"),
			currentCA:     s.presentsCurrentCA(state),
		}
		s.registry.pending.Store(identity, envID)
		// Retry if a deletion could have missed this handshake during token resolution.
		if revision == s.registry.deletions.Load() {
			return identity, nil
		}
		s.registry.pending.Delete(identity)
	}
}

func agentToken(values func(key string) []string) (string, string) {
	for _, header := range []string{HeaderAgentToken, HeaderAPIKey} {
		if tokens := kit.TrimNonEmpty(values(header)); len(tokens) > 0 {
			return tokens[0], header
		}
	}
	for _, value := range values(HeaderAuthorization) {
		if token := ExtractBearerToken(value); token != "" {
			return token, HeaderAuthorization
		}
	}
	return "", ""
}

func (s *TunnelServer) manageConnectedTunnel(ctx context.Context, registerMsg *TunnelMessage, cfg AgentTunnelConfig) {
	listenerPort, _ := ctx.Value(DedicatedListenerPortKey{}).(string)
	tunnel := NewAgentTunnel(AgentTunnelConfig{
		DedicatedListenerPort: listenerPort,
		Conn:                  cfg.Conn,
		Host:                  registerMsg.Host,
		EnvironmentID:         cfg.EnvironmentID,
		AgentInstance:         strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(registerMsg.AgentInstance), "\n", ""), "\r", ""),
		SecurityMode:          cfg.SecurityMode,
		currentCA:             cfg.currentCA,
		RemoteAddr:            cfg.RemoteAddr,
		Capabilities:          registerMsg.Capabilities,
	})

	// The span covers the connection lifetime; ctx stays unparented so per-message work doesn't nest under it.
	_, span := otel.Tracer(logging.InstrumentationName).Start(ctx, "agent.tunnel "+cfg.Conn.Transport(),
		trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(
			attribute.String("arcane.agent.transport", cfg.Conn.Transport()),
			attribute.String("arcane.environment.id", tunnel.EnvironmentID),
			attribute.String("arcane.agent.session_id", tunnel.SessionID),
			attribute.String("arcane.agent.security_mode", tunnel.SecurityMode),
			attribute.String("arcane.agent.instance", tunnel.AgentInstance),
		))
	logging.EndSpan(span, s.serveConnectedTunnel(ctx, tunnel))
}

func (s *TunnelServer) serveConnectedTunnel(ctx context.Context, tunnel *AgentTunnel) error {
	callbackCtx := context.WithoutCancel(ctx)
	envID := tunnel.EnvironmentID
	reject := func(reason string) {
		_ = tunnel.Conn.Send(&TunnelMessage{Type: MessageTypeRegisterResponse, EnvironmentID: envID, Error: reason})
		_ = tunnel.CloseWithReason(reason)
	}
	if !slices.Contains(tunnel.Capabilities, tunnelCapabilityMux) {
		slog.WarnContext(ctx, "Rejected agent without multiplexed data plane support", "environmentId", envID, "agentInstanceId", tunnel.AgentInstance)
		reject(errAgentMuxRequired.Error())
		return errAgentMuxRequired
	}
	if !slices.Contains(tunnel.Capabilities, TunnelCapabilityForwardedPermissions) {
		slog.WarnContext(ctx, "Rejected agent older than Arcane v3", "environmentId", envID, "agentInstanceId", tunnel.AgentInstance)
		reject(errAgentV3Required.Error())
		return errAgentV3Required
	}

	registration, err := s.registry.RegisterSession(callbackCtx, tunnel)
	if err != nil {
		slog.ErrorContext(ctx, "Failed to register agent session", "environmentId", envID, "agentInstanceId", tunnel.AgentInstance, "error", err)
		_ = tunnel.CloseWithReason("agent session registration unavailable")
		return err
	}
	if !registration.Accepted {
		slog.WarnContext(ctx, "Rejected duplicate agent session", "environmentId", envID, "agentInstanceId", tunnel.AgentInstance, "reason", registration.Reason)
		reject(registration.Reason)
		return errors.New(registration.Reason)
	}
	// Only an accepted tunnel proves the new certificate is in use; a rejected replacement must not lock out the legacy agent.
	if tunnel.currentCA {
		s.MTLS.migrated.Store(generatedAssetNameSanitizer.ReplaceAllString(strings.TrimSpace(envID), "_"), true)
	}

	defer func() {
		if s.registry.UnregisterCurrent(callbackCtx, tunnel) {
			slog.InfoContext(ctx, "Agent disconnected", "environmentId", envID, "sessionId", tunnel.SessionID)
			s.updateConnectionStatus(callbackCtx, tunnel, ConnectionStateOffline)
		}
	}()

	slog.InfoContext(ctx, "Agent connected", "environmentId", envID, "sessionId", tunnel.SessionID, "securityMode", tunnel.SecurityMode,
		"transport", tunnel.Conn.Transport())

	if sendErr := tunnel.Conn.Send(&TunnelMessage{
		Type:          MessageTypeRegisterResponse,
		Accepted:      true,
		EnvironmentID: envID,
		SessionID:     tunnel.SessionID,
		SecurityMode:  tunnel.SecurityMode,
		Capabilities: kit.Ternary(slices.Contains(tunnel.Capabilities, tunnelCapabilityReadinessLease),
			[]string{tunnelCapabilityMuxGrant, tunnelCapabilityReadinessLease},
			[]string{tunnelCapabilityMuxGrant}),
	}); sendErr != nil {
		slog.WarnContext(ctx, "Failed to send register response", "environmentId", envID, "error", sendErr)
		_ = tunnel.CloseWithReason("")
		return sendErr
	}
	return s.serveMuxTunnel(ctx, tunnel, tunnel.Conn.muxConn(ctx))
}

func (s *TunnelServer) StartCleanupLoop(ctx context.Context) {
	ticker := time.NewTicker(tunnelStaleSweepInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			removed := s.registry.CleanupStale(ctx, TunnelStaleTimeout)
			for _, tunnel := range removed {
				s.updateConnectionStatus(context.WithoutCancel(ctx), tunnel, ConnectionStateOffline)
			}
			if len(removed) > 0 {
				slog.InfoContext(ctx, "Cleaned up stale tunnels", "count", len(removed))
			}
		}
	}
}

func (s *TunnelServer) updateConnectionStatus(ctx context.Context, tunnel *AgentTunnel, state ConnectionState) {
	if s.statusCallback == nil {
		return
	}

	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	if active, ok := s.registry.Active(tunnel.EnvironmentID).Get(); state != ConnectionStateOnline && ok && active != tunnel {
		return
	}
	s.statusCallback(ctx, tunnel.EnvironmentID, state)
}

func (s *contextualServerStream) Context() context.Context {
	return s.ctx
}

func (s *TunnelServer) requireCertificateIdentity(state *tls.ConnectionState, envID string) error {
	if s.MTLS.Mode == MTLSModeDisabled || state == nil {
		return nil
	}
	if !hasVerifiedPeerCertificate(state) {
		if s.MTLS.Mode == MTLSModeRequired {
			return errors.New("verified agent mTLS client certificate is required")
		}
		return nil
	}

	safeEnvID := generatedAssetNameSanitizer.ReplaceAllString(strings.TrimSpace(envID), "_")
	if safeEnvID == "" {
		return errors.New("environment ID is required for agent mTLS certificate identity check")
	}
	appURL := cmp.Or(strings.TrimSpace(s.MTLS.AppURL), strings.TrimSpace(httpx.ManagerBaseURL(s.MTLS.ManagerURL)))
	expected := certgen.BuildAgentMTLSURISAN(appURL, safeEnvID)
	if expected == nil {
		return errors.New("agent mTLS trust domain is required for certificate identity check")
	}
	if !certificateHasURISAN(state.VerifiedChains[0][0], expected) {
		return fmt.Errorf("verified agent mTLS client certificate does not match environment %s", strings.TrimSpace(envID))
	}
	// The legacy CA stays in the pool until restart, so a superseded legacy cert is refused per environment here.
	if _, migrated := s.MTLS.migrated.Load(safeEnvID); migrated && !s.presentsCurrentCA(state) {
		return fmt.Errorf("agent mTLS client certificate for environment %s was issued by the retired legacy CA", strings.TrimSpace(envID))
	}
	return nil
}

// presentsCurrentCA reports a verified client certificate that does not chain to the still-trusted legacy CA.
func (s *TunnelServer) presentsCurrentCA(state *tls.ConnectionState) bool {
	if s.MTLS.Mode == MTLSModeDisabled || !hasVerifiedPeerCertificate(state) {
		return false
	}
	legacy := s.MTLS.legacyCA.Load()
	chain := state.VerifiedChains[0]
	return legacy != nil && !chain[len(chain)-1].Equal(legacy)
}
