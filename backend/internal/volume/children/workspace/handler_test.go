package workspace

import (
	"context"
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

func volumeWorkspacePermissionContext(t *testing.T, environmentID string, permissions ...string) context.Context {
	permissionSet := authz.NewPermissionSet()
	permissionSet.AddEnv(environmentID, permissions...)
	return context.WithValue(t.Context(), middleware.ContextKeyUserPermissions, permissionSet)
}

func TestRequireVolumeWorkspacePermissions(t *testing.T) {
	const (
		environmentID = "env-1"
		volumeName    = "vol-1"
	)
	h := &Handler{}
	create := []types.VolumeWorkspaceFileChange{{Operation: types.FileOpCreateFile}}
	rename := []types.VolumeWorkspaceFileChange{{Operation: types.FileOpRename}}
	remove := []types.VolumeWorkspaceFileChange{{Operation: types.FileOpDelete}}
	restore := []types.VolumeWorkspaceFileChange{{Operation: types.FileOpRestoreFile}}

	require.Error(t, h.requireVolumeWorkspacePermissions(t.Context(), environmentID, volumeName, create))
	require.NoError(t, h.requireVolumeWorkspacePermissions(
		volumeWorkspacePermissionContext(t, environmentID, authz.PermVolumesUpload), environmentID, volumeName, create,
	))
	require.Error(t, h.requireVolumeWorkspacePermissions(
		volumeWorkspacePermissionContext(t, environmentID, authz.PermVolumesUpload), environmentID, volumeName, rename,
	))
	require.NoError(t, h.requireVolumeWorkspacePermissions(
		volumeWorkspacePermissionContext(t, environmentID, authz.PermVolumesUpload, authz.PermVolumesDelete), environmentID, volumeName, rename,
	))
	require.NoError(t, h.requireVolumeWorkspacePermissions(
		volumeWorkspacePermissionContext(t, environmentID, authz.PermVolumesDelete), environmentID, volumeName, remove,
	))
	require.NoError(t, h.requireVolumeWorkspacePermissions(
		volumeWorkspacePermissionContext(t, environmentID, authz.PermVolumesBackup), environmentID, volumeName, restore,
	))
	require.Error(t, h.requireVolumeWorkspacePermissions(
		volumeWorkspacePermissionContext(t, "env-2", authz.PermVolumesUpload), environmentID, volumeName, create,
	))
}
