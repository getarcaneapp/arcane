package stats

import (
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Get(ctx context.Context, _ *types.EnvironmentInput) (*handlerutil.Out[types.BackupStorageStats], error) {
	return h.respond(ctx, "Failed to load backup storage stats: ", 0, h.service.Get)
}

func (h *Handler) Refresh(ctx context.Context, _ *types.EnvironmentInput) (*handlerutil.Out[types.BackupStorageStats], error) {
	return h.respond(ctx, "Failed to refresh backup storage stats: ", timeouts.DefaultAgentProxy, h.service.Refresh)
}

func (h *Handler) respond(
	ctx context.Context,
	errPrefix string,
	timeout time.Duration,
	load func(context.Context) (types.BackupStorageStats, error),
) (*handlerutil.Out[types.BackupStorageStats], error) {
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		body, err := h.service.Aggregate(ctx, timeout)
		if err != nil {
			return nil, huma.Error500InternalServerError(errPrefix + err.Error())
		}
		return &handlerutil.Out[types.BackupStorageStats]{Body: body}, nil
	}
	stats, err := load(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError(errPrefix + err.Error())
	}
	return &handlerutil.Out[types.BackupStorageStats]{Body: types.ApiResponse[types.BackupStorageStats]{Success: true, Data: stats}}, nil
}
