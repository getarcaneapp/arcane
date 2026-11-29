package volume

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	mobyClient "github.com/moby/moby/client"
	"github.com/samber/mo"

	"getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/middleware"
	activitylib "getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	VolumeHandler struct {
		volumeService      *VolumeService
		dockerService      *dockerInternal.DockerClientService
		activityService    *activity.ActivityService
		environmentService *environment.EnvironmentService
		appCtx             context.Context
	}

	VolumeUsageCountsData struct {
		Inuse  int `json:"inuse"`
		Unused int `json:"unused"`
		Total  int `json:"total"`
	}

	ListVolumesInput struct {
		EnvironmentID   string `path:"id" doc:"Environment ID"`
		Search          string `query:"search" doc:"Search query"`
		Sort            string `query:"sort" doc:"Column to sort by"`
		Order           string `query:"order" default:"asc" doc:"Sort direction (asc or desc)"`
		InUse           string `query:"inUse" doc:"Filter by in-use status (true/false)"`
		Label           string `query:"label" doc:"Filter by label key or key=value"`
		Start           int    `query:"start" default:"0" doc:"Start index for pagination"`
		Limit           int    `query:"limit" default:"20" doc:"Number of items per page"`
		IncludeInternal bool   `query:"includeInternal" default:"false" doc:"Include internal volumes"`
	}

	ListVolumesOutput struct {
		Body types.PaginatedWithCounts[types.Volume, VolumeUsageCountsData]
	}

	GetVolumeInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		VolumeName    string `path:"volumeName" doc:"Volume name"`
	}

	CreateVolumeInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		types.Create[types.Volume]
	}

	RenameVolumeInput struct {
		EnvironmentID string             `path:"id" doc:"Environment ID"`
		VolumeName    string             `path:"volumeName" doc:"Current volume name"`
		Body          types.VolumeRename `doc:"Volume rename data"`
	}

	RemoveVolumeInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		VolumeName    string `path:"volumeName" doc:"Volume name"`
		Force         bool   `query:"force" doc:"Force removal"`
	}

	VolumePruneReportData struct {
		ActivityID     *string  `json:"activityId,omitempty"`
		VolumesDeleted []string `json:"volumesDeleted,omitempty"`
		SpaceReclaimed uint64   `json:"spaceReclaimed"`
	}

	GetVolumeUsageInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		VolumeName    string `path:"volumeName" doc:"Volume name"`
	}

	VolumeUsageResponse struct {
		Containers []string `json:"containers"`
		InUse      bool     `json:"inUse"`
	}

	GetVolumeUsageCountsInput struct {
		EnvironmentID   string `path:"id" doc:"Environment ID"`
		IncludeInternal bool   `query:"includeInternal" default:"false" doc:"Include internal volumes"`
	}
)

func (h *VolumeHandler) ListVolumes(ctx context.Context, input *ListVolumesInput) (*ListVolumesOutput, error) {
	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	if input.InUse != "" {
		params.Filters["inUse"] = input.InUse
	}
	if input.Label != "" {
		params.Filters["label"] = input.Label
	}

	params.Limit = cmp.Or(params.Limit, 20)

	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.volumeService.AggregateVolumes(ctx, params)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to list volumes: " + err.Error())
		}
		return &ListVolumesOutput{Body: body}, nil
	}

	volumes, paginationResp, counts, err := h.volumeService.ListVolumesPaginated(ctx, params, input.IncludeInternal)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to list volumes: " + err.Error())
	}

	return &ListVolumesOutput{
		Body: types.PaginatedWithCounts[types.Volume, VolumeUsageCountsData]{
			Success: true,
			Data:    volumes,
			Counts: VolumeUsageCountsData{
				Inuse:  counts.Inuse,
				Unused: counts.Unused,
				Total:  counts.Total,
			},
			Pagination: handlerutil.PaginationResponse(paginationResp),
		},
	}, nil
}

func (h *VolumeHandler) GetVolume(ctx context.Context, input *GetVolumeInput) (*handlerutil.Out[*types.Volume], error) {
	if err := h.volumeService.CheckVolumeAccess(ctx, input.EnvironmentID, authz.PermVolumesRead, input.VolumeName); err != nil {
		return nil, err
	}
	vol, err := h.volumeService.GetVolumeByName(ctx, input.VolumeName)
	if err != nil {
		return nil, huma.Error404NotFound("Volume not found: " + err.Error())
	}

	return &handlerutil.Out[*types.Volume]{
		Body: types.ApiResponse[*types.Volume]{
			Success: true,
			Data:    vol,
		},
	}, nil
}

func (h *VolumeHandler) CreateVolume(ctx context.Context, input *CreateVolumeInput) (*handlerutil.Out[*types.Volume], error) {
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	options := mobyClient.VolumeCreateOptions{
		Name:       input.Body.Name,
		Driver:     input.Body.Driver,
		Labels:     input.Body.Labels,
		DriverOpts: input.Body.Options,
	}

	var response *types.Volume
	runtimeCtx := activitylib.ActivityRuntimeContext(ctx, h.appCtx)
	activityID, err := activitylib.RunHandlerActivity(runtimeCtx, h.activityService, activitylib.HandlerOptions{
		EnvironmentID:  input.EnvironmentID,
		Type:           types.ActivityTypeResourceAction,
		ResourceType:   "volume",
		ResourceID:     input.Body.Name,
		ResourceName:   input.Body.Name,
		User:           user,
		Step:           "Creating volume",
		Message:        "Creating volume",
		SuccessMessage: "Volume created successfully",
		Metadata: database.JSON{
			"action": "create_volume",
			"driver": input.Body.Driver,
		},
	}, func(runtimeCtx context.Context) error {
		unlock, lockErr := h.volumeService.LockVolumes(runtimeCtx, []string{options.Name})
		if lockErr != nil {
			return lockErr
		}
		defer unlock()
		var createErr error
		response, createErr = h.volumeService.CreateVolume(runtimeCtx, options, *user)
		return createErr
	})
	if err != nil {
		apiErr := common.ToAPIError(common.ClassifyDockerError(err))
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	response.ActivityID = mo.EmptyableToOption(strings.TrimSpace(activityID)).ToPointer()

	return &handlerutil.Out[*types.Volume]{
		Body: types.ApiResponse[*types.Volume]{
			Success: true,
			Data:    response,
		},
	}, nil
}

func (h *VolumeHandler) RenameVolume(ctx context.Context, input *RenameVolumeInput) (*handlerutil.Out[*types.Volume], error) {
	if input.EnvironmentID == "0" {
		if err := h.volumeService.CheckVolumeAccess(ctx, input.EnvironmentID, authz.PermVolumesRename, input.VolumeName); err != nil {
			return nil, err
		}
	}
	if input.EnvironmentID != "0" {
		remotePath := fmt.Sprintf("/api/agents/0/volumes/%s/rename", url.PathEscape(input.VolumeName))
		response, err := handlerutil.RemoteJSONProxy(h.environmentService.ProxyJSONRequest).JSON[types.ApiResponse[*types.Volume]](ctx, input.EnvironmentID, http.MethodPost, remotePath, input.Body)
		if err != nil {
			return nil, err
		}
		return &handlerutil.Out[*types.Volume]{Body: *response}, nil
	}

	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	var response *types.Volume
	runtimeCtx := activitylib.ActivityRuntimeContext(ctx, h.appCtx)
	activityID, err := activitylib.RunHandlerActivity(runtimeCtx, h.activityService, activitylib.HandlerOptions{
		EnvironmentID:  input.EnvironmentID,
		Type:           types.ActivityTypeResourceAction,
		ResourceType:   "volume",
		ResourceID:     input.VolumeName,
		ResourceName:   input.VolumeName,
		User:           user,
		Step:           "Renaming volume",
		Message:        "Renaming volume",
		SuccessMessage: "Volume renamed successfully",
		Metadata: database.JSON{
			"action":  "rename_volume",
			"oldName": input.VolumeName,
			"newName": input.Body.Name,
		},
	}, func(runtimeCtx context.Context) error {
		var renameErr error
		response, renameErr = h.volumeService.RenameVolume(runtimeCtx, input.VolumeName, input.Body.Name, *user)
		return renameErr
	})
	if err != nil {
		var conflictErr *types.ProjectVolumeRenameConflictError
		var inUseErr *types.ProjectVolumeRenameInUseError
		var spaceErr *types.ProjectVolumeRenameInsufficientSpaceError
		switch {
		case errors.Is(err, common.ErrBadRequest):
			return nil, huma.Error400BadRequest(err.Error())
		case errors.As(err, &conflictErr), errors.As(err, &inUseErr):
			return nil, huma.Error409Conflict(err.Error())
		case errors.As(err, &spaceErr):
			return nil, huma.NewError(http.StatusInsufficientStorage, err.Error())
		case errors.Is(err, common.ErrNotFound):
			return nil, huma.Error404NotFound(err.Error())
		default:
			return nil, huma.Error500InternalServerError("Failed to rename volume: " + err.Error())
		}
	}
	response.ActivityID = mo.EmptyableToOption(strings.TrimSpace(activityID)).ToPointer()

	return &handlerutil.Out[*types.Volume]{Body: types.ApiResponse[*types.Volume]{Success: true, Data: response}}, nil
}

func (h *VolumeHandler) RemoveVolume(ctx context.Context, input *RemoveVolumeInput) (*handlerutil.Out[types.MessageResponse], error) {
	if err := h.volumeService.CheckVolumeAccess(ctx, input.EnvironmentID, authz.PermVolumesDelete, input.VolumeName); err != nil {
		return nil, err
	}
	user, err := handlerutil.RequireUser(ctx)
	if err != nil {
		return nil, err
	}

	runtimeCtx := activitylib.ActivityRuntimeContext(ctx, h.appCtx)
	activityID, err := activitylib.RunHandlerActivity(runtimeCtx, h.activityService, activitylib.HandlerOptions{
		EnvironmentID:  input.EnvironmentID,
		Type:           types.ActivityTypeResourceAction,
		ResourceType:   "volume",
		ResourceID:     input.VolumeName,
		ResourceName:   input.VolumeName,
		User:           user,
		Step:           "Removing volume",
		Message:        "Removing volume",
		SuccessMessage: "Volume removed successfully",
		Metadata: database.JSON{
			"action": "remove_volume",
			"force":  input.Force,
		},
	}, func(runtimeCtx context.Context) error {
		unlock, lockErr := h.volumeService.LockVolumes(runtimeCtx, []string{input.VolumeName})
		if lockErr != nil {
			return lockErr
		}
		defer unlock()
		return h.volumeService.DeleteVolume(runtimeCtx, input.VolumeName, input.Force, *user)
	})
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(common.ClassifyDockerError(err)).HTTPStatus(), "Failed to delete volume: "+err.Error())
	}

	return handlerutil.MessageOutput("Volume removed successfully", activityID), nil
}

func (h *VolumeHandler) PruneVolumes(ctx context.Context, input *types.EnvironmentInput) (*handlerutil.Out[VolumePruneReportData], error) {
	var report *types.VolumePruneReport
	runtimeCtx := activitylib.ActivityRuntimeContext(ctx, h.appCtx)
	activityID, err := activitylib.RunHandlerActivity(runtimeCtx, h.activityService, activitylib.HandlerOptions{
		EnvironmentID:  input.EnvironmentID,
		Type:           types.ActivityTypeResourceAction,
		ResourceType:   "volume",
		Step:           "Pruning unused volumes",
		Message:        "Pruning unused volumes",
		SuccessMessage: "Volumes pruned successfully",
		Metadata:       database.JSON{"action": "prune_volumes"},
	}, func(runtimeCtx context.Context) error {
		var pruneErr error
		report, pruneErr = h.volumeService.PruneVolumes(runtimeCtx)
		return pruneErr
	})
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to prune volumes: " + err.Error())
	}

	return &handlerutil.Out[VolumePruneReportData]{
		Body: types.ApiResponse[VolumePruneReportData]{
			Success: true,
			Data: VolumePruneReportData{
				VolumesDeleted: report.VolumesDeleted,
				SpaceReclaimed: report.SpaceReclaimed,
				ActivityID:     mo.EmptyableToOption(strings.TrimSpace(activityID)).ToPointer(),
			},
		},
	}, nil
}

func (h *VolumeHandler) GetVolumeUsage(ctx context.Context, input *GetVolumeUsageInput) (*handlerutil.Out[VolumeUsageResponse], error) {
	if err := h.volumeService.CheckVolumeAccess(ctx, input.EnvironmentID, authz.PermVolumesRead, input.VolumeName); err != nil {
		return nil, err
	}
	inUse, containers, err := h.volumeService.GetVolumeUsage(ctx, input.VolumeName)
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(common.ClassifyDockerError(err)).HTTPStatus(), "Failed to get volume usage: "+err.Error())
	}

	return &handlerutil.Out[VolumeUsageResponse]{
		Body: types.ApiResponse[VolumeUsageResponse]{
			Success: true,
			Data: VolumeUsageResponse{
				InUse:      inUse,
				Containers: containers,
			},
		},
	}, nil
}

func (h *VolumeHandler) GetVolumeUsageCounts(ctx context.Context, input *GetVolumeUsageCountsInput) (*handlerutil.Out[VolumeUsageCountsData], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.volumeService.AggregateVolumeCounts(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to get volume counts: " + err.Error())
		}
		return &handlerutil.Out[VolumeUsageCountsData]{Body: body}, nil
	}

	_, _, counts, err := h.volumeService.ListVolumesPaginated(ctx, pagination.QueryParams{}, input.IncludeInternal)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to get volume counts: " + err.Error())
	}

	return &handlerutil.Out[VolumeUsageCountsData]{
		Body: types.ApiResponse[VolumeUsageCountsData]{
			Success: true,
			Data: VolumeUsageCountsData{
				Inuse:  counts.Inuse,
				Unused: counts.Unused,
				Total:  counts.Total,
			},
		},
	}, nil
}

func (h *VolumeHandler) GetVolumeSizes(ctx context.Context, input *types.EnvironmentInput) (*handlerutil.Out[[]types.VolumeSize], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.volumeService.AggregateVolumeSizes(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError(err.Error())
		}
		return &handlerutil.Out[[]types.VolumeSize]{Body: body}, nil
	}

	if ps, ok := middleware.PermissionsFromContext(ctx); ok && !ps.Allows(authz.PermVolumesList, input.EnvironmentID) {
		return nil, huma.Error403Forbidden("permission denied: " + authz.PermVolumesList)
	}

	return &handlerutil.Out[[]types.VolumeSize]{
		Body: types.ApiResponse[[]types.VolumeSize]{
			Success: true,
			Data:    h.volumeService.sizes.List(ctx),
		},
	}, nil
}

func (h *VolumeHandler) RefreshVolumeSize(ctx context.Context, input *GetVolumeInput) (*handlerutil.Out[types.VolumeSize], error) {
	if err := h.volumeService.CheckVolumeAccess(ctx, input.EnvironmentID, authz.PermVolumesRead, input.VolumeName); err != nil {
		return nil, err
	}
	measured, err := h.volumeService.sizes.Refresh(ctx, input.VolumeName)
	if err != nil {
		return nil, huma.NewError(common.ToAPIError(err).HTTPStatus(), "Failed to refresh volume size: "+err.Error())
	}
	return &handlerutil.Out[types.VolumeSize]{
		Body: types.ApiResponse[types.VolumeSize]{
			Success: true,
			Data:    measured,
		},
	}, nil
}
