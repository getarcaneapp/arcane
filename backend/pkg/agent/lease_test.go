package agent

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
)

type (
	leaseRoundTripper struct {
		paths  []string
		status int
	}
)

func testReadinessProbe(context.Context) error {
	return nil
}

func newLeaseTestTunnel(t *testing.T, envID string, capable bool) *AgentTunnel {
	t.Helper()
	conn := createTestConn(t)
	t.Cleanup(func() {
		_ = conn.CloseNow()
	})
	capabilities := []string{tunnelCapabilityMux}
	if capable {
		capabilities = append(capabilities, tunnelCapabilityReadinessLease)
	}
	return NewAgentTunnel(AgentTunnelConfig{
		Conn:          NewWebSocketTunnelConn(conn),
		EnvironmentID: envID,
		Capabilities:  capabilities,
	})
}

func (rt *leaseRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.paths = append(rt.paths, req.URL.Path)
	return &http.Response{
		StatusCode: rt.status,
		Body:       http.NoBody,
		Request:    req,
	}, nil
}

func TestTunnelClientRenewLease(t *testing.T) {
	tests := []struct {
		probeErr  error
		name      string
		wantPaths []string
		status    int
		wantErr   bool
	}{
		{
			name:      "healthy agent renews",
			status:    http.StatusNoContent,
			wantPaths: []string{muxLeasePath},
		},
		{
			name:     "failed probe skips renewal",
			probeErr: errors.New("docker ping failed"),
			status:   http.StatusNoContent,
			wantErr:  true,
		},
		{
			name:      "manager rejection is reported",
			status:    http.StatusNotFound,
			wantPaths: []string{muxLeasePath},
			wantErr:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := &leaseRoundTripper{status: tt.status}
			client := &TunnelClient{
				readinessProbe: func(context.Context) error {
					return tt.probeErr
				},
			}
			err := client.renewLease(t.Context(), &http.Client{Transport: transport})
			assert.Equal(t, tt.wantErr, err != nil)
			assert.Equal(t, tt.wantPaths, transport.paths)
		})
	}
}
