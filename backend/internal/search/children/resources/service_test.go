package resources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

func TestSearchRegression(t *testing.T) {
	t.Parallel()

	e := echo.New()
	api := humaecho.NewWithGroup(e, e.Group("/api"), huma.DefaultConfig("test", "1"))

	type envIn struct {
		ID string `path:"id"`
	}
	type pageOut struct {
		Body map[string]any
	}

	huma.Register(api, huma.Operation{OperationID: "stacks", Method: http.MethodGet, Path: "/agents/{id}/swarm/stacks"}, func(_ context.Context, _ *envIn) (*pageOut, error) {
		return &pageOut{Body: map[string]any{
			"data": []map[string]any{
				{"id": "web", "name": "web", "environmentId": "env-a"},
				{"id": "web", "name": "web", "environmentId": "env-b"},
			},
			"failedEnvironments": []map[string]any{
				{"environment": map[string]string{"id": "env-c", "name": "env-c"}, "message": common.ErrSwarmNotEnabled.Error()},
			},
		}}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "builds", Method: http.MethodGet, Path: "/agents/{id}/images/builds"}, func(_ context.Context, _ *envIn) (*pageOut, error) {
		return &pageOut{Body: map[string]any{
			"data": []map[string]any{
				{"id": "b1", "tags": []string{"app:latest"}, "status": "success", "environmentId": "0"},
			},
		}}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "projects", Method: http.MethodGet, Path: "/agents/{id}/projects"}, func(_ context.Context, i *envIn) (*pageOut, error) {
		return &pageOut{Body: map[string]any{
			"data": []map[string]any{
				{"id": "p-" + i.ID, "name": "proj-" + i.ID, "status": "running", "environmentId": i.ID},
			},
		}}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "containers", Method: http.MethodGet, Path: "/agents/{id}/containers"}, func(_ context.Context, i *envIn) (*pageOut, error) {
		return &pageOut{Body: map[string]any{
			"data": []map[string]any{
				{"id": "c-" + i.ID, "names": []string{"ctr-" + i.ID}, "state": "running", "environmentId": i.ID},
			},
		}}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "podman-secrets", Method: http.MethodGet, Path: "/agents/{id}/podman/secrets"}, func(_ context.Context, i *envIn) (*pageOut, error) {
		if strings.Contains(i.ID, ",") {
			return &pageOut{Body: map[string]any{
				"data": []map[string]any{},
				"failedEnvironments": []map[string]any{
					{"environment": map[string]string{"id": "env-a", "name": "env-a"}, "message": "Failed to list Podman secrets: " + common.ErrPodmanNotDetected.Error()},
					{"environment": map[string]string{"id": "env-b", "name": "env-b"}, "message": "Failed to list Podman secrets: permission denied"},
				},
			}}, nil
		}
		return nil, huma.Error500InternalServerError("Failed to list Podman secrets: permission denied")
	})

	req := httptest.NewRequest(http.MethodGet, "/api/search?query=web", http.NoBody)
	scope := &httpx.EnvironmentScope{Handler: e, Request: req}

	ps := authz.NewPermissionSet()
	ps.AddEnv("env-a", authz.PermSwarmStacksList, authz.PermProjectsList, authz.PermPodmanSecretsList)
	ps.AddEnv("env-b", authz.PermSwarmStacksList, authz.PermImagesList, authz.PermContainersList, authz.PermPodmanSecretsList)
	ps.AddEnv("env-c", authz.PermSwarmStacksList)

	// 1. Separate clusters with same stack name are both kept; unsupported-runtime failure is dropped while real Podman error is kept.
	results, failures := Search(t.Context(), Request{
		Scope:           scope,
		Permissions:     ps,
		Query:           "web",
		Environments:    []string{"env-a", "env-b", "env-c"},
		Types:           []string{"swarm-stack", "podman-secret"},
		Limit:           8,
		MaxEnvironments: 10,
	})
	require.Len(t, results, 2)
	assert.Equal(t, []string{"env-a", "env-b"}, []string{results[0].EnvironmentID, results[1].EnvironmentID})
	require.Len(t, failures, 1)
	assert.Equal(t, "env-b", failures[0].Environment.ID)
	assert.Contains(t, failures[0].Message, "permission denied")

	// 2. Single remote agent build overrides local "0" environmentId with the requested agent ID.
	results, failures = Search(t.Context(), Request{
		Scope:           scope,
		Permissions:     ps,
		Query:           "app",
		Environments:    []string{"env-a", "env-b"},
		Types:           []string{"image-build"},
		Limit:           8,
		MaxEnvironments: 10,
	})
	require.Empty(t, failures)
	require.Len(t, results, 1)
	assert.Equal(t, "env-b", results[0].EnvironmentID)

	// 3. MaxEnvironments applies after per-resource permission filtering (limit=1 finds project in env-a and container in env-b).
	results, failures = Search(t.Context(), Request{
		Scope:           scope,
		Permissions:     ps,
		Query:           "e",
		Environments:    []string{"env-a", "env-b"},
		Types:           []string{"project", "container"},
		Limit:           8,
		MaxEnvironments: 1,
	})
	require.Empty(t, failures)
	assert.ElementsMatch(t, []types.ResourceSearchResult{
		{Type: "container", ID: "c-env-b", Name: "ctr-env-b", Detail: "running", EnvironmentID: "env-b"},
		{Type: "project", ID: "p-env-a", Name: "proj-env-a", Detail: "running", EnvironmentID: "env-a"},
	}, results)
}
