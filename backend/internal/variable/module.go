package variable

import (
	"cmp"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/config"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/internal/variable/children/provider"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

type (
	Module struct {
		service      *VariableService
		environments environmentInternal.RemoteProxy
	}
)

func New(service *VariableService, environments environmentInternal.RemoteProxy) *Module {
	return &Module{service: service, environments: environments}
}

func (m *Module) Service() *VariableService {
	if m == nil {
		return nil
	}
	return m.service
}

func (m *Module) RegisterRoutes(api huma.API, cfg *config.Config) {
	if cfg != nil && cfg.AgentEnabled {
		if m == nil {
			RegisterMaterializedVariables(api, nil, nil)
			return
		}
		RegisterMaterializedVariables(api, m.service, m.environments.ProxyJSONRequest)
		return
	}
	if m == nil {
		RegisterVariables(api, nil, nil)
		return
	}
	RegisterVariables(api, m.service, m.environments.ProxyJSONRequest)
}

func RegisterVariables(api huma.API, variableService *VariableService, proxyRemoteJSON handlerutil.RemoteJSONProxy) {
	h := &VariableHandler{variableService: variableService, proxyRemoteJSON: proxyRemoteJSON}

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"listVariables", http.MethodGet, "/variables",
		"List global variables", "List all global variables with their environment scope (secret values are redacted)", "Variables",
	), authz.PermVariablesList, h.ListVariables)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"createVariable", http.MethodPost, "/variables",
		"Create a global variable", "Create a global variable scoped to all or specific environments", "Variables",
	), authz.PermVariablesCreate, h.CreateVariable)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"updateVariable", http.MethodPatch, "/variables/{id}",
		"Update a global variable", "Update a global variable's key, value, secret flag, or environment scope", "Variables",
	), authz.PermVariablesUpdate, h.UpdateVariable)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"deleteVariable", http.MethodDelete, "/variables/{id}",
		"Delete a global variable", "Delete a global variable and re-sync affected environments", "Variables",
	), authz.PermVariablesDelete, h.DeleteVariable)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"syncVariables", http.MethodPost, "/variables/sync",
		"Sync global variables", "Push the effective global variable set to every environment now", "Variables",
	), authz.PermVariablesSync, h.SyncVariables)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"getVariableSyncStatus", http.MethodGet, "/variables/sync",
		"Get variable sync status", "Get the last global-variable sync result per environment", "Variables",
	), authz.PermVariablesRead, h.GetSyncStatus)

	provider.RegisterRoutes(api, provider.NewHandler(cmp.Or(variableService, &VariableService{}).providers, variableService.SyncAllBackground))
}

func RegisterMaterializedVariables(api huma.API, variableService *VariableService, proxyRemoteJSON handlerutil.RemoteJSONProxy) {
	h := &VariableHandler{variableService: variableService, proxyRemoteJSON: proxyRemoteJSON}

	huma.Register(api, middleware.RequireSudo(api, huma.Operation{
		OperationID: "getGlobalVariables",
		Method:      "GET",
		Path:        "/agents/{id}/templates/variables",
		Summary:     "Get materialized variables",
		Description: "Get the materialized variable set for an environment. Managed via /variables on the manager.",
		Tags:        []string{"Variables"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}), h.GetMaterializedVariables)

	huma.Register(api, middleware.RequireSudo(api, huma.Operation{
		OperationID: "updateGlobalVariables",
		Method:      "PUT",
		Path:        "/agents/{id}/templates/variables",
		Summary:     "Update materialized variables",
		Description: "Replace the materialized variable set for an environment. Managed via /variables on the manager.",
		Tags:        []string{"Variables"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}), h.UpdateMaterializedVariables)
}
