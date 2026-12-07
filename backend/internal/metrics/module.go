package metrics

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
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

func (m *Module) Service() *MetricsService {
	if m == nil {
		return nil
	}
	return m.service
}

func (m *Module) RegisterRoutes(api huma.API) {
	h := &MetricsHandler{service: m.Service()}

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-host-metrics",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/metrics/host",
		Summary:     "Get host metrics history",
		Description: "Get CPU, memory, disk, load average, and network history for the environment's host",
		Tags:        []string{"Metrics"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermSystemRead, h.GetHostMetrics)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-container-metrics",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/containers/{containerId}/metrics",
		Summary:     "Get container metrics history",
		Description: "Get CPU, memory, network, and block I/O history for a container",
		Tags:        []string{"Metrics"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermContainersRead, h.GetContainerMetrics)

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-project-metrics",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/projects/{projectId}/metrics",
		Summary:     "Get project metrics history",
		Description: "Get CPU, memory, network, and block I/O history summed across a project's containers",
		Tags:        []string{"Metrics"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermProjectsRead, h.GetProjectMetrics)
}
