package restore

import (
	"context"
	"errors"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/middleware"
	uploadInternal "getarcane.dev/arcane/v3/internal/upload"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
)

type (
	Handler struct {
		service           *Service
		activityService   *activityInternal.ActivityService
		uploadService     *uploadInternal.UploadService
		appCtx            context.Context
		checkVolumeAccess func(ctx context.Context, envID, perm, volumeName string) error
	}

	RestoreBackupInput struct {
		Body          *types.BackupRestoreSelection `required:"false"`
		EnvironmentID string                        `path:"id" doc:"Environment ID"`
		VolumeName    string                        `path:"volumeName" doc:"Volume name"`
		BackupID      string                        `path:"backupId" doc:"Backup ID"`
		Action        string                        `query:"action" required:"true" enum:"restore,restorefiles" doc:"Restore action"`
	}

	UploadAndRestoreInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		VolumeName    string `path:"volumeName" doc:"Volume name"`
		Body          types.RestoreVolumeUploadRequest
	}
)

func NewHandler(
	service *Service,
	activityService *activityInternal.ActivityService,
	uploadService *uploadInternal.UploadService,
	appCtx context.Context,
	checkVolumeAccess func(ctx context.Context, envID, perm, volumeName string) error,
) *Handler {
	return &Handler{service: service, activityService: activityService, uploadService: uploadService, appCtx: appCtx, checkVolumeAccess: checkVolumeAccess}
}

func (h *Handler) RestoreAction(ctx context.Context, input *RestoreBackupInput) (*handlerutil.Out[types.MessageResponse], error) {
	if h.checkVolumeAccess != nil {
		if err := h.checkVolumeAccess(ctx, input.EnvironmentID, authz.PermVolumesBackup, input.VolumeName); err != nil {
			return nil, err
		}
	}
	if input.Action == "restorefiles" {
		return h.restoreBackupFiles(ctx, input)
	}
	return h.restoreBackup(ctx, input)
}

func (h *Handler) restoreBackup(ctx context.Context, input *RestoreBackupInput) (*handlerutil.Out[types.MessageResponse], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	activityID, err := activity.RunHandlerActivity(runtimeCtx, h.activityService, activity.HandlerOptions{
		EnvironmentID:  input.EnvironmentID,
		Type:           types.ActivityTypeResourceAction,
		ResourceType:   "volume",
		ResourceID:     input.VolumeName,
		ResourceName:   input.VolumeName,
		User:           user,
		Step:           "Restoring backup",
		Message:        "Restoring volume backup",
		SuccessMessage: "Restore initiated successfully",
		Metadata: database.JSON{
			"action":   "restore_volume_backup",
			"backupId": input.BackupID,
		},
	}, func(runtimeCtx context.Context) error {
		return h.service.RestoreBackup(runtimeCtx, input.VolumeName, input.BackupID, *user)
	})
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}
	return handlerutil.MessageOutput("Restore initiated successfully", activityID), nil
}

func (h *Handler) restoreBackupFiles(ctx context.Context, input *RestoreBackupInput) (*handlerutil.Out[types.MessageResponse], error) {
	selection := kit.FromPtr(input.Body)
	if len(selection.Paths) == 0 && !selection.SelectAll {
		return nil, huma.Error400BadRequest("restorefiles requires paths or selectAll")
	}
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	activityID, err := activity.RunHandlerActivity(runtimeCtx, h.activityService, activity.HandlerOptions{
		EnvironmentID:  input.EnvironmentID,
		Type:           types.ActivityTypeResourceAction,
		ResourceType:   "volume",
		ResourceID:     input.VolumeName,
		ResourceName:   input.VolumeName,
		User:           user,
		Step:           "Restoring backup files",
		Message:        "Restoring files from volume backup",
		SuccessMessage: "Restore initiated successfully",
		Metadata: database.JSON{
			"action":    "restore_volume_backup_files",
			"backupId":  input.BackupID,
			"paths":     selection.Paths,
			"selectAll": selection.SelectAll,
			"search":    selection.Search,
		},
	}, func(runtimeCtx context.Context) error {
		return h.service.RestoreBackupFiles(runtimeCtx, input.VolumeName, input.BackupID, selection, *user)
	})
	if errors.Is(err, common.ErrBadRequest) {
		return nil, huma.Error400BadRequest(err.Error())
	}
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}

	return handlerutil.MessageOutput("Restore initiated successfully", activityID), nil
}

func (h *Handler) UploadAndRestore(ctx context.Context, input *UploadAndRestoreInput) (*handlerutil.Out[types.MessageResponse], error) {
	if h.checkVolumeAccess != nil {
		if err := h.checkVolumeAccess(ctx, input.EnvironmentID, authz.PermVolumesUpload, input.VolumeName); err != nil {
			return nil, err
		}
	}
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	ps, _ := middleware.PermissionsFromContext(ctx)
	for _, perm := range authz.VolumeUploadRestoreConditions.Required("composeVolume", strconv.FormatBool(input.Body.ComposeVolume != nil)) {
		if h.checkVolumeAccess != nil {
			if accessErr := h.checkVolumeAccess(ctx, input.EnvironmentID, perm, input.VolumeName); accessErr != nil {
				return nil, huma.Error403Forbidden("permission denied: " + perm)
			}
			continue
		}
		if !ps.Allows(perm, input.EnvironmentID) {
			return nil, huma.Error403Forbidden("permission denied: " + perm)
		}
	}

	session, err := h.uploadService.GetSession(ctx, types.UploadKindVolumeBackup, input.Body.UploadID)
	if err != nil {
		if httpErr := uploadInternal.SessionHTTPError(err); httpErr != nil {
			return nil, httpErr
		}
		return nil, huma.Error500InternalServerError("Failed to open upload: " + err.Error())
	}
	if !session.Complete {
		return nil, uploadInternal.SessionHTTPError(common.ErrUploadSessionIncomplete)
	}
	if session.Target != "" && session.Target != input.VolumeName {
		return nil, huma.Error403Forbidden("permission denied: upload session targets volume " + session.Target)
	}

	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	activityID, err := activity.RunHandlerActivity(runtimeCtx, h.activityService, activity.HandlerOptions{
		EnvironmentID:  input.EnvironmentID,
		Type:           types.ActivityTypeResourceAction,
		ResourceType:   "volume",
		ResourceID:     input.VolumeName,
		ResourceName:   input.VolumeName,
		User:           user,
		Step:           "Uploading backup",
		Message:        "Uploading and restoring volume backup",
		SuccessMessage: "Backup uploaded and restored successfully",
		Metadata: database.JSON{
			"action":   "upload_restore_volume_backup",
			"filename": session.Filename,
		},
	}, func(runtimeCtx context.Context) error {
		return h.service.UploadAndRestore(runtimeCtx, input.VolumeName, input.Body.UploadID, input.Body.ComposeVolume, *user)
	})
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}
	return handlerutil.MessageOutput("Backup uploaded and restored successfully", activityID), nil
}
