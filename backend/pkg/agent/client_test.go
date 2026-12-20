package agent

import (
	"context"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	kit "kit.getarcane.app"

	tunnelpb "getarcane.dev/arcane/v3/proto/tunnel/v1"
)

type (
	stallingTunnelService struct {
		tunnelpb.UnimplementedTunnelServiceServer
		connectCount atomic.Int32
	}

	blockingRegistrationConn struct {
		closedCh         chan struct{}
		receiveStarted   chan struct{}
		receiveStartOnce sync.Once
		closeCount       atomic.Int32
	}

	fakeTunnelConn struct {
		sendErr    error
		receiveErr error
		transport  string
		mu         sync.Mutex
		closed     bool
	}
)

func newBlockingRegistrationConn() *blockingRegistrationConn {
	return &blockingRegistrationConn{
		closedCh:       make(chan struct{}),
		receiveStarted: make(chan struct{}),
	}
}

func (c *blockingRegistrationConn) Send(*TunnelMessage) error { return nil }

func (c *blockingRegistrationConn) Receive() (*TunnelMessage, error) {
	c.receiveStartOnce.Do(func() {
		close(c.receiveStarted)
	})
	<-c.closedCh
	return nil, io.EOF
}

func (c *blockingRegistrationConn) muxConn(context.Context) *muxConn { return nil }

func (c *blockingRegistrationConn) Close() error {
	if c.closeCount.Add(1) == 1 {
		close(c.closedCh)
	}
	return nil
}

func (c *blockingRegistrationConn) IsClosed() bool {
	select {
	case <-c.closedCh:
		return true
	default:
		return false
	}
}

func (c *blockingRegistrationConn) Transport() string { return TransportWebSocket }

func (s *stallingTunnelService) Connect(stream grpc.BidiStreamingServer[tunnelpb.AgentMessage, tunnelpb.ManagerMessage]) error {
	s.connectCount.Add(1)
	if _, err := stream.Recv(); err != nil {
		return err
	}

	<-stream.Context().Done()
	return stream.Context().Err()
}

func TestTunnelClient_GRPC_EndToEnd(t *testing.T) {
	tunnels := NewTunnelRegistry()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)

	envID := "env-e2e-grpc-1"
	defer tunnels.Unregister(envID)

	resolver := func(ctx context.Context, token string) (string, error) {
		if token != "valid-token" {
			return "", errors.New("invalid token")
		}
		return envID, nil
	}

	tunnelServer := NewTunnelServer(TunnelServerOptions{
		StreamWindowMiB: testStreamWindowMiB,
		Registry:        tunnels,
		Resolver:        resolver,
		MTLS:            NewMTLS(MTLSConfig{}),
	})
	defer cancel()

	managerURL, stopManager := startTestGRPCTunnelServerOnAPIPath(t, ctx, tunnelServer)
	defer stopManager()

	localHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("not found"))
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok-from-agent"))
	})

	cfg := &Config{
		MTLS:                   NewMTLS(MTLSConfig{ManagerURL: managerURL}),
		AgentTransport:         TransportGRPC,
		AgentToken:             "valid-token",
		AgentReconnectInterval: 1,
	}

	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config:          cfg,
		Handler:         localHandler,
	})
	go client.run(ctx)

	require.Eventually(t, func() bool {
		return tunnels.Active(envID).IsPresent()
	}, 5*time.Second, 20*time.Millisecond)
	assert.Contains(t, tunnels.Active(envID).MustGet().Capabilities, tunnelCapabilityMuxWindowPrefix+"16")
	assert.Contains(t, tunnels.Active(envID).MustGet().Capabilities, TunnelCapabilityVolumeContainerNames)
	assert.Contains(t, tunnels.Active(envID).MustGet().Capabilities, TunnelCapabilityBuiltinVariables)
	assert.Contains(t, tunnels.Active(envID).MustGet().Capabilities, tunnelCapabilityProjectLogResume)

	proxyCtx, proxyCancel := context.WithTimeout(ctx, 5*time.Second)
	defer proxyCancel()

	resp, err := tunnels.Do(proxyCtx, RemoteRequest{
		Headers:       http.Header{"Accept": {"text/plain"}},
		EnvironmentID: envID,
		Method:        http.MethodGet,
		Path:          "/api/health",
	})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "text/plain", resp.Headers["Content-Type"])
	assert.Equal(t, "ok-from-agent", string(resp.Body))
}

func TestTunnelClientStart_GRPCValidation(t *testing.T) {
	ctx := t.Context()

	t.Run("agent mode required", func(t *testing.T) {
		_, err := NewTunnelClient(TunnelClientConfig{
			StreamWindowMiB: testStreamWindowMiB,
			ReadinessProbe:  testReadinessProbe,
			Config:          &Config{MTLS: NewMTLS(MTLSConfig{})},
			Handler:         http.NotFoundHandler(),
		}).Start(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "agent tunnel disabled")
	})

	t.Run("manager url required for grpc transport", func(t *testing.T) {
		_, err := NewTunnelClient(TunnelClientConfig{
			StreamWindowMiB: testStreamWindowMiB,
			ReadinessProbe:  testReadinessProbe,
			Config: &Config{
				MTLS:           NewMTLS(MTLSConfig{}),
				AgentEnabled:   true,
				AgentTransport: TransportGRPC,
				AgentToken:     "token",
			},
			Handler: http.NotFoundHandler(),
		}).Start(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ARCANE_MANAGER_API_URL")
	})

	t.Run("agent token required", func(t *testing.T) {
		_, err := NewTunnelClient(TunnelClientConfig{
			StreamWindowMiB: testStreamWindowMiB,
			ReadinessProbe:  testReadinessProbe,
			Config: &Config{
				MTLS:           NewMTLS(MTLSConfig{ManagerURL: "https://manager.example.com/arcane/api"}),
				AgentEnabled:   true,
				AgentTransport: TransportGRPC,
			},
			Handler: http.NotFoundHandler(),
		}).Start(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ARCANE_AGENT_TOKEN is required")
	})

	t.Run("mtls requires https manager url", func(t *testing.T) {
		_, err := NewTunnelClient(TunnelClientConfig{
			StreamWindowMiB: testStreamWindowMiB,
			ReadinessProbe:  testReadinessProbe,
			Config: &Config{
				MTLS:           NewMTLS(MTLSConfig{Mode: MTLSModeRequired, ManagerURL: "http://manager.example.com/api"}),
				AgentEnabled:   true,
				AgentTransport: TransportGRPC,
				AgentToken:     "token",
			},
			Handler: http.NotFoundHandler(),
		}).Start(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ARCANE_MANAGER_API_URL to use https")
	})
}

func TestTunnelClient_Run_RetriesMTLSEnrollmentEachAttempt(t *testing.T) {
	attempts := make(chan struct{}, 4)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case attempts <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	caPath := filepath.Join(t.TempDir(), "manager.crt")
	require.NoError(t, os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: server.Certificate().Raw,
	}), 0o600))

	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config: &Config{
			MTLS: NewMTLS(MTLSConfig{
				Mode:       MTLSModeRequired,
				CAFile:     caPath,
				AssetsDir:  t.TempDir(),
				ManagerURL: server.URL + "/api",
			}),
			AgentEnabled:   true,
			AgentTransport: TransportGRPC,
			AgentToken:     "token",
		},
		Handler: http.NotFoundHandler(),
	})
	client.reconnectInterval = 10 * time.Millisecond

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		client.run(ctx)
	}()

	for range 2 {
		select {
		case <-attempts:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for an mTLS enrollment attempt")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for tunnel client to stop")
	}
}

func TestTunnelClient_connectAndServeGRPC_EmptyManagerAddress(t *testing.T) {
	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config: &Config{
			MTLS:           NewMTLS(MTLSConfig{}),
			AgentTransport: TransportGRPC,
			AgentToken:     "valid-token",
		},
		Handler: http.NotFoundHandler(),
	})

	err := client.connectAndServeGRPC(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "manager gRPC address is empty")
}

func TestTunnelClient_connectAndServeGRPC_RegistrationRejected(t *testing.T) {
	tunnels := NewTunnelRegistry()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)

	envID := "env-e2e-grpc-reject-1"
	defer tunnels.Unregister(envID)

	resolver := func(ctx context.Context, token string) (string, error) {
		if token != "valid-token" {
			return "", errors.New("invalid token")
		}
		return envID, nil
	}

	tunnelServer := NewTunnelServer(TunnelServerOptions{
		StreamWindowMiB: testStreamWindowMiB,
		Registry:        tunnels,
		Resolver:        resolver,
		MTLS:            NewMTLS(MTLSConfig{}),
	})
	defer cancel()

	managerURL, stopManager := startTestGRPCTunnelServerOnAPIPath(t, ctx, tunnelServer)
	defer stopManager()

	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config: &Config{
			MTLS:                   NewMTLS(MTLSConfig{ManagerURL: managerURL}),
			AgentTransport:         TransportGRPC,
			AgentToken:             "invalid-token",
			AgentReconnectInterval: 1,
		},
		Handler: http.NotFoundHandler(),
	})

	err := client.connectAndServeGRPC(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to receive tunnel registration response")
	assert.Contains(t, err.Error(), "invalid agent token")
}

func TestTunnelClient_connectAndServeGRPC_TimesOutWithoutRegisterResponse(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	service := &stallingTunnelService{}
	managerURL, stopManager := startTestTunnelServiceOnAPIPath(t, ctx, service)
	defer stopManager()

	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config: &Config{
			MTLS:           NewMTLS(MTLSConfig{ManagerURL: managerURL}),
			AgentTransport: TransportGRPC,
			AgentToken:     "valid-token",
		},
		Handler: http.NotFoundHandler(),
	})
	client.registrationTimeout = 100 * time.Millisecond

	err := client.connectAndServeGRPC(ctx)
	require.Error(t, err)
	require.ErrorIs(t, err, errTunnelRegistrationTimeout)
	assert.Contains(t, err.Error(), "timed out waiting for tunnel registration response")
	assert.Contains(t, err.Error(), "not forwarding gRPC")
	assert.EqualValues(t, 1, service.connectCount.Load())
	active := client.conn.Load()
	assert.True(t, active == nil || active.conn.IsClosed())
}

func TestTunnelClient_awaitRegistration_ClosesConnOnContextDone(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	conn := newBlockingRegistrationConn()
	client := &TunnelClient{
		streamWindowMiB:     testStreamWindowMiB,
		registrationTimeout: time.Second,
	}
	client.conn.Store(&connBox{conn: conn})

	msg, err := client.awaitRegistration(ctx, conn)
	require.Nil(t, msg)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.True(t, conn.IsClosed())
	assert.EqualValues(t, 1, conn.closeCount.Load())
}

func TestTunnelClient_awaitRegistration_ClosesAttemptConnWhenClientConnChanges(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	firstConn := newBlockingRegistrationConn()
	secondConn := newBlockingRegistrationConn()
	t.Cleanup(func() {
		_ = firstConn.Close()
		_ = secondConn.Close()
	})

	client := &TunnelClient{
		streamWindowMiB:     testStreamWindowMiB,
		registrationTimeout: time.Second,
	}
	client.conn.Store(&connBox{conn: firstConn})

	type registrationResult struct {
		msg *TunnelMessage
		err error
	}
	resultCh := make(chan registrationResult, 1)
	go func() {
		msg, err := client.awaitRegistration(ctx, firstConn)
		resultCh <- registrationResult{msg: msg, err: err}
	}()

	select {
	case <-firstConn.receiveStarted:
	case <-time.After(time.Second):
		require.FailNow(t, "registration receive did not start")
	}

	client.conn.Store(&connBox{conn: secondConn})
	cancel()

	select {
	case result := <-resultCh:
		require.Nil(t, result.msg)
		require.ErrorIs(t, result.err, context.Canceled)
	case <-time.After(time.Second):
		require.FailNow(t, "registration did not exit after cancellation")
	}

	assert.True(t, firstConn.IsClosed())
	assert.EqualValues(t, 1, firstConn.closeCount.Load())
	assert.False(t, secondConn.IsClosed())
	assert.EqualValues(t, 0, secondConn.closeCount.Load())
}

func TestTunnelClient_connectAndServeManagedTunnel_WebSocketConfigFallsBackToWebSocket(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	wsConnectedCh := make(chan struct{}, 1)
	managerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tunnel/connect" {
			http.NotFound(w, r)
			return
		}

		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()

		select {
		case wsConnectedCh <- struct{}{}:
		default:
		}

		time.Sleep(100 * time.Millisecond)
	}))
	defer managerServer.Close()

	cfg := &Config{
		MTLS:           NewMTLS(MTLSConfig{ManagerURL: managerServer.URL}),
		AgentTransport: TransportWebSocket,
		AgentToken:     "valid-token",
	}

	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config:          cfg,
		Handler:         http.NotFoundHandler(),
	})
	err := client.connectAndServeManagedTunnel(ctx, http.DefaultClient)
	require.Error(t, err)

	select {
	case <-wsConnectedCh:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "expected websocket fallback connection to manager")
	}
}

func TestTunnelClient_managedTunnelTransports_AutoEnablesGRPCAndWebSocket(t *testing.T) {
	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config: &Config{
			MTLS:           NewMTLS(MTLSConfig{ManagerURL: "http://manager.example.com"}),
			AgentTransport: TransportAuto,
			AgentToken:     "valid-token",
		},
		Handler: http.NotFoundHandler(),
	})

	transports := client.managedTunnelTransports()
	assert.True(t, transports.grpc)
	assert.True(t, transports.websocket)
}

func TestTunnelClient_connectAndServeManagedTunnel_AutoFallsBackToWebSocketWhenGRPCUnavailable(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	managerURL, wsConnectedCh, stopManager := startTestWebSocketTunnelManager(t, ctx)
	defer stopManager()

	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config: &Config{
			MTLS:           NewMTLS(MTLSConfig{ManagerURL: managerURL}),
			AgentTransport: TransportAuto,
			AgentToken:     "valid-token",
		},
		Handler: http.NotFoundHandler(),
	})
	grpcAddr, releaseGRPCAddr := reserveTCPAddress(t)
	defer releaseGRPCAddr()
	client.managerGRPCAddr = grpcAddr
	client.registrationTimeout = 100 * time.Millisecond

	errCh := make(chan error, 1)
	go func() {
		errCh <- client.connectAndServeManagedTunnel(ctx, http.DefaultClient)
	}()

	select {
	case <-wsConnectedCh:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "expected auto transport to fall back to websocket when gRPC is unavailable")
	}

	cancel()

	select {
	case err := <-errCh:
		require.Error(t, err)
	case <-time.After(2 * time.Second):
		require.FailNow(t, "timeout waiting for auto fallback tunnel shutdown")
	}
}

func TestTunnelClient_connectAndServeManagedTunnel_AutoFallsBackToWebSocketWhenGRPCSetupHangs(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	grpcAddr, stopGRPC := startHangingTCPServer(t, ctx)
	defer stopGRPC()

	managerURL, wsConnectedCh, stopManager := startTestWebSocketTunnelManager(t, ctx)
	defer stopManager()

	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config: &Config{
			MTLS:           NewMTLS(MTLSConfig{ManagerURL: managerURL}),
			AgentTransport: TransportAuto,
			AgentToken:     "valid-token",
		},
		Handler: http.NotFoundHandler(),
	})
	client.managerGRPCAddr = grpcAddr
	client.registrationTimeout = 100 * time.Millisecond

	errCh := make(chan error, 1)
	go func() {
		errCh <- client.connectAndServeManagedTunnel(ctx, http.DefaultClient)
	}()

	select {
	case <-wsConnectedCh:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "expected auto transport to fall back to websocket when gRPC setup hangs")
	}

	cancel()

	select {
	case err := <-errCh:
		require.Error(t, err)
	case <-time.After(2 * time.Second):
		require.FailNow(t, "timeout waiting for auto fallback tunnel shutdown")
	}
}

func TestTunnelClient_connectAndServeManagedTunnel_GRPCDoesNotFallbackToWebSocket(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	managerURL, wsConnectedCh, stopManager := startTestWebSocketTunnelManager(t, ctx)
	defer stopManager()

	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config: &Config{
			MTLS:           NewMTLS(MTLSConfig{ManagerURL: managerURL}),
			AgentTransport: TransportGRPC,
			AgentToken:     "valid-token",
		},
		Handler: http.NotFoundHandler(),
	})
	grpcAddr, releaseGRPCAddr := reserveTCPAddress(t)
	defer releaseGRPCAddr()
	client.managerGRPCAddr = grpcAddr
	client.registrationTimeout = 100 * time.Millisecond

	err := client.connectAndServeManagedTunnel(ctx, http.DefaultClient)
	require.Error(t, err)

	select {
	case <-wsConnectedCh:
		require.FailNow(t, "explicit gRPC transport should not fall back to websocket")
	default:
	}
}

func TestTunnelClient_connectAndServeManagedTunnel_OpensGRPCWhenAvailable(t *testing.T) {
	tunnels := NewTunnelRegistry()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	envID := "env-auto-grpc"
	defer tunnels.Unregister(envID)

	resolver := func(ctx context.Context, token string) (string, error) {
		if token != "valid-token" {
			return "", errors.New("invalid token")
		}
		return envID, nil
	}

	tunnelServer := NewTunnelServer(TunnelServerOptions{
		StreamWindowMiB: testStreamWindowMiB,
		Registry:        tunnels,
		Resolver:        resolver,
		MTLS:            NewMTLS(MTLSConfig{}),
	})

	managerURL, stopManager := startTestGRPCTunnelServerOnAPIPath(t, ctx, tunnelServer)
	defer stopManager()

	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config: &Config{
			MTLS:           NewMTLS(MTLSConfig{ManagerURL: managerURL}),
			AgentTransport: TransportGRPC,
			AgentToken:     "valid-token",
		},
		Handler: http.NotFoundHandler(),
	})

	errCh := make(chan error, 1)
	go func() {
		errCh <- client.connectAndServeManagedTunnel(ctx, http.DefaultClient)
	}()

	require.Eventually(t, func() bool {
		tunnel, ok := tunnels.Get(envID).Get()
		if !ok || tunnel == nil || tunnel.Conn == nil || tunnel.Conn.IsClosed() {
			return false
		}
		_, isGRPC := tunnel.Conn.(*GRPCManagerTunnelConn)
		return isGRPC
	}, 3*time.Second, 20*time.Millisecond)

	cancel()

	select {
	case err := <-errCh:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		require.FailNow(t, "timeout waiting for gRPC tunnel shutdown")
	}
}

func startTestWebSocketTunnelManager(t *testing.T, ctx context.Context) (string, <-chan struct{}, func()) {
	t.Helper()

	wsConnectedCh := make(chan struct{}, 1)
	managerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tunnel/connect" {
			http.NotFound(w, r)
			return
		}

		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()

		if _, _, readErr := conn.Read(r.Context()); readErr != nil {
			return
		}

		registerResp, err := json.Marshal(&TunnelMessage{
			Type:          MessageTypeRegisterResponse,
			Accepted:      true,
			EnvironmentID: "env-ws-fallback",
			SessionID:     "session-ws-fallback",
			Capabilities:  []string{tunnelCapabilityMuxGrant},
		})
		if err != nil {
			return
		}
		if writeErr := conn.Write(r.Context(), websocket.MessageText, registerResp); writeErr != nil {
			return
		}

		select {
		case wsConnectedCh <- struct{}{}:
		default:
		}

		<-ctx.Done()
	}))

	return managerServer.URL, wsConnectedCh, managerServer.Close
}

func reserveTCPAddress(t *testing.T) (string, func()) {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	return lis.Addr().String(), func() {
		require.NoError(t, lis.Close())
	}
}

func startHangingTCPServer(t *testing.T, ctx context.Context) (string, func()) {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, acceptErr := lis.Accept()
			if acceptErr != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				<-ctx.Done()
			}()
		}
	}()

	stop := func() {
		_ = lis.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			require.FailNow(t, "timeout waiting for hanging TCP server shutdown")
		}
	}

	return lis.Addr().String(), stop
}

func startTestGRPCTunnelServerOnAPIPath(t *testing.T, ctx context.Context, tunnelServer *TunnelServer) (string, func()) {
	t.Helper()
	return startTestTunnelServiceOnAPIPath(t, ctx, tunnelServer)
}

func startTestTunnelServiceOnAPIPath(t *testing.T, ctx context.Context, service tunnelpb.TunnelServiceServer) (string, func()) {
	t.Helper()

	var serverOptions []grpc.ServerOption
	if tunnelServer, ok := service.(*TunnelServer); ok {
		serverOptions = tunnelServer.GRPCServerOptions()
	}
	grpcServer := grpc.NewServer(serverOptions...)
	tunnelpb.RegisterTunnelServiceServer(grpcServer, service)

	var lc net.ListenConfig
	lis, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
			http.NotFound(w, r)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}

		clone := r.Clone(r.Context())
		if r.URL.Path == "/api/tunnel/connect" {
			clone.URL.Path = tunnelpb.TunnelService_Connect_FullMethodName
		} else {
			clone.URL.Path = strings.TrimPrefix(r.URL.Path, "/api")
		}
		clone.RequestURI = clone.URL.Path
		grpcServer.ServeHTTP(w, clone)
	})

	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)

	httpServer := &http.Server{
		Handler:           handler,
		Protocols:         protocols,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		_ = httpServer.Serve(lis)
	}()

	cleanup := func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer shutdownCancel()
		_ = httpServer.Shutdown(shutdownCtx)
		grpcServer.Stop()
		_ = lis.Close()
	}

	return "http://" + lis.Addr().String(), cleanup
}

func TestTunnelClient_connectAndServeManagedTunnel_AutoDoesNotFallbackWhenEstablishedGRPCSessionDrops(t *testing.T) {
	tunnels := NewTunnelRegistry()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	envID := "env-auto-grpc-drop"
	defer tunnels.Unregister(envID)

	resolver := func(ctx context.Context, token string) (string, error) {
		if token != "valid-token" {
			return "", errors.New("invalid token")
		}
		return envID, nil
	}

	tunnelServer := NewTunnelServer(TunnelServerOptions{
		StreamWindowMiB: testStreamWindowMiB,
		Registry:        tunnels,
		Resolver:        resolver,
		MTLS:            NewMTLS(MTLSConfig{}),
	})

	grpcManagerURL, stopGRPCManager := startTestGRPCTunnelServerOnAPIPath(t, ctx, tunnelServer)
	defer stopGRPCManager()

	wsManagerURL, wsConnectedCh, stopWSManager := startTestWebSocketTunnelManager(t, ctx)
	defer stopWSManager()

	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config: &Config{
			MTLS:           NewMTLS(MTLSConfig{ManagerURL: wsManagerURL}),
			AgentTransport: TransportAuto,
			AgentToken:     "valid-token",
		},
		Handler: http.NotFoundHandler(),
	})
	grpcAddr, err := url.Parse(grpcManagerURL)
	require.NoError(t, err)
	client.managerGRPCAddr = grpcAddr.Host
	client.healthySessionDuration = time.Millisecond

	errCh := make(chan error, 1)
	go func() {
		errCh <- client.connectAndServeManagedTunnel(ctx, http.DefaultClient)
	}()

	var tunnel *AgentTunnel
	require.Eventually(t, func() bool {
		registered, ok := tunnels.Get(envID).Get()
		if !ok || registered == nil || registered.Conn == nil || registered.Conn.IsClosed() {
			return false
		}
		tunnel = registered
		return true
	}, 3*time.Second, 20*time.Millisecond)
	require.Equal(t, TransportGRPC, tunnel.Conn.Transport())

	time.Sleep(5 * time.Millisecond)
	require.NoError(t, tunnel.CloseWithReason("manager restart"))

	select {
	case operationErr := <-errCh:
		require.ErrorIs(t, operationErr, errEstablishedTunnelSessionEnded)
	case <-time.After(3 * time.Second):
		require.FailNow(t, "expected dropped gRPC session to return instead of falling back to websocket")
	}

	select {
	case <-wsConnectedCh:
		require.FailNow(t, "dropped gRPC session must not fall back to websocket")
	default:
	}
	assert.Zero(t, kit.FromPtr(client.preference.Load()).grpcFailures)
	cancel()
}

func TestTunnelClient_connectAndServeManagedTunnel_AutoDoesNotFallbackOnManagerRejection(t *testing.T) {
	tests := []struct {
		assertError      func(t *testing.T, err error)
		name             string
		token            string
		preRegister      bool
		expectWSFallback bool
	}{
		{
			name:  "unauthenticated token",
			token: "wrong-token",
			assertError: func(t *testing.T, err error) {
				t.Helper()
				assert.Equal(t, codes.Unauthenticated, status.Code(err))
				assert.NotContains(t, err.Error(), "websocket fallback failed")
			},
		},
		{
			name:        "explicit registration rejection",
			token:       "valid-token",
			preRegister: true,
			assertError: func(t *testing.T, err error) {
				t.Helper()
				require.ErrorIs(t, err, errTunnelRegistrationRejected)
				assert.NotContains(t, err.Error(), "websocket fallback failed")
			},
		},
		{
			name:             "missing auth headers still falls back to websocket",
			token:            "",
			expectWSFallback: true,
			assertError: func(t *testing.T, err error) {
				t.Helper()
				assert.Contains(t, err.Error(), errAgentTokenRequired)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tunnels := NewTunnelRegistry()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			envID := "env-auto-grpc-reject-" + strings.ReplaceAll(tc.name, " ", "-")
			defer tunnels.Unregister(envID)

			if tc.preRegister {
				existing := NewAgentTunnel(AgentTunnelConfig{
					Conn:          newBlockingRegistrationConn(),
					EnvironmentID: envID,
					AgentInstance: "other-agent-instance",
				})
				reg, err := tunnels.RegisterSession(ctx, existing)
				require.NoError(t, err)
				require.True(t, reg.Accepted)
				defer func() { _ = existing.CloseWithReason("test cleanup") }()
			}

			tunnelServer := NewTunnelServer(TunnelServerOptions{
				StreamWindowMiB: testStreamWindowMiB,
				Registry:        tunnels,
				Resolver: func(ctx context.Context, token string) (string, error) {
					if token != "valid-token" {
						return "", errors.New("invalid token")
					}
					return envID, nil
				},
				MTLS: NewMTLS(MTLSConfig{}),
			})

			grpcManagerURL, stopGRPCManager := startTestGRPCTunnelServerOnAPIPath(t, ctx, tunnelServer)
			defer stopGRPCManager()

			wsManagerURL, wsConnectedCh, stopWSManager := startTestWebSocketTunnelManager(t, ctx)
			defer stopWSManager()

			client := NewTunnelClient(TunnelClientConfig{
				StreamWindowMiB: testStreamWindowMiB,
				ReadinessProbe:  testReadinessProbe,
				Config: &Config{
					MTLS:           NewMTLS(MTLSConfig{ManagerURL: wsManagerURL}),
					AgentTransport: TransportAuto,
					AgentToken:     tc.token,
				},
				Handler: http.NotFoundHandler(),
			})
			grpcAddr, err := url.Parse(grpcManagerURL)
			require.NoError(t, err)
			client.managerGRPCAddr = grpcAddr.Host

			if tc.expectWSFallback {
				errCh := make(chan error, 1)
				go func() {
					errCh <- client.connectAndServeManagedTunnel(ctx, http.DefaultClient)
				}()
				select {
				case <-wsConnectedCh:
				case <-time.After(2 * time.Second):
					require.FailNow(t, "expected websocket fallback when gRPC auth headers are missing")
				}
				cancel()
				err = <-errCh
				require.Error(t, err)
				tc.assertError(t, err)
				return
			}

			err = client.connectAndServeManagedTunnel(ctx, http.DefaultClient)
			require.Error(t, err)
			tc.assertError(t, err)

			select {
			case <-wsConnectedCh:
				require.FailNow(t, "manager rejection over gRPC must not fall back to websocket")
			default:
			}
			assert.Zero(t, kit.FromPtr(client.preference.Load()).grpcFailures)
		})
	}
}

func (f *fakeTunnelConn) Send(*TunnelMessage) error {
	return f.sendErr
}

func (f *fakeTunnelConn) Receive() (*TunnelMessage, error) {
	if f.receiveErr == nil {
		return nil, errors.New("not implemented")
	}
	return nil, f.receiveErr
}

func (f *fakeTunnelConn) muxConn(context.Context) *muxConn {
	return nil
}

func (f *fakeTunnelConn) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeTunnelConn) IsClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

func (f *fakeTunnelConn) Transport() string {
	if f.transport == "" {
		return TransportWebSocket
	}
	return f.transport
}

func TestTunnelClient_serveTunnelSession_GRPCSendEOFSurfacesRegistrationError(t *testing.T) {
	conn := &fakeTunnelConn{
		sendErr:    io.EOF,
		receiveErr: status.Error(codes.Unauthenticated, "invalid agent token"),
		transport:  TransportGRPC,
	}
	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config:          &Config{MTLS: NewMTLS(MTLSConfig{})},
		Handler:         http.NotFoundHandler(),
	})

	err := client.serveTunnelSession(t.Context(), conn, "manager.test")
	require.Error(t, err)
	assert.Equal(t, codes.Unauthenticated, status.Code(err))
	assert.Contains(t, err.Error(), "invalid agent token")
}

func TestConnectAndServeWebSocket_CancelUnblocksMessageLoop(t *testing.T) {
	registered := make(chan struct{})
	managerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()

		_, _, err = conn.Read(r.Context())
		if err != nil {
			return
		}
		registerResp, _ := json.Marshal(&TunnelMessage{
			Type:         MessageTypeRegisterResponse,
			Accepted:     true,
			SessionID:    "session-cancel",
			Capabilities: []string{tunnelCapabilityMuxGrant},
		})
		_ = conn.Write(r.Context(), websocket.MessageText, registerResp)
		close(registered)
		for {
			if _, _, readErr := conn.Read(r.Context()); readErr != nil {
				return
			}
		}
	}))
	defer managerServer.Close()

	cfg := &Config{
		MTLS:           NewMTLS(MTLSConfig{ManagerURL: managerServer.URL}),
		AgentTransport: TransportWebSocket,
		AgentToken:     "test-token",
	}
	client := NewTunnelClient(TunnelClientConfig{
		StreamWindowMiB: testStreamWindowMiB,
		ReadinessProbe:  testReadinessProbe,
		Config:          cfg,
		Handler:         http.NotFoundHandler(),
	})

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- client.connectAndServeWebSocket(ctx, http.DefaultClient) }()

	select {
	case <-registered:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for registration")
	}
	cancel()

	select {
	case err := <-done:
		require.Error(t, err)
		// Cancellation must close the socket and unblock the message loop promptly.
	case <-time.After(5 * time.Second):
		require.FailNow(t, "messageLoop did not unblock after context cancellation")
	}
}
