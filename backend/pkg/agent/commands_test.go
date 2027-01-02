package agent

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

func TestResolveCommandName(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		method    string
		path      string
		command   string
		stream    bool
		shouldHit bool
	}{
		{name: "container edit config wrong method", method: "POST", path: "/api/agents/0/containers/abc/config", command: "container.edit_config", shouldHit: false},
		{name: "container edit stream rejected", method: "PUT", path: "/api/agents/0/containers/abc/config", stream: true, command: "container.edit", shouldHit: false},
		{name: "container action", method: "POST", path: "/api/agents/0/containers/abc?action=start", command: "container.action", shouldHit: true},
		{name: "volume named backups inspect", method: "GET", path: "/api/agents/0/volumes/backups", command: "volume.inspect", shouldHit: true},
		{name: "volume named counts usage", method: "GET", path: "/api/agents/0/volumes/counts/usage", command: "volume.usage", shouldHit: true},
		{name: "volume backup download keeps static branch", method: "GET", path: "/api/agents/0/volumes/backups/b1/download", command: "volume.backup.download", shouldHit: true},
		{name: "project logs stream", method: "GET", path: "/api/agents/0/ws/projects/p1/logs", stream: true, command: "project.logs.stream", shouldHit: true},
		{name: "project metrics breakdown", method: "GET", path: "/api/agents/0/metrics/projects", command: "metrics.projects", shouldHit: true},
		{name: "unknown", method: "PATCH", path: "/api/agents/0/containers", shouldHit: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			command, ok := ResolveCommandName(tc.method, tc.path, tc.stream).Get()
			require.Equal(t, tc.shouldHit, ok)
			if tc.shouldHit {
				require.Equal(t, tc.command, command)
			}
		})
	}
}
