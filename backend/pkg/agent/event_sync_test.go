package agent

import (
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestPublishEventToManager_NoActiveTunnel(t *testing.T) {
	activeAgentEvents.Store(nil)

	err := PublishEventToManager(t.Context(), &TunnelEvent{
		Type:  "container.start",
		Title: "Container started",
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNoActiveAgentTunnel)
}
