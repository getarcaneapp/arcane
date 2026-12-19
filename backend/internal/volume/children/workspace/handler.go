package workspace

import (
	"context"
	"errors"
	"mime/multipart"
	"path"

	"github.com/danielgtaylor/huma/v2"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
)

type (
	Handler struct {
		service           *Service
		activityService   *activityInternal.ActivityService
		appCtx            context.Context
		checkVolumeAccess func(ctx context.Context, envID, perm, volumeName string) error
	}

	GetVolumeWorkspaceInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		VolumeName    string `path:"volumeName" doc:"Volume name"`
		Path          string `query:"path" doc:"Folder path relative to the volume workspace root; empty lists the root"`
	}

	GetVolumeWorkspaceFileInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		VolumeName    string `path:"volumeName" doc:"Volume name"`
		RelativePath  string `query:"relativePath" doc:"Path relative to the volume workspace root"`
	}

	UpdateVolumeWorkspaceInput struct {
		RawBody       multipart.Form `contentType:"multipart/form-data"`
		EnvironmentID string         `path:"id" doc:"Environment ID"`
		VolumeName    string         `path:"volumeName" doc:"Volume name"`
	}
)

func NewHandler(
	service *Service,
	activityService *activityInternal.ActivityService,
	appCtx context.Context,
	checkVolumeAccess func(ctx context.Context, envID, perm, volumeName string) error,
) *Handler {
	return &Handler{service: service, activityService: activityService, appCtx: appCtx, checkVolumeAccess: checkVolumeAccess}
}

func volumeWorkspaceHTTPError(err error) error {
	switch {
	case errors.Is(err, common.ErrVolumeWorkspaceHelperUnavailable):
		return huma.Error503ServiceUnavailable(err.Error())
	case errors.Is(err, common.ErrVolumeWorkspaceConflict):
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, common.ErrVolumeWorkspaceForbidden):
		return huma.Error403Forbidden(err.Error())
	case errors.Is(err, common.ErrVolumeWorkspaceNotFound):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, common.ErrVolumeWorkspaceBadRequest):
		return huma.Error400BadRequest(err.Error())
	default:
		return huma.Error500InternalServerError("internal error")
	}
}

func (h *Handler) GetVolumeWorkspace(ctx context.Context, input *GetVolumeWorkspaceInput) (*handlerutil.Out[types.Workspace], error) {
	if h.checkVolumeAccess != nil {
		if err := h.checkVolumeAccess(ctx, input.EnvironmentID, authz.PermVolumesRead, input.VolumeName); err != nil {
			return nil, err
		}
	}
	result, err := h.service.GetVolumeWorkspace(ctx, input.VolumeName, input.Path)
	if err != nil {
		return nil, volumeWorkspaceHTTPError(err)
	}
	return &handlerutil.Out[types.Workspace]{Body: types.ApiResponse[types.Workspace]{Success: true, Data: *result}}, nil
}

func (h *Handler) GetVolumeWorkspaceFile(ctx context.Context, input *GetVolumeWorkspaceFileInput) (*handlerutil.Out[types.WorkspaceFileContent], error) {
	if h.checkVolumeAccess != nil {
		if err := h.checkVolumeAccess(ctx, input.EnvironmentID, authz.PermVolumesRead, input.VolumeName); err != nil {
			return nil, err
		}
	}
	result, err := h.service.GetVolumeWorkspaceFile(ctx, input.VolumeName, input.RelativePath)
	if err != nil {
		return nil, volumeWorkspaceHTTPError(err)
	}
	return &handlerutil.Out[types.WorkspaceFileContent]{Body: types.ApiResponse[types.WorkspaceFileContent]{Success: true, Data: *result}}, nil
}

func (h *Handler) DownloadVolumeWorkspaceFile(ctx context.Context, input *GetVolumeWorkspaceFileInput) (*huma.StreamResponse, error) {
	if h.checkVolumeAccess != nil {
		if err := h.checkVolumeAccess(ctx, input.EnvironmentID, authz.PermVolumesRead, input.VolumeName); err != nil {
			return nil, err
		}
	}
	reader, size, err := h.service.DownloadVolumeWorkspaceFile(ctx, input.VolumeName, input.RelativePath)
	if err != nil {
		return nil, volumeWorkspaceHTTPError(err)
	}
	return handlerutil.DownloadResponse(reader, size, path.Base(input.RelativePath)), nil
}

func (h *Handler) requireVolumeWorkspacePermissions(ctx context.Context, environmentID, volumeName string, changes []types.VolumeWorkspaceFileChange) error {
	permissions, ok := middleware.PermissionsFromContext(ctx)
	if !ok || permissions == nil {
		return huma.Error403Forbidden("insufficient permissions")
	}
	required, _ := authz.WorkspaceRequiredPermissions(authz.VolumeWorkspaceConditions, changes, func(c types.VolumeWorkspaceFileChange) string { return c.Operation })
	if len(required) == 0 {
		if h.checkVolumeAccess != nil {
			return h.checkVolumeAccess(ctx, environmentID, authz.PermVolumesUpload, volumeName)
		}
		return nil
	}
	for _, permission := range required {
		if h.checkVolumeAccess != nil {
			if err := h.checkVolumeAccess(ctx, environmentID, permission, volumeName); err != nil {
				return huma.Error403Forbidden("insufficient permissions for volume workspace operation")
			}
			continue
		}
		if !permissions.Allows(permission, environmentID) {
			return huma.Error403Forbidden("insufficient permissions for volume workspace operation")
		}
	}
	return nil
}

func (h *Handler) UpdateVolumeWorkspace(ctx context.Context, input *UpdateVolumeWorkspaceInput) (*handlerutil.Out[types.MessageResponse], error) {
	manifest, err := handlerutil.ParseMultipartJSONPart[types.VolumeWorkspaceUpdateManifest](input.RawBody, "manifest")
	if err != nil {
		return nil, err
	}
	if requireVolumeWorkspacePermissionsErr := h.requireVolumeWorkspacePermissions(ctx, input.EnvironmentID, input.VolumeName, manifest.FileChanges); requireVolumeWorkspacePermissionsErr != nil {
		return nil, requireVolumeWorkspacePermissionsErr
	}
	uploads, err := handlerutil.ReadWorkspaceUploads(input.RawBody, h.service.MaxFileSizeBytes(ctx))
	if err != nil {
		return nil, err
	}
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	activityID, err := activity.RunHandlerActivity(runtimeCtx, h.activityService, activity.HandlerOptions{
		EnvironmentID: input.EnvironmentID, Type: types.ActivityTypeResourceAction, ResourceType: "volume", ResourceID: input.VolumeName, ResourceName: input.VolumeName, User: user,
		Step: "Updating volume workspace", Message: "Updating volume workspace", SuccessMessage: "Volume workspace updated successfully",
		Metadata: database.JSON{"action": "update_volume_workspace", "fileChangeCount": len(manifest.FileChanges)},
	}, func(runtimeCtx context.Context) error {
		return h.service.UpdateVolumeWorkspace(runtimeCtx, input.VolumeName, manifest, uploads, *user)
	})
	if err != nil {
		return nil, volumeWorkspaceHTTPError(err)
	}
	return handlerutil.MessageOutput("Volume workspace updated successfully", activityID), nil
}
