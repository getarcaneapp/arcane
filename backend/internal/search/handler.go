package search

import (
	"context"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/internal/search/children/resources"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	SearchInput struct {
		Query        string   `query:"query" required:"true" minLength:"1" maxLength:"200" doc:"Text to search for"`
		Environments []string `query:"environments" doc:"Environments to search; manager-wide resources are searched either way"`
		Types        []string `query:"types" doc:"Resource types to search; all when empty"`
		Limit        int      `query:"limit" default:"8" minimum:"1" maximum:"50" doc:"Maximum results per resource type"`
	}

	dispatchScopeKey struct{}

	handler struct {
		envLimit func(context.Context) int
	}
)

// withDispatchScope keeps the caller's request, which the search replays against each list route.
func withDispatchScope(ctx huma.Context, next func(huma.Context)) {
	c := humaecho.Unwrap(ctx)
	next(huma.WithValue(ctx, dispatchScopeKey{}, &httpx.EnvironmentScope{
		Handler: c.Echo(),
		Request: c.Request().Clone(c.Request().Context()),
	}))
}

func (h *handler) searchResources(ctx context.Context, input *SearchInput) (*handlerutil.Out[[]types.ResourceSearchResult], error) {
	scope, ok := ctx.Value(dispatchScopeKey{}).(*httpx.EnvironmentScope)
	if !ok {
		return nil, huma.Error500InternalServerError("Failed to search resources: request cannot be replayed")
	}
	permissions, _ := middleware.PermissionsFromContext(ctx)
	// An empty query parameter decodes as one empty value.
	blank := func(value string) bool { return value == "" }
	results, failures := resources.Search(ctx, resources.Request{
		Scope:           scope,
		Permissions:     permissions,
		Query:           strings.TrimSpace(input.Query),
		Environments:    slices.DeleteFunc(kit.Unique(input.Environments), blank),
		Types:           slices.DeleteFunc(slices.Clone(input.Types), blank),
		Limit:           input.Limit,
		MaxEnvironments: h.envLimit(ctx),
	})
	return &handlerutil.Out[[]types.ResourceSearchResult]{
		Body: types.ApiResponse[[]types.ResourceSearchResult]{
			Success:            true,
			Data:               results,
			FailedEnvironments: failures,
		},
	}, nil
}
