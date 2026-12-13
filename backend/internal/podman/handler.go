package podman

import (
	"cmp"
	"context"
	"log/slog"
	"maps"

	"github.com/danielgtaylor/huma/v2"
	"github.com/samber/mo"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	Handler struct {
		service      *Service
		eventService *eventInternal.EventService
	}

	RunPodmanAutoUpdateInput struct {
		Body          *types.PodmanAutoUpdateOptions
		EnvironmentID string `path:"id" doc:"Environment ID"`
	}
)

func (h *Handler) GetStatus(ctx context.Context, _ *types.EnvironmentInput) (*handlerutil.Out[types.PodmanStatus], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.service.AggregateStatus(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("Failed to get Podman status: " + err.Error())
		}
		return &handlerutil.Out[types.PodmanStatus]{Body: body}, nil
	}
	return &handlerutil.Out[types.PodmanStatus]{Body: types.ApiResponse[types.PodmanStatus]{Success: true, Data: h.service.Status(ctx)}}, nil
}

func (h *Handler) GetInfo(ctx context.Context, _ *types.EnvironmentInput) (*handlerutil.Out[types.PodmanInfo], error) {
	info, err := h.service.Info(ctx)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to get Podman info: "+apiErr.Message)
	}
	return &handlerutil.Out[types.PodmanInfo]{Body: types.ApiResponse[types.PodmanInfo]{Success: true, Data: info}}, nil
}

func (h *Handler) RunAutoUpdate(ctx context.Context, input *RunPodmanAutoUpdateInput) (*handlerutil.Out[types.PodmanAutoUpdateResult], error) {
	opts := kit.FromPtr(input.Body)
	result, err := h.service.AutoUpdate(ctx, opts)
	if err != nil {
		apiErr := common.ToAPIError(err)
		return nil, huma.NewError(apiErr.HTTPStatus(), "Failed to run Podman auto-update: "+apiErr.Message)
	}
	h.audit(ctx, input.EnvironmentID, "autoupdate", "autoupdate", "", map[string]any{
		"mode":    result.Mode,
		"dryRun":  opts.DryRun,
		"reports": len(result.Reports),
	})
	return &handlerutil.Out[types.PodmanAutoUpdateResult]{Body: types.ApiResponse[types.PodmanAutoUpdateResult]{Success: true, Data: result}}, nil
}

func (h *Handler) audit(ctx context.Context, environmentID, action, resourceType, resourceName string, metadata map[string]any) {
	actor := handlerutil.CurrentActor(ctx)
	meta := database.JSON{"action": action}
	maps.Copy(meta, metadata)

	if _, err := h.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventType("podman." + action),
		Severity:      eventInternal.EventSeverityInfo,
		Title:         "Podman operation: " + action,
		Description:   "Podman operation '" + action + "' completed",
		ResourceType:  new("podman." + resourceType),
		ResourceID:    mo.EmptyableToOption(resourceName).ToPointer(),
		ResourceName:  mo.EmptyableToOption(resourceName).ToPointer(),
		UserID:        mo.EmptyableToOption(actor.ID).ToPointer(),
		Username:      mo.EmptyableToOption(actor.Username).ToPointer(),
		EnvironmentID: new(cmp.Or(environmentID, "0")),
		Metadata:      meta,
	}); err != nil {
		slog.WarnContext(ctx, "Failed to audit Podman mutation", "action", action, "error", err)
	}
}
