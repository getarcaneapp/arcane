package search

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

func RegisterRoutes(api huma.API, envLimit func(context.Context) int) {
	h := &handler{envLimit: envLimit}
	huma.Register(api, huma.Operation{
		OperationID: "search-resources",
		Method:      http.MethodGet,
		Path:        "/search",
		Summary:     "Search resources",
		Description: "Search every resource type the caller may list, across the given environments, in one request",
		Tags:        []string{"Search"},
		Security:    handlerutil.DefaultOperationSecurity(),
		Middlewares: huma.Middlewares{withDispatchScope},
	}, h.searchResources)
}
