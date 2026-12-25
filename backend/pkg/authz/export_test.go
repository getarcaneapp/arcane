package authz

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

func TestPermissionConditionsRequired(t *testing.T) {
	require.Equal(t, []string{PermVolumesUpload, PermVolumesDelete}, VolumeWorkspaceConditions.Required("fileChanges.operation", "rename"))
	require.Equal(t, []string{PermImagesPush}, BuildPushConditions.Required("push", "true"))
	require.Empty(t, BuildPushConditions.Required("push", "false"))
	require.Empty(t, UploadKindConditions.Required("kind", "unknown"))
	require.Equal(t, []string{PermProjectsDown, PermProjectsDeploy}, ProjectExportConditions.Required("stopProject", "true"))
	require.Equal(t, []string{PermGitOpsBackup}, GitOpsSyncModeConditions.Required("mode", "backup"))
	require.Equal(t, []string{PermGitOpsBidirectional}, GitOpsSyncModeConditions.Required("mode", "bidirectional"))
	require.Equal(t, []string{PermGitOpsBidirectional}, GitOpsModeConditions.Required("mode", "bidirectional"))
}
