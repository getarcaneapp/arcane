package source

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

func RegisterRoutes(api huma.API, h *SecretSourceHandler) {
	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"listSecretSourcePresets", http.MethodGet, "/variables/source-presets",
		"List secret source presets", "List the built-in secret source definitions with their form metadata", "Variables",
	), authz.PermVariablesSourcesList, h.ListPresets)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"validateSecretSourceDefinition", http.MethodPost, "/variables/source-presets/validate",
		"Validate a secret source definition", "Parse and validate a custom secret source definition YAML", "Variables",
	), authz.PermVariablesSourcesRead, h.ValidateDefinition)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"listSecretSources", http.MethodGet, "/variables/sources",
		"List secret sources", "List external secret sources (credentials are never returned)", "Variables",
	), authz.PermVariablesSourcesList, h.ListSecretSources)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"createSecretSource", http.MethodPost, "/variables/sources",
		"Create a secret source", "Create an external secret source, fetch it, and re-sync variables", "Variables",
	), authz.PermVariablesSourcesCreate, h.CreateSecretSource)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"testSecretSource", http.MethodPost, "/variables/sources/test",
		"Test a secret source", "Fetch a saved or unsaved secret source and return only the key names", "Variables",
	), authz.PermVariablesSourcesRefresh, h.TestSecretSource)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"getSecretSource", http.MethodGet, "/variables/sources/{id}",
		"Get a secret source", "Get one external secret source and its fetch status", "Variables",
	), authz.PermVariablesSourcesRead, h.GetSecretSource)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"updateSecretSource", http.MethodPatch, "/variables/sources/{id}",
		"Update a secret source", "Update submitted fields of a secret source; omitted credential keys are kept", "Variables",
	), authz.PermVariablesSourcesUpdate, h.UpdateSecretSource)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"deleteSecretSource", http.MethodDelete, "/variables/sources/{id}",
		"Delete a secret source", "Delete a secret source and re-sync variables", "Variables",
	), authz.PermVariablesSourcesDelete, h.DeleteSecretSource)

	handlerutil.RegisterSecured(api, handlerutil.Operation(
		"refreshSecretSource", http.MethodPost, "/variables/sources/{id}/refresh",
		"Refresh a secret source", "Fetch a secret source now and re-sync variables", "Variables",
	), authz.PermVariablesSourcesRefresh, h.RefreshSecretSource)
}
