package updater

import (
	"cmp"
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"
	"kit.getarcane.app/mapping"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/updater/children/patch"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	UpdaterHandler struct {
		updaterService *UpdaterService
		appCtx         context.Context
	}

	PatchDeploymentInput struct {
		types.EnvironmentInput
		DeploymentID string `path:"deploymentId"`
		Action       string `query:"action" required:"true" enum:"approve,reject,rollback"`
	}

	RunUpdaterInput struct {
		Body          *types.UpdaterOptions `doc:"Updater run options"`
		EnvironmentID string                `path:"id" doc:"Environment ID"`
		Automatic     bool                  `query:"automatic" doc:"Honor updater opt-out labels and excluded containers, as automatic runs do"`
	}

	UpdateContainerInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		ContainerID   string `path:"containerId" doc:"Container ID to update"`
		Async         bool   `query:"async" doc:"Return an accepted activity immediately instead of waiting for the update"`
	}

	updateContainerOutput struct {
		Body   types.ApiResponse[any]
		Status int
	}

	GetUpdaterHistoryInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Limit         int    `query:"limit" default:"50" doc:"Number of history entries to return"`
	}

	GetUpdaterOverviewInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Days          int    `query:"days" default:"30" minimum:"1" maximum:"365" doc:"Days of update history to summarize"`
	}
)

func (h *UpdaterHandler) RunUpdater(ctx context.Context, input *RunUpdaterInput) (*handlerutil.Out[*types.UpdaterResult], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.updaterService.AggregateApplyPending(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to run updater: " + err.Error())
		}
		return &handlerutil.Out[*types.UpdaterResult]{Body: body}, nil
	}
	out, err := h.updaterService.ApplyPending(activity.ActivityRuntimeContext(ctx, h.appCtx), types.UpdaterOptions{
		Type:                     kit.FromPtr(input.Body).Type,
		ResourceIds:              kit.FromPtr(input.Body).ResourceIds,
		ForceUpdate:              kit.FromPtr(input.Body).ForceUpdate,
		DryRun:                   kit.FromPtr(input.Body).DryRun,
		IgnoreSettingsExclusions: !input.Automatic,
	})
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to run updater: "+apiErr.Message)
	}

	return &handlerutil.Out[*types.UpdaterResult]{
		Body: types.ApiResponse[*types.UpdaterResult]{
			Success: true,
			Data:    out,
		},
	}, nil
}

func (h *UpdaterHandler) ListPatchDeployments(ctx context.Context, _ *types.EnvironmentInput) (*handlerutil.Out[[]types.PatchDeployment], error) {
	rows, err := h.updaterService.patches.List(ctx)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return &handlerutil.Out[[]types.PatchDeployment]{Body: types.ApiResponse[[]types.PatchDeployment]{Success: true, Data: rows}}, nil
}

func (h *UpdaterHandler) DecidePatchDeployment(ctx context.Context, input *PatchDeploymentInput) (*handlerutil.Out[types.MessageResponse], error) {
	_, err := h.updaterService.patches.Run(ctx, patch.Request{ID: input.DeploymentID, Action: input.Action}, h.updaterService.restartPatches)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return handlerutil.MessageOutput("Patch deployment updated", ""), nil
}

func (h *UpdaterHandler) GetUpdaterStatus(ctx context.Context, input *types.EnvironmentInput) (*handlerutil.Out[types.UpdaterStatus], error) {
	return &handlerutil.Out[types.UpdaterStatus]{
		Body: types.ApiResponse[types.UpdaterStatus]{
			Success: true,
			Data:    h.updaterService.GetStatus(),
		},
	}, nil
}

func (h *UpdaterHandler) GetUpdaterHistory(ctx context.Context, input *GetUpdaterHistoryInput) (*handlerutil.Out[[]types.AutoUpdateRecord], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.updaterService.AggregateHistory(ctx, cmp.Or(max(input.Limit, 0), 50))
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to get updater history: " + err.Error())
		}
		return &handlerutil.Out[[]types.AutoUpdateRecord]{Body: body}, nil
	}
	history, err := h.updaterService.deps.DB.ListAutoUpdateRecords(ctx, int64(cmp.Or(max(input.Limit, 0), 50)))
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to get updater history: " + err.Error())
	}

	records, err := mapping.MapSlice[database.AutoUpdateRecord, types.AutoUpdateRecord](history)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to get updater history: " + err.Error())
	}

	return &handlerutil.Out[[]types.AutoUpdateRecord]{
		Body: types.ApiResponse[[]types.AutoUpdateRecord]{
			Success: true,
			Data:    records,
		},
	}, nil
}

func (h *UpdaterHandler) GetUpdaterOverview(ctx context.Context, input *GetUpdaterOverviewInput) (*handlerutil.Out[types.UpdaterOverview], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.updaterService.AggregateOverview(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to get update overview: " + err.Error())
		}
		return &handlerutil.Out[types.UpdaterOverview]{Body: body}, nil
	}
	overview, err := h.updaterService.GetOverview(ctx, input.Days)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to get update overview: " + err.Error())
	}
	return &handlerutil.Out[types.UpdaterOverview]{
		Body: types.ApiResponse[types.UpdaterOverview]{
			Success: true,
			Data:    *overview,
		},
	}, nil
}

func (h *UpdaterHandler) updateContainer(ctx context.Context, input *UpdateContainerInput) (*updateContainerOutput, error) {
	runtimeCtx := activity.ActivityRuntimeContext(ctx, h.appCtx)
	if input.Async {
		acceptedActivity, err := h.updaterService.AcceptSingleContainerUpdate(runtimeCtx, input.ContainerID)
		if err != nil {
			return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), "Failed to accept container update: "+err.Error())
		}
		return &updateContainerOutput{
			Status: http.StatusAccepted,
			Body: types.ApiResponse[any]{
				Success: true,
				Data:    acceptedActivity,
			},
		}, nil
	}
	out, err := h.updaterService.UpdateSingleContainer(runtimeCtx, input.ContainerID)
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), "Failed to run updater: "+err.Error())
	}

	return &updateContainerOutput{
		Status: http.StatusOK,
		Body: types.ApiResponse[any]{
			Success: true,
			Data:    out,
		},
	}, nil
}

func (h *UpdaterHandler) CheckProjectUpdates(ctx context.Context, input *types.UpdaterCheckProjectInput) (*handlerutil.Out[*types.ProjectUpdateInfo], error) {
	result, err := h.updaterService.CheckProjectUpdates(ctx, input.ProjectID)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to check project updates: "+apiErr.Message)
	}
	return &handlerutil.Out[*types.ProjectUpdateInfo]{
		Body: types.ApiResponse[*types.ProjectUpdateInfo]{
			Success: true,
			Data:    result,
		},
	}, nil
}
