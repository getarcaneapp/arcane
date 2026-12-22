package scim

import (
	"cmp"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

type (
	Module struct {
		service *ScimService
	}
)

const basePath = "/scim/v2"

func New(service *ScimService) *Module {
	return &Module{service: service}
}

func (m *Module) RegisterRoutes(api huma.API) {
	h := &ScimHandler{
		service: kit.FromPtr(m).service,
		allow:   middleware.NewPerIPRateLimiter(600, 100),
	}

	// SCIM routes skip session and API key auth; only the SCIM bearer token is accepted.
	protocol := func(operationID, method, path, summary string, status int) huma.Operation {
		return huma.Operation{
			OperationID:   operationID,
			Method:        method,
			Path:          basePath + path,
			Summary:       cmp.Or(summary, "Unsupported SCIM endpoint"),
			Hidden:        summary == "",
			Tags:          []string{"SCIM"},
			DefaultStatus: status,
			Security:      []map[string][]string{},
			Metadata:      map[string]any{authz.MetaAccess: authz.EndpointAccessScimToken},
			Middlewares:   huma.Middlewares{h.authenticate},
		}
	}

	huma.Register(api, protocol("scim-get-service-provider-config", http.MethodGet, "/ServiceProviderConfig", "Get SCIM service provider config", http.StatusOK), h.GetServiceProviderConfig)
	huma.Register(api, protocol("scim-list-resource-types", http.MethodGet, "/ResourceTypes", "List SCIM resource types", http.StatusOK), h.ListResourceTypes)
	huma.Register(api, protocol("scim-get-resource-type", http.MethodGet, "/ResourceTypes/{id}", "Get a SCIM resource type", http.StatusOK), h.GetResourceType)
	huma.Register(api, protocol("scim-list-schemas", http.MethodGet, "/Schemas", "List SCIM schemas", http.StatusOK), h.ListSchemas)
	huma.Register(api, protocol("scim-get-schema", http.MethodGet, "/Schemas/{id}", "Get a SCIM schema", http.StatusOK), h.GetSchema)
	huma.Register(api, protocol("scim-list-users", http.MethodGet, "/Users", "List SCIM users", http.StatusOK), h.ListUsers)
	huma.Register(api, protocol("scim-search-users", http.MethodPost, "/Users/.search", "Search SCIM users", http.StatusOK), h.SearchUsers)
	huma.Register(api, protocol("scim-search", http.MethodPost, "/.search", "Search all SCIM resources", http.StatusOK), h.Search)
	huma.Register(api, protocol("scim-create-user", http.MethodPost, "/Users", "Create a SCIM user", http.StatusCreated), h.CreateUser)
	huma.Register(api, protocol("scim-get-user", http.MethodGet, "/Users/{id}", "Get a SCIM user", http.StatusOK), h.GetUser)
	huma.Register(api, protocol("scim-replace-user", http.MethodPut, "/Users/{id}", "Replace a SCIM user", http.StatusOK), h.ReplaceUser)
	huma.Register(api, protocol("scim-patch-user", http.MethodPatch, "/Users/{id}", "Patch a SCIM user", http.StatusOK), h.PatchUser)
	huma.Register(api, protocol("scim-delete-user", http.MethodDelete, "/Users/{id}", "Delete a SCIM user", http.StatusNoContent), h.DeleteUser)
	huma.Register(api, protocol("scim-list-groups", http.MethodGet, "/Groups", "List SCIM groups", http.StatusOK), h.ListGroups)
	huma.Register(api, protocol("scim-create-group", http.MethodPost, "/Groups", "Create a SCIM group", http.StatusCreated), h.CreateGroup)
	huma.Register(api, protocol("scim-get-group", http.MethodGet, "/Groups/{id}", "Get a SCIM group", http.StatusOK), h.GetGroup)
	huma.Register(api, protocol("scim-replace-group", http.MethodPut, "/Groups/{id}", "Replace a SCIM group", http.StatusOK), h.ReplaceGroup)
	huma.Register(api, protocol("scim-patch-group", http.MethodPatch, "/Groups/{id}", "Patch a SCIM group", http.StatusOK), h.PatchGroup)
	huma.Register(api, protocol("scim-delete-group", http.MethodDelete, "/Groups/{id}", "Delete a SCIM group", http.StatusNoContent), h.DeleteGroup)

	// Unsupported features answer with SCIM errors instead of the router's generic 404.
	huma.Register(api, protocol("scim-bulk", http.MethodPost, "/Bulk", "", http.StatusOK), notImplemented("bulk operations are not supported; see /ServiceProviderConfig"))
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		huma.Register(api, protocol("scim-me-"+method, method, "/Me", "", http.StatusOK), notImplemented("the /Me endpoint is not supported"))
	}

	middleware.RegisterWithPermission(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID: "get-scim-config",
		Method:      http.MethodGet,
		Path:        "/scim/config",
		Summary:     "Get SCIM provisioning config",
		Description: "Get the SCIM base URL and the current SCIM token metadata. Requires a global admin",
		Tags:        []string{"Settings"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}), authz.PermSettingsRead, h.GetConfig)

	// Session-only like personal API keys, so a stolen API key cannot mint the IdP credential.
	middleware.RegisterWithPermission(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID: "rotate-scim-token",
		Method:      http.MethodPost,
		Path:        "/scim/token",
		Summary:     "Generate or rotate the SCIM token",
		Description: "Revoke the current SCIM bearer token and return a new one. The token is only shown once. Requires a global admin",
		Tags:        []string{"Settings"},
		Security:    []map[string][]string{{"BearerAuth": {}}},
	}), authz.PermSettingsUpdate, h.RotateToken)

	middleware.RegisterWithPermission(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID: "revoke-scim-token",
		Method:      http.MethodDelete,
		Path:        "/scim/token",
		Summary:     "Revoke the SCIM token",
		Description: "Revoke the SCIM bearer token so the identity provider can no longer provision users. Requires a global admin",
		Tags:        []string{"Settings"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}), authz.PermSettingsUpdate, h.RevokeToken)
}
