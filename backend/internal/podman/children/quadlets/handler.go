package quadlets

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/podman"
	"getarcane.dev/types/v3"
)

type (
	Handler struct {
		service *Service
		audit   func(ctx context.Context, environmentID, action, resourceType, resourceName string, metadata map[string]any)
	}

	ListQuadletsInput struct {
		EnvironmentID string   `path:"id" doc:"Environment ID"`
		Search        string   `query:"search" doc:"Search query"`
		Sort          string   `query:"sort" doc:"Column to sort by"`
		Order         string   `query:"order" default:"asc" doc:"Sort direction (asc or desc)"`
		Name          []string `query:"name,explode" doc:"Filter by quadlet name"`
		Status        []string `query:"status,explode" doc:"Filter by status"`
		Start         int      `query:"start" default:"0" doc:"Start index for pagination"`
		Limit         int      `query:"limit" default:"20" doc:"Number of items per page"`
	}

	QuadletInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Name          string `path:"name" doc:"Quadlet file name"`
	}

	InstallQuadletInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Body          types.QuadletInstallRequest
	}

	PreviewQuadletInput struct {
		Intent string `query:"intent" required:"true" enum:"create,update"`
		InstallQuadletInput
	}

	UpdateQuadletInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Name          string `path:"name" doc:"Quadlet file name"`
		Body          types.QuadletUpdateRequest
	}

	QuadletActionInput struct {
		EnvironmentID string `path:"id" doc:"Environment ID"`
		Name          string `path:"name" doc:"Quadlet file name"`
		Action        string `query:"action" required:"true" enum:"start,stop,restart" doc:"systemd lifecycle action"`
	}
)

func NewHandler(service *Service, audit func(ctx context.Context, environmentID, action, resourceType, resourceName string, metadata map[string]any)) *Handler {
	return &Handler{service: service, audit: audit}
}

func (h *Handler) List(ctx context.Context, input *ListQuadletsInput) (*handlerutil.Page[types.QuadletDetail], error) {
	params := handlerutil.PaginationParams(input.Start, input.Limit, input.Sort, input.Order, input.Search)
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := handlerutil.AggregatePaginated(ctx, quadletPagination, params)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to list quadlets: " + err.Error())
		}
		return &handlerutil.Page[types.QuadletDetail]{Body: body}, nil
	}

	items, page, err := h.service.ListPaginated(ctx, map[string][]string{
		"name":   input.Name,
		"status": input.Status,
	}, params)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to list quadlets: "+apiErr.Message)
	}
	return &handlerutil.Page[types.QuadletDetail]{
		Body: types.Paginated[types.QuadletDetail]{
			Success:    true,
			Data:       items,
			Pagination: handlerutil.PaginationResponse(page),
		},
	}, nil
}

func (h *Handler) Get(ctx context.Context, input *QuadletInput) (*handlerutil.Out[types.QuadletDetail], error) {
	detail, err := h.service.Get(ctx, input.Name)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to get quadlet: "+apiErr.Message)
	}
	return &handlerutil.Out[types.QuadletDetail]{Body: types.ApiResponse[types.QuadletDetail]{Success: true, Data: detail}}, nil
}

func (h *Handler) File(ctx context.Context, input *QuadletInput) (*handlerutil.Out[types.QuadletFile], error) {
	file, err := h.service.File(ctx, input.Name)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to read quadlet file: "+apiErr.Message)
	}
	return &handlerutil.Out[types.QuadletFile]{Body: types.ApiResponse[types.QuadletFile]{Success: true, Data: file}}, nil
}

func (h *Handler) Preview(ctx context.Context, input *PreviewQuadletInput) (*handlerutil.Out[types.QuadletPreview], error) {
	preview, err := h.service.Preview(ctx, input.Body)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	return &handlerutil.Out[types.QuadletPreview]{Body: types.ApiResponse[types.QuadletPreview]{Success: true, Data: preview}}, nil
}

func (h *Handler) Journal(ctx context.Context, input *QuadletInput) (*handlerutil.Out[string], error) {
	if err := middleware.RequirePermissions(ctx, input.EnvironmentID, []string{authz.PermContainersLogs}); err != nil {
		return nil, err
	}
	journal, err := h.service.Journal(ctx, input.Name)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), apiErr.Message)
	}
	return &handlerutil.Out[string]{Body: types.ApiResponse[string]{Success: true, Data: journal}}, nil
}

func (h *Handler) Install(ctx context.Context, input *InstallQuadletInput) (*handlerutil.Out[types.QuadletInstallReport], error) {
	report, err := h.service.Install(ctx, input.Body)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to install quadlet: "+apiErr.Message)
	}
	h.audit(ctx, input.EnvironmentID, "quadlet.install", "quadlet", input.Body.Name, map[string]any{"app": input.Body.App})
	return &handlerutil.Out[types.QuadletInstallReport]{Body: types.ApiResponse[types.QuadletInstallReport]{Success: true, Data: report}}, nil
}

func (h *Handler) Update(ctx context.Context, input *UpdateQuadletInput) (*handlerutil.Out[types.QuadletInstallReport], error) {
	report, err := h.service.Update(ctx, input.Name, input.Body)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to update quadlet: "+apiErr.Message)
	}
	h.audit(ctx, input.EnvironmentID, "quadlet.update", "quadlet", input.Name, nil)
	return &handlerutil.Out[types.QuadletInstallReport]{Body: types.ApiResponse[types.QuadletInstallReport]{Success: true, Data: report}}, nil
}

func (h *Handler) Delete(ctx context.Context, input *QuadletInput) (*handlerutil.Out[types.QuadletRemoveReport], error) {
	report, err := h.service.Delete(ctx, input.Name)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to remove quadlet: "+apiErr.Message)
	}
	h.audit(ctx, input.EnvironmentID, "quadlet.delete", "quadlet", input.Name, nil)
	return &handlerutil.Out[types.QuadletRemoveReport]{Body: types.ApiResponse[types.QuadletRemoveReport]{Success: true, Data: report}}, nil
}

func (h *Handler) Action(ctx context.Context, input *QuadletActionInput) (*handlerutil.Out[types.PodmanUnitStatus], error) {
	status, err := h.service.Lifecycle(ctx, input.Name, map[string]func(podman.Systemd, context.Context, string) error{
		"start":   podman.Systemd.Start,
		"stop":    podman.Systemd.Stop,
		"restart": podman.Systemd.Restart,
	}[input.Action])
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to "+input.Action+" quadlet: "+apiErr.Message)
	}
	h.audit(ctx, input.EnvironmentID, "quadlet."+input.Action, "quadlet", input.Name, map[string]any{"unit": status.Name})
	return &handlerutil.Out[types.PodmanUnitStatus]{Body: types.ApiResponse[types.PodmanUnitStatus]{Success: true, Data: status}}, nil
}
