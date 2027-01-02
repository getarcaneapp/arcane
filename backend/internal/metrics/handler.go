package metrics

import (
	"context"

	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
)

type (
	MetricsHandler struct {
		service *MetricsService
	}

	HostMetricsInput struct {
		EnvironmentID string             `path:"id" doc:"Environment ID"`
		Range         types.MetricsRange `query:"range" default:"1h" enum:"1h,6h,24h,7d" doc:"History window"`
	}

	ContainerMetricsInput struct {
		HostMetricsInput

		ContainerID string `path:"containerId" doc:"Container ID"`
	}

	ProjectMetricsInput struct {
		HostMetricsInput

		ProjectID string `path:"projectId" doc:"Project ID"`
	}
)

func historyOut[T any](history T, err error) (*handlerutil.Out[T], error) {
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return &handlerutil.Out[T]{Body: types.ApiResponse[T]{Success: true, Data: history}}, nil
}

func (h *MetricsHandler) GetHostMetrics(ctx context.Context, input *HostMetricsInput) (*handlerutil.Out[types.HostMetricsHistory], error) {
	return historyOut(h.service.HostHistory(ctx, input.Range))
}

func (h *MetricsHandler) GetContainerMetrics(ctx context.Context, input *ContainerMetricsInput) (*handlerutil.Out[types.MetricsHistory[types.ResourceMetricPoint]], error) {
	if err := h.service.containerService.CheckContainerAccess(ctx, input.EnvironmentID, authz.PermContainersRead, input.ContainerID); err != nil {
		return nil, err
	}
	return historyOut(h.service.ContainerHistory(ctx, input.ContainerID, input.Range))
}

func (h *MetricsHandler) GetProjectMetrics(ctx context.Context, input *ProjectMetricsInput) (*handlerutil.Out[types.MetricsHistory[types.ResourceMetricPoint]], error) {
	return historyOut(h.service.ProjectHistory(ctx, input.ProjectID, input.Range))
}

func (h *MetricsHandler) GetProjectMetricsBreakdown(ctx context.Context, input *HostMetricsInput) (*handlerutil.Out[types.ProjectMetricsBreakdown], error) {
	return historyOut(h.service.ProjectBreakdown(ctx, input.Range))
}
