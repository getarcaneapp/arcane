package gitops

import (
	"cmp"
	"context"
	"slices"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/middleware"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	GitOpsSyncHandler struct {
		syncService *GitOpsSyncService
	}

	ListGitOpsSyncsInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Search        string `query:"search" doc:"Search query"`
		Sort          string `query:"sort" doc:"Column to sort by"`
		Order         string `query:"order" default:"asc" doc:"Sort direction"`
		Mode          string `query:"mode" doc:"Filter by direction (deploy, backup, bidirectional, or discover)"`
		ProjectID     string `query:"projectId" doc:"Filter by linked project ID"`
		ParentSyncID  string `query:"parentSyncId" doc:"Filter by parent discovery sync ID"`
		RepositoryID  string `query:"repositoryId" doc:"Filter by repository ID"`
		AutoSync      string `query:"autoSync" doc:"Filter by automatic sync (true or false)"`
		Start         int    `query:"start" default:"0" doc:"Start index"`
		Limit         int    `query:"limit" default:"20" doc:"Items per page"`
	}

	ListGitOpsSyncsOutput struct {
		Body types.PaginatedWithCounts[types.GitOpsSync, types.GitOpsSyncCounts]
	}

	CreateGitOpsSyncInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		types.Create[types.GitOpsSync]
	}

	GetGitOpsSyncInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		SyncID        string `path:"syncId" doc:"Sync ID"`
	}

	UpdateGitOpsSyncInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		SyncID        string `path:"syncId" doc:"Sync ID"`
		types.Update[types.GitOpsSync]
	}

	DeleteGitOpsSyncInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		SyncID        string `path:"syncId" doc:"Sync ID"`
		RemoveStack   bool   `query:"removeStack" doc:"Also remove the swarm stack a swarm_stack sync deployed"`
	}

	GitOpsSyncActionInput struct {
		EnvironmentID    string `path:"id" doc:"Environment ID"`
		SyncID           string `path:"syncId" doc:"Sync ID"`
		Action           string `query:"action" required:"true" enum:"sync" doc:"Sync action"`
		ChangedFilesOnly bool   `query:"changedFilesOnly" doc:"Skip a revision with no managed file changes"`
	}

	GetSyncStatusInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		SyncID        string `path:"syncId" doc:"Sync ID"`
		CheckDrift    bool   `query:"checkDrift" doc:"Inspect managed files and containers before returning status"`
	}

	BrowseSyncFilesInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		SyncID        string `path:"syncId" doc:"Sync ID"`
		Path          string `query:"path" doc:"Path to browse (optional)"`
	}

	ImportGitOpsSyncsInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Body          []types.ImportGitOpsSyncRequest
	}

	BackupPreviewInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		SyncID        string `path:"syncId" doc:"Sync ID"`
	}

	BackupHistoryInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		SyncID        string `path:"syncId" doc:"Sync ID"`
		Limit         int    `query:"limit" default:"20" doc:"Maximum number of revisions"`
	}

	BackupRevisionInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		SyncID        string `path:"syncId" doc:"Sync ID"`
		Commit        string `path:"commit" doc:"Commit hash"`
	}

	ResolveBackupConflictInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		SyncID        string `path:"syncId" doc:"Sync ID"`
		Body          types.GitOpsResolveBackupConflictRequest
	}
)

const (
	maxBackupHistoryLimit = 200
)

func requireConditionPermissions(ctx context.Context, environmentID string, conditions authz.PermissionConditions, field, value string) error {
	ps, _ := middleware.PermissionsFromContext(ctx)
	for _, perm := range conditions.Required(field, value) {
		if !ps.Allows(perm, environmentID) {
			return huma.Error403Forbidden("permission denied: " + perm)
		}
	}
	return nil
}

func requirePrunePermission(ctx context.Context, environmentID, targetType string) error {
	// Every other value deploys a project.
	target := kit.Ternary(targetType == "swarm_stack", targetType, "project")
	return requireConditionPermissions(ctx, environmentID, authz.GitOpsDiscoverPruneConditions, "discoverPrune", target)
}

func (h *GitOpsSyncHandler) requireBackupSyncPermission(ctx context.Context, environmentID, syncID string, conditions authz.PermissionConditions, extra ...string) error {
	sync, err := h.syncService.GetSyncByID(ctx, environmentID, syncID)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return huma.NewError(apiErr.HTTPStatus(), "Failed to retrieve GitOps sync")
	}
	ps, _ := middleware.PermissionsFromContext(ctx)
	for _, perm := range slices.Concat(conditions.Required("mode", sync.Mode), extra) {
		if !middleware.GitOpsSyncPermitted(ps, middleware.GitOpsSyncAccessInput{
			EnvID:      environmentID,
			Permission: perm,
			SyncID:     sync.ID,
			ProjectID:  sync.ProjectID,
		}) {
			return huma.Error403Forbidden("permission denied: " + perm)
		}
	}
	return nil
}

func (h *GitOpsSyncHandler) ListSyncs(ctx context.Context, input *ListGitOpsSyncsInput) (*ListGitOpsSyncsOutput, error) {
	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	for key, value := range map[string]string{
		"mode":         input.Mode,
		"projectId":    input.ProjectID,
		"parentSyncId": input.ParentSyncID,
		"repositoryId": input.RepositoryID,
		"autoSync":     input.AutoSync,
	} {
		params.Filters[key] = cmp.Or(value, params.Filters[key])
	}

	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.syncService.AggregateSyncs(ctx, params)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to list GitOps syncs: " + err.Error())
		}
		return &ListGitOpsSyncsOutput{Body: body}, nil
	}

	syncs, paginationResp, counts, err := h.syncService.GetSyncsPaginated(ctx, input.EnvironmentID, params)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to list GitOps syncs: " + err.Error())
	}

	return &ListGitOpsSyncsOutput{
		Body: types.PaginatedWithCounts[types.GitOpsSync, types.GitOpsSyncCounts]{
			Success:    true,
			Data:       syncs,
			Counts:     counts,
			Pagination: handlerutil.PaginationResponse(paginationResp),
		},
	}, nil
}

func (h *GitOpsSyncHandler) CreateSync(ctx context.Context, input *CreateGitOpsSyncInput) (*handlerutil.Out[types.GitOpsSync], error) {
	submitted, err := input.SubmittedFields()
	if err != nil {
		return nil, huma.Error400BadRequest("invalid request body", err)
	}
	if lifecycleErr := requireConditionPermissions(ctx, input.EnvironmentID, authz.GitOpsPreDeployConditions, "preDeploy", strconv.FormatBool(hasPreDeployConfig(submitted))); lifecycleErr != nil {
		return nil, lifecycleErr
	}
	if backupErr := requireConditionPermissions(ctx, input.EnvironmentID, authz.GitOpsModeConditions, "mode", input.Body.Mode); backupErr != nil {
		return nil, backupErr
	}
	if input.Body.DiscoverPrune {
		if pruneErr := requirePrunePermission(ctx, input.EnvironmentID, input.Body.TargetType); pruneErr != nil {
			return nil, pruneErr
		}
	}

	sync, err := h.syncService.CreateSync(activity.ActivityRuntimeContext(ctx, h.syncService.jobs.Context()), input.EnvironmentID, SyncUpdate{
		Request:   input.Body,
		Submitted: submitted,
		Actor:     handlerutil.CurrentActor(ctx),
	})
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to create GitOps sync: "+err.Error())
	}

	body, mapErr := handlerutil.MapOneAPIResponse[*projectInternal.GitOpsSync, types.GitOpsSync](sync, func(err error) string {
		return "Failed to map GitOps sync"
	})
	if mapErr != nil {
		return nil, mapErr
	}

	return &handlerutil.Out[types.GitOpsSync]{
		Body: body,
	}, nil
}

func (h *GitOpsSyncHandler) ImportSyncs(ctx context.Context, input *ImportGitOpsSyncsInput) (*handlerutil.Out[types.ImportGitOpsSyncResponse], error) {
	for _, item := range input.Body {
		if err := requireConditionPermissions(ctx, input.EnvironmentID, authz.GitOpsPreDeployConditions, "preDeploy", strconv.FormatBool(item.HasPreDeployConfig())); err != nil {
			return nil, err
		}
	}

	actor := handlerutil.CurrentActor(ctx)

	response, err := h.syncService.ImportSyncs(activity.ActivityRuntimeContext(ctx, h.syncService.jobs.Context()), input.EnvironmentID, input.Body, actor)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	return &handlerutil.Out[types.ImportGitOpsSyncResponse]{
		Body: types.ApiResponse[types.ImportGitOpsSyncResponse]{
			Success: true,
			Data:    *response,
		},
	}, nil
}

func (h *GitOpsSyncHandler) requireSyncAccess(ctx context.Context, environmentID, perm, syncID string) error {
	ps, ok := middleware.PermissionsFromContext(ctx)
	if !ok || ps.Allows(perm, environmentID) {
		return nil
	}
	sync, err := h.syncService.GetSyncByID(ctx, environmentID, syncID)
	if err != nil {
		return huma.Error403Forbidden("permission denied: " + perm)
	}
	return middleware.RequireGitOpsSyncPermission(ctx, middleware.GitOpsSyncAccessInput{
		EnvID:      environmentID,
		Permission: perm,
		SyncID:     sync.ID,
		ProjectID:  sync.ProjectID,
	})
}

func (h *GitOpsSyncHandler) GetSync(ctx context.Context, input *GetGitOpsSyncInput) (*handlerutil.Out[types.GitOpsSync], error) {
	if err := h.requireSyncAccess(ctx, input.EnvironmentID, authz.PermGitOpsRead, input.SyncID); err != nil {
		return nil, err
	}
	sync, err := h.syncService.GetSyncByID(ctx, input.EnvironmentID, input.SyncID)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to retrieve GitOps sync")
	}

	body, mapErr := handlerutil.MapOneAPIResponse[*projectInternal.GitOpsSync, types.GitOpsSync](sync, func(err error) string {
		return "Failed to map GitOps sync"
	})
	if mapErr != nil {
		return nil, mapErr
	}

	return &handlerutil.Out[types.GitOpsSync]{
		Body: body,
	}, nil
}

func (h *GitOpsSyncHandler) UpdateSync(ctx context.Context, input *UpdateGitOpsSyncInput) (*handlerutil.Out[types.GitOpsSync], error) {
	if err := h.requireSyncAccess(ctx, input.EnvironmentID, authz.PermGitOpsUpdate, input.SyncID); err != nil {
		return nil, err
	}
	submitted, err := input.SubmittedFields()
	if err != nil {
		return nil, huma.Error400BadRequest("invalid request body", err)
	}
	if backupErr := h.requireBackupSyncPermission(
		ctx,
		input.EnvironmentID,
		input.SyncID,
		authz.GitOpsSyncModeConditions,
		authz.GitOpsPreDeployConditions.Required("preDeploy", strconv.FormatBool(hasPreDeployConfig(submitted)))...,
	); backupErr != nil {
		return nil, backupErr
	}
	// The source counts too: whoever picks it decides what a pruning sync destroys.
	if submitted["discoverPrune"] || submitted["targetType"] || submitted["repositoryId"] || submitted["branch"] {
		current, currentErr := h.syncService.GetSyncByID(ctx, input.EnvironmentID, input.SyncID)
		if currentErr != nil {
			return nil, huma.NewError(common.ToAPIError(currentErr).HTTPStatus(), "Failed to retrieve GitOps sync")
		}
		if kit.Ternary(submitted["discoverPrune"], input.Body.DiscoverPrune, current.DiscoverPrune) {
			if pruneErr := requirePrunePermission(ctx, input.EnvironmentID, kit.Ternary(submitted["targetType"], input.Body.TargetType, current.TargetType)); pruneErr != nil {
				return nil, pruneErr
			}
		}
	}

	sync, err := h.syncService.UpdateSync(ctx, input.EnvironmentID, input.SyncID, SyncUpdate{
		Request:   input.Body,
		Submitted: submitted,
		Actor:     handlerutil.CurrentActor(ctx),
	})
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to update GitOps sync: "+err.Error())
	}

	body, mapErr := handlerutil.MapOneAPIResponse[*projectInternal.GitOpsSync, types.GitOpsSync](sync, func(err error) string {
		return "Failed to map GitOps sync"
	})
	if mapErr != nil {
		return nil, mapErr
	}

	return &handlerutil.Out[types.GitOpsSync]{
		Body: body,
	}, nil
}

func (h *GitOpsSyncHandler) DeleteSync(ctx context.Context, input *DeleteGitOpsSyncInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.requireSyncAccess(ctx, input.EnvironmentID, authz.PermGitOpsDelete, input.SyncID); err != nil {
		return nil, err
	}
	if err := h.requireBackupSyncPermission(
		ctx,
		input.EnvironmentID,
		input.SyncID,
		authz.GitOpsSyncModeConditions,
		authz.GitOpsRemoveStackConditions.Required("removeStack", strconv.FormatBool(input.RemoveStack))...,
	); err != nil {
		return nil, err
	}
	actor := handlerutil.CurrentActor(ctx)

	if err := h.syncService.DeleteSync(ctx, input.EnvironmentID, input.SyncID, SyncDelete{Actor: actor, RemoveStack: input.RemoveStack}); err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to delete GitOps sync: "+err.Error())
	}

	return handlerutil.MessageOutput("Sync deleted successfully", ""), nil
}

func (h *GitOpsSyncHandler) PerformSync(ctx context.Context, input *GitOpsSyncActionInput) (*handlerutil.Out[types.GitOpsSyncResult], error) {
	if err := h.requireSyncAccess(ctx, input.EnvironmentID, authz.PermGitOpsSync, input.SyncID); err != nil {
		return nil, err
	}
	if err := h.requireBackupSyncPermission(ctx, input.EnvironmentID, input.SyncID, authz.GitOpsSyncModeConditions); err != nil {
		return nil, err
	}
	actor := handlerutil.CurrentActor(ctx)

	result, err := h.syncService.PerformSync(activity.ActivityRuntimeContext(ctx, h.syncService.jobs.Context()), SyncRequest{
		ChangedFilesOnly: input.ChangedFilesOnly,
		EnvironmentID:    input.EnvironmentID,
		SyncID:           input.SyncID,
		Actor:            actor,
	})
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to perform GitOps sync: "+err.Error())
	}

	return &handlerutil.Out[types.GitOpsSyncResult]{
		Body: types.ApiResponse[types.GitOpsSyncResult]{
			Success: result.Success,
			Data:    *result,
		},
	}, nil
}

func (h *GitOpsSyncHandler) GetStatus(ctx context.Context, input *GetSyncStatusInput) (*handlerutil.Out[types.GitOpsSyncStatus], error) {
	if err := h.requireSyncAccess(ctx, input.EnvironmentID, authz.PermGitOpsRead, input.SyncID); err != nil {
		return nil, err
	}
	status, err := h.syncService.GetSyncStatus(ctx, *input)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to get GitOps sync status")
	}

	return &handlerutil.Out[types.GitOpsSyncStatus]{
		Body: types.ApiResponse[types.GitOpsSyncStatus]{
			Success: true,
			Data:    *status,
		},
	}, nil
}

func (h *GitOpsSyncHandler) BrowseFiles(ctx context.Context, input *BrowseSyncFilesInput) (*handlerutil.Out[types.GitOpsBrowseResponse], error) {
	if err := h.requireSyncAccess(ctx, input.EnvironmentID, authz.PermGitOpsRead, input.SyncID); err != nil {
		return nil, err
	}
	response, err := h.syncService.BrowseFiles(ctx, input.EnvironmentID, input.SyncID, input.Path)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to browse GitOps sync files")
	}

	return &handlerutil.Out[types.GitOpsBrowseResponse]{
		Body: types.ApiResponse[types.GitOpsBrowseResponse]{
			Success: true,
			Data:    *response,
		},
	}, nil
}

func (h *GitOpsSyncHandler) PreviewBackup(ctx context.Context, input *BackupPreviewInput) (*handlerutil.Out[types.GitOpsBackupPreview], error) {
	if err := h.requireSyncAccess(ctx, input.EnvironmentID, authz.PermGitOpsRead, input.SyncID); err != nil {
		return nil, err
	}
	if err := h.requireBackupSyncPermission(ctx, input.EnvironmentID, input.SyncID, authz.GitOpsSyncModeConditions); err != nil {
		return nil, err
	}
	preview, err := h.syncService.PreviewBackup(ctx, input.EnvironmentID, input.SyncID)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to preview Git backup: "+err.Error())
	}

	return &handlerutil.Out[types.GitOpsBackupPreview]{
		Body: types.ApiResponse[types.GitOpsBackupPreview]{
			Success: true,
			Data:    *preview,
		},
	}, nil
}

func (h *GitOpsSyncHandler) BackupHistory(ctx context.Context, input *BackupHistoryInput) (*handlerutil.Out[types.GitOpsBackupHistoryResponse], error) {
	if err := h.requireSyncAccess(ctx, input.EnvironmentID, authz.PermGitOpsRead, input.SyncID); err != nil {
		return nil, err
	}
	if err := h.requireBackupSyncPermission(ctx, input.EnvironmentID, input.SyncID, authz.GitOpsSyncModeConditions); err != nil {
		return nil, err
	}
	history, err := h.syncService.GetBackupHistory(ctx, input.EnvironmentID, input.SyncID, min(input.Limit, maxBackupHistoryLimit))
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to load Git backup history: "+err.Error())
	}

	return &handlerutil.Out[types.GitOpsBackupHistoryResponse]{
		Body: types.ApiResponse[types.GitOpsBackupHistoryResponse]{
			Success: true,
			Data:    *history,
		},
	}, nil
}

func (h *GitOpsSyncHandler) BackupRevision(ctx context.Context, input *BackupRevisionInput) (*handlerutil.Out[types.GitOpsBackupRevision], error) {
	if err := h.requireSyncAccess(ctx, input.EnvironmentID, authz.PermGitOpsRead, input.SyncID); err != nil {
		return nil, err
	}
	if err := h.requireBackupSyncPermission(ctx, input.EnvironmentID, input.SyncID, authz.GitOpsSyncModeConditions); err != nil {
		return nil, err
	}
	revision, err := h.syncService.GetBackupRevision(ctx, input.EnvironmentID, input.SyncID, input.Commit)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to load Git backup revision: "+err.Error())
	}

	return &handlerutil.Out[types.GitOpsBackupRevision]{
		Body: types.ApiResponse[types.GitOpsBackupRevision]{
			Success: true,
			Data:    *revision,
		},
	}, nil
}

func (h *GitOpsSyncHandler) ResolveBackupConflict(ctx context.Context, input *ResolveBackupConflictInput) (*handlerutil.Out[types.GitOpsSyncResult], error) {
	if err := h.requireSyncAccess(ctx, input.EnvironmentID, authz.PermGitOpsSync, input.SyncID); err != nil {
		return nil, err
	}
	if err := h.requireBackupSyncPermission(ctx, input.EnvironmentID, input.SyncID, authz.GitOpsBackupResolveConditions); err != nil {
		return nil, err
	}
	actor := handlerutil.CurrentActor(ctx)

	result, err := h.syncService.ResolveBackupConflict(activity.ActivityRuntimeContext(ctx, h.syncService.jobs.Context()), input.EnvironmentID, input.SyncID, input.Body, actor)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to resolve Git backup conflict: "+err.Error())
	}

	return &handlerutil.Out[types.GitOpsSyncResult]{
		Body: types.ApiResponse[types.GitOpsSyncResult]{
			Success: result.Success,
			Data:    *result,
		},
	}, nil
}
