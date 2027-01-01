package metrics

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

type (
	Module struct {
		service *MetricsService
	}
)

func New(service *MetricsService) *Module {
	return &Module{service: service}
}

func (m *Module) RegisterRoutes(api huma.API) {
	h := &MetricsHandler{service: kit.FromPtr(m).service}

	handlerutil.RegisterSecured(api,
		handlerutil.Operation(
			"get-host-metrics",
			http.MethodGet,
			"/agents/{id}/metrics/host",
			"Get host metrics history",
			"Get CPU, memory, disk, load average, and network history for the environment's host",
			"Metrics",
		),
		authz.PermSystemRead, h.GetHostMetrics)

	handlerutil.RegisterSecured(api,
		handlerutil.Operation(
			"get-container-metrics",
			http.MethodGet,
			"/agents/{id}/containers/{containerId}/metrics",
			"Get container metrics history",
			"Get CPU, memory, network, and block I/O history for a container",
			"Metrics",
		),
		authz.PermContainersRead, h.GetContainerMetrics)

	handlerutil.RegisterSecured(api,
		handlerutil.Operation(
			"get-project-metrics",
			http.MethodGet,
			"/agents/{id}/projects/{projectId}/metrics",
			"Get project metrics history",
			"Get CPU, memory, network, and block I/O history summed across a project's containers",
			"Metrics",
		),
		authz.PermProjectsRead, h.GetProjectMetrics)

	handlerutil.RegisterSecured(api,
		handlerutil.Operation(
			"get-project-metrics-breakdown",
			http.MethodGet,
			"/agents/{id}/metrics/projects",
			"Get project metrics breakdown",
			"Get CPU and memory usage broken down by project within the environment's host budget",
			"Metrics",
		),
		authz.PermProjectsList, h.GetProjectMetricsBreakdown)
}
