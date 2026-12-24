package nodes

import (
	"errors"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/types/v3"
)

func TestDescribeSwarmJoinFailure(t *testing.T) {
	const token = "SWMTKN-1-secret"
	statusErr := func(code int, body string) error {
		return errors.Join(&agent.StatusError{StatusCode: code, Body: []byte(body)})
	}

	require.Equal(t,
		"failed to join swarm: Timeout was reached before node joined using [redacted]",
		describeSwarmJoinFailure(
			statusErr(
				500,
				"{\"title\":\"Internal Server Error\",\"status\":500,\"detail\":\"failed to join swarm: Timeout was reached be"+
					"fore node joined using "+token+`"}`,
			),
			token,
		),
	)
	require.Equal(t, "legacy join failure", describeSwarmJoinFailure(statusErr(400, `{"success":false,"error":"legacy join failure"}`), token))
	require.Equal(t, "swarm join failed with HTTP 502 from the target agent", describeSwarmJoinFailure(statusErr(502, "<html>bad gateway</html>"), token))
	require.Equal(t, "swarm join failed with HTTP 404 from the target agent", describeSwarmJoinFailure(statusErr(404, ""), token))
	require.Equal(t,
		"failed to send request to environment agent: dial tcp 10.0.0.9:3552: connect: connection refused",
		describeSwarmJoinFailure(errors.New("failed to send request to environment agent: dial tcp 10.0.0.9:3552: connect: connection refused"), token),
	)
	require.Equal(t, "token [redacted] rejected", describeSwarmJoinFailure(errors.New("token "+token+" rejected"), token))
}

func TestService_BuildNodeAgentStatus(t *testing.T) {
	const nodeID = "node-abc"
	now := time.Now()
	svc := &Service{}

	tests := []struct {
		name    string
		env     *environmentInternal.Environment
		runtime swarmNodeAgentRuntime
		want    types.NodeAgentState
	}{
		{
			name:    "no runtime activity and never paired stays pending",
			env:     &environmentInternal.Environment{Status: string(environmentInternal.EnvironmentStatusPending)},
			runtime: swarmNodeAgentRuntime{},
			want:    types.NodeAgentStatePending,
		},
		{
			name:    "tunnel with mismatched identity reports mismatched",
			env:     &environmentInternal.Environment{Status: string(environmentInternal.EnvironmentStatusOnline)},
			runtime: swarmNodeAgentRuntime{connected: true, identity: &SwarmNodeIdentity{SwarmNodeID: "other-node", SwarmActive: true}},
			want:    types.NodeAgentStateMismatched,
		},
		{
			name:    "tunnel connected without identity probe reports connected",
			env:     &environmentInternal.Environment{Status: string(environmentInternal.EnvironmentStatusPending)},
			runtime: swarmNodeAgentRuntime{connected: true},
			want:    types.NodeAgentStateConnected,
		},
		{
			name:    "previously seen agent with no activity reports offline",
			env:     &environmentInternal.Environment{Status: string(environmentInternal.EnvironmentStatusOnline), LastSeen: &now},
			runtime: swarmNodeAgentRuntime{},
			want:    types.NodeAgentStateOffline,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := svc.buildNodeAgentStatus(nodeID, tt.env, tt.runtime)
			require.Equal(t, tt.want, got.State)
		})
	}
}
