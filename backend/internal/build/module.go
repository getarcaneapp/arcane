package build

import (
	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/build/children/workspace"
	uploadInternal "getarcane.dev/arcane/v3/internal/upload"
)

func RegisterBuildWorkspaces(api huma.API, buildService *BuildService, uploadService *uploadInternal.UploadService) {
	var workspaceService *workspace.Service
	if buildService != nil {
		workspaceService = buildService.workspace
	}
	workspace.Register(api, workspaceService, uploadService)
}
