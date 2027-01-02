package failover

import (
	"context"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
)

type ListInput struct {
	EnvironmentID string `path:"id" doc:"Agent ID"`
}

func RegisterRoutes(api huma.API, service *Service) {
	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "list-failover-workloads",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/failover",
		Summary:     "List failover workloads",
		Description: "List the agent's projects and standalone containers, and whether another agent can start them without losing data",
		Tags:        []string{"Environments"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermEnvironmentsRead, func(ctx context.Context, input *ListInput) (*handlerutil.Out[[]types.FailoverWorkload], error) {
		workloads, err := service.List(ctx, input.EnvironmentID)
		if err != nil {
			return nil, handlerutil.APIError(err)
		}
		permissions, _ := middleware.PermissionsFromContext(ctx)
		workloads = slices.DeleteFunc(workloads, func(workload types.FailoverWorkload) bool {
			return !permissions.Allows(kit.Ternary(workload.Kind == kindProject, authz.PermProjectsList, authz.PermContainersList), input.EnvironmentID)
		})
		for index, workload := range workloads {
			if !permissions.Allows(authz.PermEnvironmentsRead, workload.TargetEnvironmentID) {
				workloads[index].TargetEnvironmentID, workloads[index].TargetEnvironmentName = "", ""
			}
			if (workload.Status == statusFailed || workload.Reason == reasonFailed) && !permissions.IsGlobalAdmin() {
				workloads[index].Detail = ""
			}
		}
		return handlerutil.OK(workloads), nil
	})
}
