package authz

import (
	"slices"

	"getarcane.dev/types/v3"
)

type (
	PermissionCondition struct {
		In         string `json:"in"`
		Field      string `json:"field"`
		Value      string `json:"value"`
		Permission string `json:"permission"`
	}

	PermissionConditions []PermissionCondition
)

const (
	ConditionInQuery    = "query"
	ConditionInPath     = "path"
	ConditionInBody     = "body"
	ConditionInMessage  = "message"
	ConditionInResource = "resource"
)

var (
	BuildPushConditions = PermissionConditions{
		{
			In:         ConditionInBody,
			Field:      "push",
			Value:      "true",
			Permission: PermImagesPush,
		},
	}

	GitOpsPreDeployConditions = PermissionConditions{
		{
			In:         ConditionInBody,
			Field:      "preDeploy",
			Value:      "true",
			Permission: PermGitOpsLifecycle,
		},
	}

	GitOpsModeConditions = PermissionConditions{
		{
			In:         ConditionInBody,
			Field:      "mode",
			Value:      types.GitOpsSyncModeBackup,
			Permission: PermGitOpsBackup,
		}, {
			In:         ConditionInBody,
			Field:      "mode",
			Value:      types.GitOpsSyncModeBidirectional,
			Permission: PermGitOpsBidirectional,
		},
	}

	GitOpsSyncModeConditions = PermissionConditions{
		{
			In:         ConditionInResource,
			Field:      "mode",
			Value:      types.GitOpsSyncModeBackup,
			Permission: PermGitOpsBackup,
		}, {
			In:         ConditionInResource,
			Field:      "mode",
			Value:      types.GitOpsSyncModeBidirectional,
			Permission: PermGitOpsBidirectional,
		},
	}

	GitOpsBackupResolveConditions = PermissionConditions{
		{
			In:         ConditionInResource,
			Field:      "mode",
			Value:      types.GitOpsSyncModeBackup,
			Permission: PermGitOpsBackup,
		}, {
			In:         ConditionInResource,
			Field:      "mode",
			Value:      types.GitOpsSyncModeBidirectional,
			Permission: PermGitOpsBidirectional,
		}, {
			In:         ConditionInResource,
			Field:      "mode",
			Value:      types.GitOpsSyncModeBidirectional,
			Permission: PermGitOpsSync,
		},
	}

	GitOpsRemoveStackConditions = PermissionConditions{
		{
			In:         ConditionInQuery,
			Field:      "removeStack",
			Value:      "true",
			Permission: PermSwarmStacksDelete,
		},
	}

	// The value is the kind of target the discovery sync destroys.
	GitOpsDiscoverPruneConditions = PermissionConditions{
		{
			In:         ConditionInBody,
			Field:      "discoverPrune",
			Value:      "project",
			Permission: PermProjectsDelete,
		}, {
			In:         ConditionInBody,
			Field:      "discoverPrune",
			Value:      "swarm_stack",
			Permission: PermSwarmStacksDelete,
		},
	}

	VolumeUploadRestoreConditions = PermissionConditions{
		{
			In:         ConditionInBody,
			Field:      "composeVolume",
			Value:      "true",
			Permission: PermVolumesCreate,
		},
	}

	UploadKindConditions = PermissionConditions{
		{
			In:         ConditionInPath,
			Field:      "kind",
			Value:      types.UploadKindImage,
			Permission: PermImagesUpload,
		},
		{
			In:         ConditionInPath,
			Field:      "kind",
			Value:      types.UploadKindVolumeBackup,
			Permission: PermVolumesUpload,
		},
		{
			In:         ConditionInPath,
			Field:      "kind",
			Value:      types.UploadKindBuildWorkspace,
			Permission: PermBuildWorkspacesCreate,
		},
		{
			In:         ConditionInPath,
			Field:      "kind",
			Value:      types.UploadKindProjectArchive,
			Permission: PermProjectsCreate,
		},
	}

	UploadDownloadConditions = PermissionConditions{
		{
			In:         ConditionInPath,
			Field:      "kind",
			Value:      types.UploadKindVolumeBackup,
			Permission: PermVolumesBackup,
		},
		{
			In:         ConditionInPath,
			Field:      "kind",
			Value:      types.UploadKindProjectArchive,
			Permission: PermProjectsExport,
		},
	}

	ProjectExportConditions = PermissionConditions{
		{
			In:         ConditionInBody,
			Field:      "volumes",
			Value:      "true",
			Permission: PermVolumesBackup,
		},
		{
			In:         ConditionInBody,
			Field:      "stopProject",
			Value:      "true",
			Permission: PermProjectsDown,
		},
		{
			In:         ConditionInBody,
			Field:      "stopProject",
			Value:      "true",
			Permission: PermProjectsDeploy,
		},
	}

	ProjectImportConditions = PermissionConditions{
		{
			In:         ConditionInBody,
			Field:      "start",
			Value:      "true",
			Permission: PermProjectsDeploy,
		},
	}

	BuildWorkspaceConditions = PermissionConditions{
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpCreateFile,
			Permission: PermBuildWorkspacesCreate,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpCreateFolder,
			Permission: PermBuildWorkspacesCreate,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpUpdateFile,
			Permission: PermBuildWorkspacesCreate,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpRename,
			Permission: PermBuildWorkspacesCreate,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpRename,
			Permission: PermBuildWorkspacesDelete,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpMove,
			Permission: PermBuildWorkspacesCreate,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpMove,
			Permission: PermBuildWorkspacesDelete,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpDelete,
			Permission: PermBuildWorkspacesDelete,
		},
	}

	VolumeWorkspaceConditions = PermissionConditions{
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpCreateFile,
			Permission: PermVolumesUpload,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpCreateFolder,
			Permission: PermVolumesUpload,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpUpdateFile,
			Permission: PermVolumesUpload,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpRename,
			Permission: PermVolumesUpload,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpRename,
			Permission: PermVolumesDelete,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpMove,
			Permission: PermVolumesUpload,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpMove,
			Permission: PermVolumesDelete,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpDelete,
			Permission: PermVolumesDelete,
		},
		{
			In:         ConditionInBody,
			Field:      "fileChanges.operation",
			Value:      types.FileOpRestoreFile,
			Permission: PermVolumesBackup,
		},
	}
)

func (c PermissionConditions) Required(field, value string) []string {
	var perms []string
	for _, condition := range c {
		if condition.Field == field && condition.Value == value && !slices.Contains(perms, condition.Permission) {
			perms = append(perms, condition.Permission)
		}
	}
	return perms
}
