package backup

import (
	"cmp"
	"context"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	Handler struct {
		service *Service
		appCtx  context.Context
	}

	OptionsInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ProjectID     string `path:"projectId" doc:"Project ID"`
	}

	ListInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ProjectID     string `path:"projectId" doc:"Project ID"`
		Start         int    `query:"start" default:"0" doc:"Start index"`
		Limit         int    `query:"limit" default:"20" doc:"Limit"`
		IncludeTotal  bool   `query:"includeTotal" doc:"Return exact totalItems and totalPages; otherwise they are -1 and hasNextPage reports whether more rows exist"`
	}

	CreateInput struct {
		Body          *types.CreateProjectBackupRequest `json:"body,omitempty"`
		EnvironmentID string                            `path:"id" doc:"Environment ID"`
		ProjectID     string                            `path:"projectId" doc:"Project ID"`
	}

	BackupInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ProjectID     string `path:"projectId" doc:"Project ID"`
		BackupID      string `path:"backupId" doc:"Backup ID"`
	}

	DiscoverInput struct {
		Body types.DiscoverBackupsRequest
	}

	RestoreInput struct {
		Body          *types.RestoreProjectBackupRequest `json:"body,omitempty"`
		EnvironmentID string                             `path:"id" doc:"Environment ID"`
		ProjectID     string                             `path:"projectId" doc:"Project ID"`
		BackupID      string                             `path:"backupId" doc:"Backup ID"`
	}
)

func NewHandler(service *Service, appCtx context.Context) *Handler {
	return &Handler{service: service, appCtx: appCtx}
}

func (h *Handler) Options(ctx context.Context, input *OptionsInput) (*handlerutil.Out[types.ProjectExportOptions], error) {
	options, err := h.service.Options(ctx, input.ProjectID)
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}
	return &handlerutil.Out[types.ProjectExportOptions]{Body: types.ApiResponse[types.ProjectExportOptions]{Success: true, Data: options}}, nil
}

func (h *Handler) List(ctx context.Context, input *ListInput) (*handlerutil.Page[types.ProjectBackup], error) {
	backups, page, err := h.service.List(ctx, input.ProjectID, pagination.Params{Start: input.Start, Limit: cmp.Or(input.Limit, 20), SkipCount: !input.IncludeTotal})
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}
	return &handlerutil.Page[types.ProjectBackup]{
		Body: types.Paginated[types.ProjectBackup]{Success: true, Data: backups, Pagination: handlerutil.PaginationResponse(page)},
	}, nil
}

func (h *Handler) Create(ctx context.Context, input *CreateInput) (*handlerutil.Out[types.ProjectBackup], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	entry, err := h.service.StartBackup(activity.ActivityRuntimeContext(ctx, h.appCtx), StartOptions{
		User:          *user,
		EnvironmentID: input.EnvironmentID,
		ProjectID:     input.ProjectID,
		Request:       kit.FromPtr(input.Body),
	})
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}
	return &handlerutil.Out[types.ProjectBackup]{Body: types.ApiResponse[types.ProjectBackup]{Success: true, Data: entry}}, nil
}

func (h *Handler) Get(ctx context.Context, input *BackupInput) (*handlerutil.Out[types.ProjectBackup], error) {
	entry, err := h.service.Get(ctx, input.ProjectID, input.BackupID)
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}
	return &handlerutil.Out[types.ProjectBackup]{Body: types.ApiResponse[types.ProjectBackup]{Success: true, Data: entry}}, nil
}

func (h *Handler) Delete(ctx context.Context, input *BackupInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.service.Delete(ctx, input.ProjectID, input.BackupID); err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}
	return handlerutil.MessageOutput("Project backup deleted successfully", ""), nil
}

func (h *Handler) Restore(ctx context.Context, input *RestoreInput) (*handlerutil.Out[types.MessageResponse], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	activityID, err := h.service.StartRestore(activity.ActivityRuntimeContext(ctx, h.appCtx), StartRestoreOptions{
		User:          *user,
		EnvironmentID: input.EnvironmentID,
		ProjectID:     input.ProjectID,
		BackupID:      input.BackupID,
		Request:       kit.FromPtr(input.Body),
	})
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}
	return handlerutil.MessageOutput("Project restore started", activityID), nil
}

func (h *Handler) Discover(ctx context.Context, input *DiscoverInput) (*handlerutil.Out[types.DiscoverVolumeBackupsResponse], error) {
	if _, err := handlerutil.RequireUser(ctx); err != nil {
		return nil, err
	}
	if err := input.Body.Validate(); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	local := input.Body.Destination == types.VolumeBackupDestinationLocal
	var destinationIDs []string
	if !local {
		destinationIDs = []string{input.Body.S3DestinationID}
	}
	count, failures, err := h.service.DiscoverBackups(ctx, DiscoverOptions{S3DestinationIDs: destinationIDs, Local: local})
	if err != nil && count == 0 {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), err.Error())
	}
	if err != nil {
		failures = append(failures, err.Error())
	}
	return &handlerutil.Out[types.DiscoverVolumeBackupsResponse]{
		Body: types.ApiResponse[types.DiscoverVolumeBackupsResponse]{
			Success: true,
			Data:    types.DiscoverVolumeBackupsResponse{Count: count, Errors: failures},
		},
	}, nil
}
