package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/go-openapi/testify/v2/require"
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
)

func TestRequirePermission_RejectsCallerMissingPermission(t *testing.T) {
	router := echo.New()
	api := humaecho.NewWithGroup(router, router.Group("/api"), huma.DefaultConfig("test", "1.0.0"))

	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		ps := authz.NewPermissionSet()
		ps.AddEnv("env-1", authz.PermContainersList)
		next(huma.WithContext(ctx, context.WithValue(ctx.Context(), ContextKeyUserPermissions, ps)))
	})

	huma.Register(api, huma.Operation{
		OperationID: "guarded-start",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/containers/{cid}/start",
		Middlewares: RequirePermission(api, authz.PermContainersStart),
	}, func(_ context.Context, _ *struct {
		ID  string `path:"id"`
		CID string `path:"cid"`
	},
	) (*struct{}, error) {
		require.FailNow(t, "handler must not run when permission is missing")
		return nil, nil
	})

	req := httptest.NewRequest(http.MethodPost, "/api/agents/env-1/containers/c/start", http.NoBody)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Contains(t, rec.Body.String(), "permission denied: containers:start")
}

func TestRequirePermission_AllowsCallerWithPermissionOnEnv(t *testing.T) {
	router := echo.New()
	api := humaecho.NewWithGroup(router, router.Group("/api"), huma.DefaultConfig("test", "1.0.0"))

	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		ps := authz.NewPermissionSet()
		ps.AddEnv("env-1", authz.PermContainersStart)
		next(huma.WithContext(ctx, context.WithValue(ctx.Context(), ContextKeyUserPermissions, ps)))
	})

	type out struct {
		Body struct {
			Success bool `json:"success"`
		}
	}
	handlerRan := false
	huma.Register(api, huma.Operation{
		OperationID: "guarded-start-allow",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/containers/{cid}/start",
		Middlewares: RequirePermission(api, authz.PermContainersStart),
	}, func(_ context.Context, _ *struct {
		ID  string `path:"id"`
		CID string `path:"cid"`
	},
	) (*out, error) {
		handlerRan = true
		return &out{Body: struct {
			Success bool `json:"success"`
		}{Success: true}}, nil
	})

	req := httptest.NewRequest(http.MethodPost, "/api/agents/env-1/containers/c/start", http.NoBody)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.True(t, handlerRan)
}

func TestRequirePermission_EnvScopedDoesNotLeakAcrossEnvs(t *testing.T) {
	router := echo.New()
	api := humaecho.NewWithGroup(router, router.Group("/api"), huma.DefaultConfig("test", "1.0.0"))

	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		ps := authz.NewPermissionSet()
		// Permission scoped to env-1; request will target env-2.
		ps.AddEnv("env-1", authz.PermContainersStart)
		next(huma.WithContext(ctx, context.WithValue(ctx.Context(), ContextKeyUserPermissions, ps)))
	})

	huma.Register(api, huma.Operation{
		OperationID: "guarded-start-other-env",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/containers/{cid}/start",
		Middlewares: RequirePermission(api, authz.PermContainersStart),
	}, func(_ context.Context, _ *struct {
		ID  string `path:"id"`
		CID string `path:"cid"`
	},
	) (*struct{}, error) {
		require.FailNow(t, "handler must not run when permission is scoped to a different env")
		return nil, nil
	})

	req := httptest.NewRequest(http.MethodPost, "/api/agents/env-2/containers/c/start", http.NoBody)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestRequirePermissionEnvironmentGrantCannotManageGlobalNotifications(t *testing.T) {
	router := echo.New()
	api := humaecho.NewWithGroup(router, router.Group("/api"), huma.DefaultConfig("test", "1.0.0"))

	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		ps := authz.NewPermissionSet()
		ps.AddEnv("env-1", authz.PermNotificationsUpdate)
		next(huma.WithContext(ctx, context.WithValue(ctx.Context(), ContextKeyUserPermissions, ps)))
	})

	huma.Register(api, huma.Operation{
		OperationID: "guarded-global-notifications",
		Method:      http.MethodPost,
		Path:        "/notifications/settings",
		Middlewares: RequirePermission(api, authz.PermNotificationsUpdate),
	}, func(_ context.Context, _ *struct{}) (*struct{}, error) {
		require.FailNow(t, "handler must not run for an environment-scoped grant on global notification settings")
		return nil, nil
	})

	req := httptest.NewRequest(http.MethodPost, "/api/notifications/settings", http.NoBody)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestRequirePermission_SudoCallerAllowed(t *testing.T) {
	router := echo.New()
	api := humaecho.NewWithGroup(router, router.Group("/api"), huma.DefaultConfig("test", "1.0.0"))

	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		next(huma.WithContext(ctx, context.WithValue(ctx.Context(), ContextKeyUserPermissions, authz.SudoPermissionSet())))
	})

	handlerRan := false
	huma.Register(api, huma.Operation{
		OperationID: "guarded-sudo",
		Method:      http.MethodDelete,
		Path:        "/users/{userId}",
		Middlewares: RequirePermission(api, authz.PermUsersDelete),
	}, func(_ context.Context, _ *struct {
		UserID string `path:"userId"`
	},
	) (*struct{}, error) {
		handlerRan = true
		return &struct{}{}, nil
	})

	req := httptest.NewRequest(http.MethodDelete, "/api/users/u-1", http.NoBody)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusNoContent, rec.Code)
	require.True(t, handlerRan)
}

func TestRequireSudoRejectsHumanAdminAndAllowsAgent(t *testing.T) {
	tests := []struct {
		permission *authz.PermissionSet
		name       string
		wantStatus int
		wantRan    bool
	}{
		{name: "human admin", permission: func() *authz.PermissionSet {
			ps := authz.NewPermissionSet()
			ps.AddGlobal(authz.AllPermissions()...)
			return ps
		}(), wantStatus: http.StatusForbidden},
		{name: "agent sudo", permission: authz.SudoPermissionSet(), wantStatus: http.StatusNoContent, wantRan: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := echo.New()
			api := humaecho.NewWithGroup(router, router.Group("/api"), huma.DefaultConfig("test", "1.0.0"))
			api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
				next(huma.WithContext(ctx, context.WithValue(ctx.Context(), ContextKeyUserPermissions, tt.permission)))
			})

			handlerRan := false
			op := RequireSudo(api, huma.Operation{
				OperationID: "materialized-variables-" + tt.name,
				Method:      http.MethodGet,
				Path:        "/agents/{id}/templates/variables",
			})
			require.Equal(t, true, op.Metadata[authz.MetaRequireSudo])
			huma.Register(api, op, func(_ context.Context, _ *struct {
				ID string `path:"id"`
			},
			) (*struct{}, error) {
				handlerRan = true
				return &struct{}{}, nil
			})

			req := httptest.NewRequest(http.MethodGet, "/api/agents/0/templates/variables", http.NoBody)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, tt.wantStatus, rec.Code)
			require.Equal(t, tt.wantRan, handlerRan)
		})
	}
}

func TestRequirePermissionAllowsScopeWhenAnyEnvironmentAllows(t *testing.T) {
	tests := []struct {
		name    string
		method  string
		ids     []string
		allowed bool
	}{
		{name: "one permitted environment", method: http.MethodGet, ids: []string{"env-2", "env-1"}, allowed: true},
		{name: "no permitted environment", method: http.MethodGet, ids: []string{"env-2", "env-3"}, allowed: false},
		{name: "action with every environment permitted", method: http.MethodPost, ids: []string{"env-1"}, allowed: true},
		{name: "action with one denied environment", method: http.MethodPost, ids: []string{"env-2", "env-1"}, allowed: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handled := false
			router := echo.New()
			api := humaecho.NewWithGroup(router, router.Group("/api"), huma.DefaultConfig("test", "1.0.0"))
			api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
				ps := authz.NewPermissionSet()
				ps.AddEnv("env-1", authz.PermContainersList)
				scoped := httpx.WithEnvironmentScope(context.WithValue(ctx.Context(), ContextKeyUserPermissions, ps), &httpx.EnvironmentScope{IDs: tt.ids})
				next(huma.WithContext(ctx, scoped))
			})
			huma.Register(api, huma.Operation{
				OperationID: "scoped-list",
				Method:      tt.method,
				Path:        "/agents/{id}/containers",
				Middlewares: RequirePermission(api, authz.PermContainersList),
			}, func(_ context.Context, _ *struct {
				ID string `path:"id"`
			},
			) (*struct{}, error) {
				handled = true
				return &struct{}{}, nil
			})

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(tt.method, "/api/agents/"+strings.Join(tt.ids, ",")+"/containers", http.NoBody))

			require.Equal(t, tt.allowed, handled)
			if tt.allowed {
				require.Less(t, rec.Code, http.StatusMultipleChoices)
				return
			}
			require.Equal(t, http.StatusForbidden, rec.Code)
		})
	}
}

func TestRequireActionPermission(t *testing.T) {
	router := echo.New()
	api := humaecho.NewWithGroup(router, router.Group("/api"), huma.DefaultConfig("test", "1.0.0"))

	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		ps := authz.NewPermissionSet()
		ps.AddEnv("env-1", authz.PermContainersStart)
		next(huma.WithContext(ctx, context.WithValue(ctx.Context(), ContextKeyUserPermissions, ps)))
	})

	handlerRan := false
	RegisterWithActionPermissions(api, huma.Operation{
		OperationID: "container-action",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/containers/{cid}",
	}, "action", map[string]string{
		"start": authz.PermContainersStart,
		"kill":  authz.PermContainersKill,
	}, func(_ context.Context, _ *struct {
		ID     string `path:"id"`
		CID    string `path:"cid"`
		Action string `query:"action"`
	},
	) (*struct{}, error) {
		handlerRan = true
		return &struct{}{}, nil
	})

	tests := []struct {
		name       string
		query      string
		wantStatus int
		wantRan    bool
	}{
		{name: "allowed", query: "?action=start", wantStatus: http.StatusNoContent, wantRan: true},
		{name: "denied", query: "?action=kill", wantStatus: http.StatusForbidden},
		{name: "unknown", query: "?action=explode", wantStatus: http.StatusBadRequest},
		{name: "missing", query: "", wantStatus: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handlerRan = false
			req := httptest.NewRequest(http.MethodPost, "/api/agents/env-1/containers/c"+tt.query, http.NoBody)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, tt.wantStatus, rec.Code)
			require.Equal(t, tt.wantRan, handlerRan)
		})
	}

	op := api.OpenAPI().Paths["/agents/{id}/containers/{cid}"].Post
	require.Equal(t, "action", op.Metadata[authz.MetaActionParam])
	require.NotContains(t, op.Metadata, authz.MetaRequiredPermission)
}

func TestRegisterEchoRoutesEnforcesDeclaredPermission(t *testing.T) {
	router := echo.New()
	ps := authz.NewPermissionSet()
	ps.AddEnv("env-1", authz.PermContainersLogs)
	RegisterEchoRoutes(router.Group("/api"), []EchoRoute{
		{
			Method:     http.MethodGet,
			Path:       "/agents/:id/ws/containers/:containerId/logs",
			Permission: authz.PermContainersLogs,
			Handler: func(c *echo.Context) error {
				return c.NoContent(http.StatusNoContent)
			},
		},
		{
			Method:     http.MethodGet,
			Path:       "/diagnostics/stream",
			Permission: authz.PermDiagnosticsRead,
			Handler: func(c *echo.Context) error {
				return c.NoContent(http.StatusNoContent)
			},
		},
		{
			Method: http.MethodGet,
			Path:   "/docs",
			Access: authz.EndpointAccessPublic,
			Handler: func(c *echo.Context) error {
				return c.NoContent(http.StatusNoContent)
			},
		},
	}, func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			c.Set(string(ContextKeyUserPermissions), ps)
			return next(c)
		}
	})

	for path, want := range map[string]int{
		"/api/agents/env-1/ws/containers/c/logs": http.StatusNoContent,
		"/api/agents/env-2/ws/containers/c/logs": http.StatusForbidden,
		"/api/diagnostics/stream":                http.StatusForbidden,
		"/api/docs":                              http.StatusNoContent,
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		require.Equal(t, want, rec.Code, path)
	}
}
