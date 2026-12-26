package api

import (
	"bytes"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"

	humav2 "github.com/danielgtaylor/huma/v2"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/config"
	healthInternal "getarcane.dev/arcane/v3/internal/health"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

func TestSetupAPIForSpecUsesV2JSONFormats(t *testing.T) {
	type response struct {
		Items []string `json:"items"`
		Count int      `json:"count,omitempty"`
	}

	api := SetupAPIForSpec()
	for _, contentType := range []string{"application/json", "application/problem+json"} {
		t.Run(contentType, func(t *testing.T) {
			var body bytes.Buffer
			{
				err := api.Marshal(&body, contentType, response{})
				require.NoError(t, err,
					"marshal %s: %v", contentType, err)
			}
			{

				got, want := body.String(), `{"items":[],"count":0}`
				require.Equal(t, want, got,
					"marshal %s = %s, want %s", contentType, got, want)
			}
		})
	}
}

func TestSetupAPIForSpec_TemplateReadRoutesProtected(t *testing.T) {
	api := SetupAPIForSpec()

	expectedSecurity := []map[string][]string{
		{"BearerAuth": {}},
		{"ApiKeyAuth": {}},
	}

	testCases := []struct {
		path string
	}{
		{path: "/templates"},
		{path: "/templates/all"},
		{path: "/templates/{id}"},
		{path: "/templates/{id}/content"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.path, func(t *testing.T) {
			pathItem := api.OpenAPI().Paths[testCase.path]

			require.False(t, pathItem == nil || pathItem.Get == nil,
				"expected GET %s to be registered", testCase.path)

			require.Nil(t, pathItem.Get.Security,
				"expected GET %s to inherit API security, got explicit security %v", testCase.path, pathItem.Get.Security)

			require.True(t, reflect.DeepEqual(api.OpenAPI().Security, expectedSecurity),
				"expected API security %v, got %v", expectedSecurity, api.OpenAPI().Security)
		})
	}
}

func TestSetupAPIForSpec_HiddenOperationsKeepAccess(t *testing.T) {
	api := SetupAPIForSpec()
	access := map[string]authz.PermissionExportEndpoint{}
	for _, endpoint := range authz.BuildPermissionExport(api, nil).Endpoints {
		access[endpoint.Method+" "+endpoint.Path] = endpoint
	}

	for key, want := range map[string]string{
		"POST /events":                         authz.EndpointAccessAgentToken,
		"POST /tunnel/mtls/enroll":             authz.EndpointAccessAgentToken,
		"POST /webhooks/trigger/{token}":       authz.EndpointAccessWebhookToken,
		"POST /auth/federated/token":           authz.EndpointAccessSubjectToken,
		"POST /telemetry/{signal}":             authz.EndpointAccessPublic,
		"GET /docs":                            authz.EndpointAccessPublic,
		"GET /docs/scalar.js":                  authz.EndpointAccessPublic,
		"GET /agents/{id}/debug/pprof/{name}":  authz.EndpointAccessPermission,
		"POST /agents/{id}/debug/pprof/symbol": authz.EndpointAccessPermission,
	} {
		require.Equal(t, want, access[key].Access, key)
	}
	require.Equal(t, authz.PermDiagnosticsProfile, access["GET /agents/{id}/debug/pprof/{name}"].Permission)
	require.Equal(t, authz.PermDiagnosticsProfile, access["POST /agents/{id}/debug/pprof/symbol"].Permission)
	require.Nil(t, api.OpenAPI().Paths["/docs"])
	require.Nil(t, api.OpenAPI().Paths["/webhooks/trigger/{token}"])
}

func TestVariableMaterializationRoutesAreAgentOnly(t *testing.T) {
	managerAPI := SetupAPIForSpec()
	require.NotNil(t, managerAPI.OpenAPI().Paths["/variables"])
	require.Nil(t, managerAPI.OpenAPI().Paths["/agents/{id}/templates/variables"])

	managerMatcher := authz.NewPermissionMatcher()
	managerMatcher.CollectFromHumaAPI(managerAPI)
	_, found := managerMatcher.Lookup("GET", "/templates/variables", nil).Get()
	require.False(t, found)
	_, found = managerMatcher.Lookup("PUT", "/templates/variables", nil).Get()
	require.False(t, found)

	router := echo.New()
	agentAPI := SetupAPI(SetupParams{
		Echo:       router,
		Group:      router.Group("/api"),
		AppContext: handlerutil.NewActivityAppContext(t.Context()),
		Config:     &config.Config{AgentEnabled: true},
		Deps:       HandlerDeps{Health: healthInternal.New(&healthInternal.Service{})},
	})
	require.Nil(t, agentAPI.OpenAPI().Paths["/variables"])
	materialized := agentAPI.OpenAPI().Paths["/agents/{id}/templates/variables"]
	require.NotNil(t, materialized)
	require.NotNil(t, materialized.Get)
	require.NotNil(t, materialized.Put)
}

func TestEnvScopedOperationsDeclarePermission(t *testing.T) {
	api := SetupAPIForSpec()
	oapi := api.OpenAPI()

	require.False(t, oapi == nil || oapi.Paths == nil,
		"expected an OpenAPI document with paths")

	var missing []string
	for path, item := range oapi.Paths {
		if !strings.HasPrefix(path, "/agents/{id}/") {
			continue
		}
		// Upload-session routes derive their permission from the {kind} segment at request time.
		if strings.HasPrefix(path, "/agents/{id}/uploads/{kind}") {
			continue
		}
		operations := map[string]*humav2.Operation{
			http.MethodGet:     item.Get,
			http.MethodPost:    item.Post,
			http.MethodPut:     item.Put,
			http.MethodDelete:  item.Delete,
			http.MethodPatch:   item.Patch,
			http.MethodHead:    item.Head,
			http.MethodOptions: item.Options,
		}
		for method, op := range operations {
			if op == nil {
				continue
			}
			if op.Security != nil && len(op.Security) == 0 {
				continue
			}
			if _, isAction := op.Metadata[authz.MetaActionPermissions].(map[string]string); isAction {
				continue
			}
			permission, ok := op.Metadata[authz.MetaRequiredPermission].(string)
			if !ok || permission == "" {
				missing = append(missing, method+" "+path)
			}
		}
	}

	if len(missing) > 0 {
		sort.Strings(missing)
		assert.Failf(t, "unexpected failure", "%d env-scoped operation(s) missing required-permission metadata; register them with middleware.RegisterWithPermission:\n  %s",
			len(missing), strings.Join(missing, "\n  "))
	}
}
