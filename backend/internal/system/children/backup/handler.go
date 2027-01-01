package backup

import (
	"cmp"
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	Handler struct {
		service  *Service
		activity *activityInternal.ActivityService
		appCtx   context.Context
	}

	ListSystemBackupsInput struct {
		Search       string `query:"search"`
		Sort         string `query:"sort" default:"createdAt"`
		Order        string `query:"order" default:"desc"`
		Start        int    `query:"start" default:"0"`
		Limit        int    `query:"limit" default:"20"`
		IncludeTotal bool   `query:"includeTotal" doc:"Return exact totalItems and totalPages; otherwise they are -1 and hasNextPage reports whether more rows exist"`
	}

	ListBackupHistoryInput struct {
		Search       string `query:"search"`
		Sort         string `query:"sort" default:"createdAt"`
		Order        string `query:"order" default:"desc"`
		Type         string `query:"type"`
		ResourceType string `query:"resourceType" doc:"Resource filter: system, volume or project"`
		Start        int    `query:"start" default:"0"`
		Limit        int    `query:"limit" default:"20"`
		IncludeTotal bool   `query:"includeTotal" doc:"Return exact totalItems and totalPages; otherwise they are -1 and hasNextPage reports whether more rows exist"`
	}

	ListEnvironmentBackupHistoryInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ListBackupHistoryInput
	}

	SystemBackupPoliciesOutput struct {
		Body types.SystemBackupPolicyCollection
	}

	SystemBackupOptionsOutput struct {
		Body []types.SystemBackupOption
	}

	UpdateSystemBackupPoliciesInput struct {
		Body types.UpdateSystemBackupPolicies
	}

	SetSystemBackupRecoveryKeyInput struct {
		Body types.SystemBackupRecoveryKey
	}

	SystemBackupRecoveryKeyOutput struct {
		Body types.SystemBackupRecoveryKeyStatus
	}

	GenerateSystemBackupRecoveryKeyInput struct {
		Action string `query:"action" required:"true" enum:"generate" doc:"Recovery key action"`
	}

	GenerateSystemBackupRecoveryKeyOutput struct {
		Body types.SystemBackupRecoveryKey
	}

	VerifySystemBackupRecoveryKeyInput struct {
		Body types.SystemBackupRecoveryKey
	}

	VerifySystemBackupRecoveryKeyOutput struct {
		Body types.SystemBackupRecoveryKeyCheck
	}

	CreateSystemBackupInput struct {
		Body types.CreateSystemBackupRequest
	}

	SystemBackupOutput       struct{ Body types.SystemBackupRun }
	RestoreSystemBackupInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ID            string `path:"backupId"`
		Action        string `query:"action" required:"true" enum:"restore,restorefiles" doc:"Restore action"`
		Body          types.RestoreSystemBackupFilesRequest
	}

	BrowseSystemBackupFilesInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ID            string `path:"backupId"`
		Path          string `query:"path" doc:"Folder path relative to the backup root"`
		Search        string `query:"search" doc:"Case-insensitive full-path search"`
		Body          types.SystemBackupRecoveryKey
		Start         int `query:"start" default:"0" doc:"Start index for the page"`
		Limit         int `query:"limit" default:"20" doc:"Requested page size"`
	}

	UploadSystemBackupInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ID            string `path:"backupId"`
		Body          types.UploadSystemBackupRequest
	}

	DeleteSystemBackupInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ID            string `path:"backupId"`
		Body          types.DeleteSystemBackupRequest
	}

	DiscoverSystemBackupsInput struct {
		Body types.DiscoverSystemBackupsRequest
	}
)

func NewHandler(service *Service, activityService *activityInternal.ActivityService, appCtx context.Context) *Handler {
	return &Handler{service: service, activity: activityService, appCtx: appCtx}
}

func (h *Handler) ListHistory(ctx context.Context, input *ListBackupHistoryInput) (*handlerutil.Page[types.SystemVolumeBackupHistoryEntry], error) {
	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	params.SkipCount = !input.IncludeTotal
	params.Filters["type"] = input.Type
	ps, _ := middleware.PermissionsFromContext(ctx)
	params.Filters["resourceType"] = kit.Ternary(ps.Allows(authz.PermSystemBackupsList, ""), input.ResourceType, "volume")
	history, page, err := h.service.ListBackupHistory(ctx, params)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &handlerutil.Page[types.SystemVolumeBackupHistoryEntry]{
		Body: types.Paginated[types.SystemVolumeBackupHistoryEntry]{
			Success:    true,
			Data:       history,
			Pagination: handlerutil.PaginationResponse(page),
		},
	}, nil
}

func (h *Handler) ListEnvironmentHistory(ctx context.Context, input *ListEnvironmentBackupHistoryInput) (*handlerutil.Page[types.SystemVolumeBackupHistoryEntry], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); !ok {
		return h.ListHistory(ctx, &input.ListBackupHistoryInput)
	}
	body, err := h.service.AggregateBackupHistory(ctx, handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search))
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &handlerutil.Page[types.SystemVolumeBackupHistoryEntry]{Body: body}, nil
}

func (h *Handler) List(ctx context.Context, input *ListSystemBackupsInput) (*handlerutil.Page[types.SystemBackupRun], error) {
	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	params.SkipCount = !input.IncludeTotal
	runs, page, err := h.service.ListBackups(ctx, params)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &handlerutil.Page[types.SystemBackupRun]{
		Body: types.Paginated[types.SystemBackupRun]{
			Success:    true,
			Data:       runs,
			Pagination: handlerutil.PaginationResponse(page),
		},
	}, nil
}

func (h *Handler) GetPolicies(ctx context.Context, _ *struct{}) (*SystemBackupPoliciesOutput, error) {
	policies, err := h.service.GetPolicies(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &SystemBackupPoliciesOutput{Body: *policies}, nil
}

func (h *Handler) ListOptions(ctx context.Context, _ *struct{}) (*SystemBackupOptionsOutput, error) {
	options, err := h.service.ListOptions(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &SystemBackupOptionsOutput{Body: options}, nil
}

func (h *Handler) UpdatePolicies(ctx context.Context, input *UpdateSystemBackupPoliciesInput) (*SystemBackupPoliciesOutput, error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	var policies *types.SystemBackupPolicyCollection
	_, err = activity.RunHandlerActivity(activity.ActivityRuntimeContext(ctx, h.appCtx), h.activity, activity.HandlerOptions{
		EnvironmentID: "0", Type: types.ActivityTypeResourceAction, ResourceType: "system_backup", ResourceID: "policies", ResourceName: "Arcane", User: user,
		Step: "Saving system backup schedules", Message: "Saving Arcane system backup schedules", SuccessMessage: "Arcane system backup schedules saved",
		Metadata: database.JSON{"action": "update_system_backup_policies", "policyCount": len(input.Body.Policies)},
	}, func(activityCtx context.Context) error {
		var updateErr error
		policies, updateErr = h.service.UpdatePolicies(activityCtx, input.Body.Policies)
		return updateErr
	})
	if errors.Is(err, common.ErrValidation) || errors.Is(err, common.ErrConflict) {
		return nil, handlerutil.APIError(err)
	}
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &SystemBackupPoliciesOutput{Body: *policies}, nil
}

func (h *Handler) GenerateRecoveryKey(_ context.Context, _ *GenerateSystemBackupRecoveryKeyInput) (*GenerateSystemBackupRecoveryKeyOutput, error) {
	recoveryKey, err := h.service.GenerateRecoveryKey()
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &GenerateSystemBackupRecoveryKeyOutput{Body: *recoveryKey}, nil
}

func (h *Handler) SetRecoveryKey(ctx context.Context, input *SetSystemBackupRecoveryKeyInput) (*SystemBackupRecoveryKeyOutput, error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	var status *types.SystemBackupRecoveryKeyStatus
	_, err = activity.RunHandlerActivity(activity.ActivityRuntimeContext(ctx, h.appCtx), h.activity, activity.HandlerOptions{
		EnvironmentID: "0", Type: types.ActivityTypeResourceAction, ResourceType: "system_backup", ResourceID: "recovery-key", ResourceName: "Arcane", User: user,
		Step: "Configuring recovery key", Message: "Configuring Arcane system backup recovery key", SuccessMessage: "Arcane system backup recovery key configured",
		Metadata: database.JSON{"action": "set_system_backup_recovery_key"},
	}, func(activityCtx context.Context) error {
		var setErr error
		status, setErr = h.service.SetRecoveryKey(activityCtx, input.Body.RecoveryKey)
		return setErr
	})
	if errors.Is(err, common.ErrValidation) {
		return nil, handlerutil.APIError(err)
	}
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &SystemBackupRecoveryKeyOutput{Body: *status}, nil
}

func (h *Handler) VerifyRecoveryKey(ctx context.Context, input *VerifySystemBackupRecoveryKeyInput) (*VerifySystemBackupRecoveryKeyOutput, error) {
	check, err := h.service.VerifyRecoveryKey(ctx, input.Body.RecoveryKey)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	return &VerifySystemBackupRecoveryKeyOutput{Body: *check}, nil
}

func (h *Handler) Discover(ctx context.Context, input *DiscoverSystemBackupsInput) (*handlerutil.Out[int], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	count := 0
	destination := cmp.Or(input.Body.Destination, types.SystemBackupDestinationS3)
	_, err = activity.RunHandlerActivity(activity.ActivityRuntimeContext(ctx, h.appCtx), h.activity, activity.HandlerOptions{
		EnvironmentID: "0", Type: types.ActivityTypeResourceAction, ResourceType: "system_backup", ResourceID: string(destination), ResourceName: "Arcane", User: user,
		Step: "Discovering system backups", Message: "Discovering Arcane system backups", SuccessMessage: "Arcane system backup discovery completed",
		Metadata: database.JSON{"action": "discover_system_backups", "destination": destination, "s3DestinationId": input.Body.S3DestinationID},
	}, func(activityCtx context.Context) error {
		var discoverErr error
		count, discoverErr = h.service.DiscoverBackups(activityCtx, input.Body)
		return discoverErr
	})
	if errors.Is(err, common.ErrConflict) {
		return nil, huma.Error409Conflict(err.Error())
	}
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &handlerutil.Out[int]{Body: types.ApiResponse[int]{Success: true, Data: count}}, nil
}

func (h *Handler) Create(ctx context.Context, input *CreateSystemBackupInput) (*SystemBackupOutput, error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	run, err := h.service.StartBackup(activity.ActivityRuntimeContext(ctx, h.appCtx), *user, input.Body)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	return &SystemBackupOutput{Body: *run}, nil
}

func (h *Handler) RestoreAction(ctx context.Context, input *RestoreSystemBackupInput) (*handlerutil.Out[types.MessageResponse], error) {
	if input.Action == "restorefiles" {
		return h.restoreFiles(ctx, input)
	}
	return h.restore(ctx, input)
}

func (h *Handler) restore(ctx context.Context, input *RestoreSystemBackupInput) (*handlerutil.Out[types.MessageResponse], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	activityID, err := activity.RunHandlerActivity(activity.ActivityRuntimeContext(ctx, h.appCtx), h.activity, activity.HandlerOptions{
		EnvironmentID: "0", Type: types.ActivityTypeResourceAction, ResourceType: "system_backup", ResourceID: input.ID, ResourceName: "Arcane", User: user,
		Step: "Preparing system restore", Message: "Preparing Arcane system restore", SuccessMessage: "Arcane system restore started",
		Metadata: database.JSON{"action": "restore_system_backup", "backupId": input.ID},
	}, func(activityCtx context.Context) error {
		return h.service.RestoreBackup(activityCtx, input.ID, input.Body.RecoveryKey)
	})
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}
	return handlerutil.MessageOutput("Arcane system restore started", activityID), nil
}

func (h *Handler) BrowseFiles(ctx context.Context, input *BrowseSystemBackupFilesInput) (*handlerutil.Page[types.BackupFileEntry], error) {
	params := handlerutil.PaginationParams(input.Start, input.Limit, "", "", input.Search)
	items, page, err := h.service.BrowseBackupFiles(ctx, input.ID, input.Body.RecoveryKey, input.Path, params)
	if err != nil {
		return nil, huma.NewError(kit.Ternary(errors.Is(err, common.ErrNotFound), http.StatusNotFound, http.StatusBadRequest), err.Error())
	}
	return &handlerutil.Page[types.BackupFileEntry]{Body: types.Paginated[types.BackupFileEntry]{
		Success: true, Data: items, Pagination: handlerutil.PaginationResponse(page),
	}}, nil
}

func (h *Handler) restoreFiles(ctx context.Context, input *RestoreSystemBackupInput) (*handlerutil.Out[types.MessageResponse], error) {
	if len(input.Body.Paths) == 0 && !input.Body.SelectAll {
		return nil, huma.Error400BadRequest("restorefiles requires paths or selectAll")
	}
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	activityID, err := activity.RunHandlerActivity(activity.ActivityRuntimeContext(ctx, h.appCtx), h.activity, activity.HandlerOptions{
		EnvironmentID: "0", Type: types.ActivityTypeResourceAction, ResourceType: "system_backup", ResourceID: input.ID, ResourceName: "Arcane", User: user,
		Step: "Restoring project files", Message: "Restoring project files from Arcane system backup", SuccessMessage: "Arcane project files restored successfully",
		Metadata: database.JSON{"action": "restore_system_backup_files", "backupId": input.ID, "pathCount": len(input.Body.Paths), "selectAll": input.Body.SelectAll, "search": input.Body.Search},
	}, func(activityCtx context.Context) error {
		return h.service.RestoreBackupFiles(activityCtx, input.ID, input.Body, *user)
	})
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	return handlerutil.MessageOutput("Arcane project files restored successfully", activityID), nil
}

func (h *Handler) Upload(ctx context.Context, input *UploadSystemBackupInput) (*SystemBackupOutput, error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	var run *types.SystemBackupRun
	_, err = activity.RunHandlerActivity(activity.ActivityRuntimeContext(ctx, h.appCtx), h.activity, activity.HandlerOptions{
		EnvironmentID: "0", Type: types.ActivityTypeResourceAction, ResourceType: "system_backup", ResourceID: input.ID, ResourceName: "Arcane", User: user,
		Step: "Uploading system backup", Message: "Uploading Arcane system backup", SuccessMessage: "Arcane system backup uploaded successfully",
		Metadata: database.JSON{"action": "upload_system_backup", "backupId": input.ID, "s3DestinationId": input.Body.S3DestinationID},
	}, func(activityCtx context.Context) error {
		var e error
		run, e = h.service.UploadBackup(activityCtx, input.ID, input.Body)
		return e
	})
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}
	return &SystemBackupOutput{Body: *run}, nil
}

func (h *Handler) Delete(ctx context.Context, input *DeleteSystemBackupInput) (*handlerutil.Out[types.MessageResponse], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	activityID, err := activity.RunHandlerActivity(activity.ActivityRuntimeContext(ctx, h.appCtx), h.activity, activity.HandlerOptions{
		EnvironmentID: "0", Type: types.ActivityTypeResourceAction, ResourceType: "system_backup", ResourceID: input.ID, ResourceName: "Arcane", User: user,
		Step: "Deleting system backup", Message: "Deleting Arcane system backup", SuccessMessage: "Arcane system backup deleted successfully",
		Metadata: database.JSON{"action": "delete_system_backup", "backupId": input.ID},
	}, func(activityCtx context.Context) error {
		return h.service.DeleteBackup(activityCtx, input.ID, input.Body.RecoveryKey)
	})
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}
	return handlerutil.MessageOutput("Arcane system backup deleted successfully", activityID), nil
}
