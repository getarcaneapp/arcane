package agent

import (
	"net/http"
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
		{name: "container list", method: "GET", path: "/api/agents/0/containers", command: "container.list", shouldHit: true},
		{
			name:      "Swarm task hostname lookup",
			method:    http.MethodPost,
			path:      "/api/agents/0/containers/swarm-tasks/hostnames",
			command:   "container.swarm_task_hostnames",
			shouldHit: true,
		},
		{name: "container edit config", method: "GET", path: "/api/agents/0/containers/abc/config", command: "container.edit_config", shouldHit: true},
		{name: "container edit", method: "PUT", path: "/api/agents/0/containers/abc/config", command: "container.edit", shouldHit: true},
		{name: "container edit config wrong method", method: "POST", path: "/api/agents/0/containers/abc/config", command: "container.edit_config", shouldHit: false},
		{name: "container edit wrong method", method: "DELETE", path: "/api/agents/0/containers/abc/config", command: "container.edit", shouldHit: false},
		{
			name:      "container edit config stream rejected",
			method:    "GET",
			path:      "/api/agents/0/containers/abc/config",
			stream:    true,
			command:   "container.edit_config",
			shouldHit: false,
		},
		{name: "container edit stream rejected", method: "PUT", path: "/api/agents/0/containers/abc/config", stream: true, command: "container.edit", shouldHit: false},
		{name: "container action", method: "POST", path: "/api/agents/0/containers/abc?action=start", command: "container.action", shouldHit: true},
		{
			name:      "volume workspace download",
			method:    "GET",
			path:      "/api/agents/0/volumes/data/workspace/file/download?relativePath=notes/readme.txt",
			command:   "volume.workspace.download",
			shouldHit: true,
		},
		{name: "volume workspace list", method: "GET", path: "/api/agents/0/volumes/data/workspace", command: "volume.workspace.list", shouldHit: true},
		{name: "volume named backups inspect", method: "GET", path: "/api/agents/0/volumes/backups", command: "volume.inspect", shouldHit: true},
		{name: "volume named backups workspace", method: "GET", path: "/api/agents/0/volumes/backups/workspace", command: "volume.workspace.list", shouldHit: true},
		{name: "volume named counts usage", method: "GET", path: "/api/agents/0/volumes/counts/usage", command: "volume.usage", shouldHit: true},
		{name: "volume named sizes backups", method: "GET", path: "/api/agents/0/volumes/sizes/backups", command: "volume.backup.list", shouldHit: true},
		{name: "volume backup download keeps static branch", method: "GET", path: "/api/agents/0/volumes/backups/b1/download", command: "volume.backup.download", shouldHit: true},
		{
			name:      "volume workspace read file",
			method:    "GET",
			path:      "/api/agents/0/volumes/data/workspace/file?relativePath=notes/readme.txt",
			command:   "volume.workspace.read_file",
			shouldHit: true,
		},
		{name: "volume workspace update", method: "PATCH", path: "/api/agents/0/volumes/data/workspace", command: "volume.workspace.update", shouldHit: true},
		{name: "project workspace list", method: "GET", path: "/api/agents/0/projects/p1/workspace", command: "project.workspace.list", shouldHit: true},
		{
			name:      "project workspace read file",
			method:    "GET",
			path:      "/api/agents/0/projects/p1/workspace/file?relativePath=notes/readme.txt",
			command:   "project.workspace.read_file",
			shouldHit: true,
		},
		{
			name:      "project workspace download",
			method:    "GET",
			path:      "/api/agents/0/projects/p1/workspace/file/download?relativePath=notes/readme.txt",
			command:   "project.workspace.download",
			shouldHit: true,
		},
		{name: "project workspace update", method: "PATCH", path: "/api/agents/0/projects/p1/workspace", command: "project.workspace.update", shouldHit: true},
		{name: "build workspace list", method: "GET", path: "/api/agents/0/builds/workspace", command: "build_workspace.list", shouldHit: true},
		{
			name:      "build workspace read file",
			method:    "GET",
			path:      "/api/agents/0/builds/workspace/file?relativePath=app/Dockerfile",
			command:   "build_workspace.read_file",
			shouldHit: true,
		},
		{
			name:      "build workspace download",
			method:    "GET",
			path:      "/api/agents/0/builds/workspace/file/download?relativePath=app/Dockerfile",
			command:   "build_workspace.download",
			shouldHit: true,
		},
		{name: "build workspace update", method: "PATCH", path: "/api/agents/0/builds/workspace", command: "build_workspace.update", shouldHit: true},
		{name: "build workspace upload", method: "POST", path: "/api/agents/0/builds/workspace/upload", command: "build_workspace.upload", shouldHit: true},
		{name: "legacy build workspace browse absent", method: "GET", path: "/api/agents/0/builds/browse", shouldHit: false},
		{name: "legacy project files absent", method: "GET", path: "/api/agents/0/projects/p1/files", shouldHit: false},
		{name: "legacy project includes absent", method: "PUT", path: "/api/agents/0/projects/p1/includes", shouldHit: false},
		{name: "legacy volume browse absent", method: "GET", path: "/api/agents/0/volumes/data/browse", shouldHit: false},
		{name: "legacy volume files absent", method: "GET", path: "/api/agents/0/volumes/data/files", shouldHit: false},
		{name: "project logs stream", method: "GET", path: "/api/agents/0/ws/projects/p1/logs", stream: true, command: "project.logs.stream", shouldHit: true},
		{name: "project updates", method: "GET", path: "/api/agents/0/projects/p1/updates", command: "project.updates", shouldHit: true},
		{name: "project action", method: "POST", path: "/api/agents/0/projects/p1?action=archive", command: "project.action", shouldHit: true},
		{name: "activity list", method: "GET", path: "/api/agents/0/activities?limit=50", command: "activity.list", shouldHit: true},
		{name: "activity inspect", method: "GET", path: "/api/agents/0/activities/activity-1", command: "activity.inspect", shouldHit: true},
		{name: "activity cancel", method: "POST", path: "/api/agents/0/activities/activity-1?action=cancel", command: "activity.action", shouldHit: true},
		{name: "activity history clear", method: "DELETE", path: "/api/agents/0/activities/history", command: "activity.history.clear", shouldHit: true},
		{name: "health", method: "HEAD", path: "/api/agents/0/system/health", command: "system.health", shouldHit: true},
		{name: "swarm node identity", method: "GET", path: "/api/swarm/identity", command: "swarm.node_identity", shouldHit: true},
		{name: "ports list", method: "GET", path: "/api/agents/0/ports?limit=20", command: "port.list", shouldHit: true},
		{name: "network topology", method: "GET", path: "/api/agents/0/networks/topology", command: "network.topology", shouldHit: true},
		{name: "container auto-update", method: "PUT", path: "/api/agents/0/containers/abc/autoupdate", command: "container.auto_update.set", shouldHit: true},
		{name: "project update services", method: "POST", path: "/api/agents/0/projects/p1?action=updateservices&services=web", command: "project.action", shouldHit: true},
		{name: "swarm services list", method: "GET", path: "/api/agents/0/swarm/services", command: "swarm.service.list", shouldHit: true},
		{name: "global project backup options", method: "GET", path: "/api/backups/projects/options", command: "project.backup.global.options", shouldHit: true},
		{name: "global project backup config update", method: "PUT", path: "/api/backups/projects/config", command: "project.backup.global.config.update", shouldHit: true},
		{name: "global project backup run", method: "POST", path: "/api/backups/projects/run", command: "project.backup.global.run", shouldHit: true},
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

func TestBuildCommandRouteIndexPanicsOnDuplicateRoute(t *testing.T) {
	t.Parallel()

	require.Panics(t, func() {
		buildCommandRouteIndex([]CommandRoute{
			{Method: http.MethodGet, PathPattern: "/api/test/{id}", CommandName: "test.one"},
			{Method: http.MethodGet, PathPattern: "/api/test/{id}", CommandName: "test.two"},
		})
	})
}
