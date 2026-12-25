package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func createTestConn(t testing.TB) *websocket.Conn {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		// Block until the peer closes so close handshakes complete promptly.
		_, _, _ = conn.Read(r.Context())
	}))
	t.Cleanup(server.Close)

	url := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, _, err := websocket.Dial(t.Context(), url, nil)
	require.NoError(t, err)
	return conn
}

func TestTunnelRegistryForgetIgnoresLateCallbacks(t *testing.T) {
	registry := NewTunnelRegistry()
	tunnel := newLeaseTestTunnel(t, "deleted", true)
	registerTestTunnel(t, registry, tunnel)
	server := &TunnelServer{
		registry: registry,
		resolver: func(context.Context, string) (string, error) { return tunnel.EnvironmentID, nil },
		MTLS:     NewMTLS(MTLSConfig{}),
	}
	renew := server.muxLeaseHandler(t.Context(), tunnel)
	identity, err := server.resolveEnvironment(t.Context(), "valid-token", nil)
	require.NoError(t, err)
	ctx := context.WithValue(t.Context(), streamIdentityKey{}, identity)

	registry.Forget(t.Context(), tunnel.EnvironmentID)
	late := newLeaseTestTunnel(t, tunnel.EnvironmentID, true)
	result, err := registry.RegisterSession(ctx, late)
	require.NoError(t, err)
	assert.False(t, result.Accepted)
	assert.False(t, registry.MarkSessionSynced(tunnel.EnvironmentID))
	registry.recordDisconnect(t.Context(), tunnel)
	recorder := httptest.NewRecorder()
	renew.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodPost, muxLeasePath, http.NoBody))

	assert.Equal(t, http.StatusGone, recorder.Code)
	assert.True(t, tunnel.Conn.IsClosed())
	assert.True(t, registry.Get(tunnel.EnvironmentID).IsAbsent())
	assert.True(t, registry.History(tunnel.EnvironmentID).IsAbsent())
	_, leased := registry.leases.Load(tunnel.EnvironmentID)
	assert.False(t, leased)
}

func TestTunnelRegistry_RegisterSessionRejectsCompetingAgent(t *testing.T) {
	r := NewTunnelRegistry()
	envID := "env-session-reject"

	conn1 := createTestConn(t)
	defer func() { _ = conn1.CloseNow() }()
	tunnel1 := NewAgentTunnel(AgentTunnelConfig{
		Conn:          NewWebSocketTunnelConn(conn1),
		EnvironmentID: envID,
		SessionID:     "session-a",
		AgentInstance: "agent-a",
	})

	result, err := r.RegisterSession(t.Context(), tunnel1)
	require.NoError(t, err)
	assert.Equal(t, RegisterResult{Accepted: true}, result)

	conn2 := createTestConn(t)
	defer func() { _ = conn2.CloseNow() }()
	tunnel2 := NewAgentTunnel(AgentTunnelConfig{
		Conn:          NewWebSocketTunnelConn(conn2),
		EnvironmentID: envID,
		SessionID:     "session-b",
		AgentInstance: "agent-b",
	})

	result, err = r.RegisterSession(t.Context(), tunnel2)
	require.NoError(t, err)
	assert.Equal(t, RegisterResult{Reason: "another agent session is already active"}, result)

	got, ok := r.Get(envID).Get()
	assert.True(t, ok)
	assert.Equal(t, tunnel1, got)
	assert.False(t, tunnel1.Conn.IsClosed())
}

func TestTunnelRegistry_RegisterSessionReplacesSameAgentInstance(t *testing.T) {
	r := NewTunnelRegistry()
	envID := "env-session-replace"

	conn1 := createTestConn(t)
	defer func() { _ = conn1.CloseNow() }()
	tunnel1 := NewAgentTunnel(AgentTunnelConfig{
		Conn:          NewWebSocketTunnelConn(conn1),
		EnvironmentID: envID,
		SessionID:     "session-a",
		AgentInstance: "agent-a",
	})
	result, err := r.RegisterSession(t.Context(), tunnel1)
	require.NoError(t, err)
	assert.Equal(t, RegisterResult{Accepted: true}, result)

	conn2 := createTestConn(t)
	defer func() { _ = conn2.CloseNow() }()
	tunnel2 := NewAgentTunnel(AgentTunnelConfig{
		Conn:          NewWebSocketTunnelConn(conn2),
		EnvironmentID: envID,
		SessionID:     "session-b",
		AgentInstance: "agent-a",
	})
	result, err = r.RegisterSession(t.Context(), tunnel2)
	require.NoError(t, err)
	assert.Equal(t, RegisterResult{Accepted: true}, result)
	assert.True(t, tunnel1.Conn.IsClosed())

	got, ok := r.Get(envID).Get()
	assert.True(t, ok)
	assert.Equal(t, tunnel2, got)
}

func TestTunnelRegistry_CleanupStale(t *testing.T) {
	r := NewTunnelRegistry()
	envID := "env-1"

	conn := createTestConn(t)
	defer func() { _ = conn.CloseNow() }()
	tunnel := newWebSocketAgentTunnel(envID, conn)

	tunnel.mu.Lock()
	tunnel.LastHeartbeat = time.Now().Add(-10 * time.Minute)
	tunnel.mu.Unlock()

	registerTestTunnel(t, r, tunnel)

	removed := r.CleanupStale(t.Context(), 5*time.Minute)
	require.Len(t, removed, 1)
	assert.Same(t, tunnel, removed[0])

	_, ok := r.Get(envID).Get()
	assert.False(t, ok)
	assert.True(t, tunnel.Conn.IsClosed())
}

func registerTestTunnel(tb testing.TB, registry *TunnelRegistry, tunnel *AgentTunnel) {
	tb.Helper()
	result, err := registry.RegisterSession(tb.Context(), tunnel)
	require.NoError(tb, err)
	require.True(tb, result.Accepted, result.Reason)
}
