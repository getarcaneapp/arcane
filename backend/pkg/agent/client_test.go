package agent

import (
	"net/http"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestTunnelClientStart_GRPCValidation(t *testing.T) {
	ctx := t.Context()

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
