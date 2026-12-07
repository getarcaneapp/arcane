package metrics

import (
	"context"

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
		EnvironmentID string             `path:"id" doc:"Environment ID"`
		ContainerID   string             `path:"containerId" doc:"Container ID"`
		Range         types.MetricsRange `query:"range" default:"1h" enum:"1h,6h,24h,7d" doc:"History window"`
	}

	ProjectMetricsInput struct {
		EnvironmentID string             `path:"id" doc:"Environment ID"`
		ProjectID     string             `path:"projectId" doc:"Project ID"`
		Range         types.MetricsRange `query:"range" default:"1h" enum:"1h,6h,24h,7d" doc:"History window"`
	}
)

func (h *MetricsHandler) GetHostMetrics(ctx context.Context, input *HostMetricsInput) (*handlerutil.Out[types.MetricsHistory[types.HostMetricPoint]], error) {
	history, err := h.service.HostHistory(ctx, input.Range)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return &handlerutil.Out[types.MetricsHistory[types.HostMetricPoint]]{Body: types.ApiResponse[types.MetricsHistory[types.HostMetricPoint]]{Success: true, Data: history}}, nil
}

func (h *MetricsHandler) GetContainerMetrics(ctx context.Context, input *ContainerMetricsInput) (*handlerutil.Out[types.MetricsHistory[types.ResourceMetricPoint]], error) {
	history, err := h.service.ContainerHistory(ctx, input.ContainerID, input.Range)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return &handlerutil.Out[types.MetricsHistory[types.ResourceMetricPoint]]{Body: types.ApiResponse[types.MetricsHistory[types.ResourceMetricPoint]]{Success: true, Data: history}}, nil
}

func (h *MetricsHandler) GetProjectMetrics(ctx context.Context, input *ProjectMetricsInput) (*handlerutil.Out[types.MetricsHistory[types.ResourceMetricPoint]], error) {
	history, err := h.service.ProjectHistory(ctx, input.ProjectID, input.Range)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return &handlerutil.Out[types.MetricsHistory[types.ResourceMetricPoint]]{Body: types.ApiResponse[types.MetricsHistory[types.ResourceMetricPoint]]{Success: true, Data: history}}, nil
}
