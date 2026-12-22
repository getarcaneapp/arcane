package provider

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

func RegisterRoutes(api huma.API, h *ProviderHandler) {
	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"listProviderPresets", http.MethodGet, "/variables/providers/presets",
		"List provider presets", "List the built-in provider definitions with their form metadata", "Variables",
	), authz.PermVariablesProvidersList, h.ListPresets)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"validateProviderDefinition", http.MethodPost, "/variables/providers/validate",
		"Validate a provider definition", "Parse and validate a custom provider definition YAML", "Variables",
	), authz.PermVariablesProvidersRead, h.ValidateDefinition)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"listProviders", http.MethodGet, "/variables/providers",
		"List providers", "List external secret providers (credentials are never returned)", "Variables",
	), authz.PermVariablesProvidersList, h.ListProviders)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"createProvider", http.MethodPost, "/variables/providers",
		"Create a provider", "Create a provider, fetch it, and re-sync variables", "Variables",
	), authz.PermVariablesProvidersCreate, h.CreateProvider)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"testProvider", http.MethodPost, "/variables/providers/test",
		"Test a provider", "Fetch a saved or unsaved provider and return only the key names", "Variables",
	), authz.PermVariablesProvidersRefresh, h.TestProvider)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"getProvider", http.MethodGet, "/variables/providers/{id}",
		"Get a provider", "Get one provider and its fetch status", "Variables",
	), authz.PermVariablesProvidersRead, h.GetProvider)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"updateProvider", http.MethodPatch, "/variables/providers/{id}",
		"Update a provider", "Update submitted fields of a provider; omitted credential keys are kept", "Variables",
	), authz.PermVariablesProvidersUpdate, h.UpdateProvider)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"deleteProvider", http.MethodDelete, "/variables/providers/{id}",
		"Delete a provider", "Delete a provider and re-sync variables", "Variables",
	), authz.PermVariablesProvidersDelete, h.DeleteProvider)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"refreshProvider", http.MethodPost, "/variables/providers/{id}/refresh",
		"Refresh a provider", "Fetch a provider now and re-sync variables", "Variables",
	), authz.PermVariablesProvidersRefresh, h.RefreshProvider)
}
