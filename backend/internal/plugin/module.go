package plugin

import (
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3/plugin"
)

func (s *Service) RegisterRoutes(api *authz.OperationRecorder, cfg *config.Config) {
	if s != nil {
		s.api = api
		api.OpenAPI().OnAddOperation = append(api.OpenAPI().OnAddOperation, s.registerActionHooks)
	}
	h := &handler{service: s}
	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "list-plugins",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/plugins",
		Summary:     "List installed plugins",
		Tags:        []string{"Plugins"},
		Metadata:    map[string]any{authz.MetaEnvironmentAggregate: true},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermPluginsList, h.list)
	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "get-plugin-page",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/plugins/{pluginId}/page",
		Summary:     "Get a plugin's page source",
		Tags:        []string{"Plugins"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, authz.PermPluginsRead, h.page)
	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID:  "call-plugin",
		Method:       http.MethodPost,
		Path:         "/agents/{id}/plugins/{pluginId}/api/{method}",
		Summary:      "Run a plugin command",
		MaxBodyBytes: 1 << 20,
		Tags:         []string{"Plugins"},
		Metadata:     map[string]any{authz.MetaEnvironmentAggregate: true},
		Security:     handlerutil.DefaultOperationSecurity(),
	}, authz.PermPluginsExecute, h.call)

	if cfg != nil && cfg.AgentEnabled {
		huma.Register(api, middleware.RequireSudo(api, huma.Operation{
			OperationID:   "remove-agent-plugin",
			Method:        http.MethodDelete,
			Path:          "/agents/{id}/plugins/{pluginId}",
			Summary:       "Remove a plugin at the manager's request",
			Tags:          []string{"Plugins"},
			Security:      handlerutil.DefaultOperationSecurity(),
			DefaultStatus: http.StatusNoContent,
		}), h.removeAgentPlugin)
		huma.Register(api, middleware.RequireSudo(api, huma.Operation{
			OperationID:     "receive-plugin",
			Method:          http.MethodPut,
			Path:            "/agents/{id}/plugins",
			Summary:         "Install a plugin from the manager",
			Tags:            []string{"Plugins"},
			Security:        handlerutil.DefaultOperationSecurity(),
			MaxBodyBytes:    44 << 20,
			BodyReadTimeout: 10 * time.Minute,
		}), h.receive)
		return
	}
	huma.Register(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID:   "select-sign-in-provider",
		Method:        http.MethodPut,
		Path:          "/plugins/signin",
		Summary:       "Select the plugin handling sign-in on the manager",
		Tags:          []string{"Plugins"},
		Security:      handlerutil.DefaultOperationSecurity(),
		DefaultStatus: http.StatusNoContent,
	}), h.setSignInProvider)
	huma.Register(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID: "plugin-store",
		Method:      http.MethodGet,
		Path:        "/plugins/store",
		Summary:     "Browse the plugin store",
		Tags:        []string{"Plugins"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}), h.store)
	huma.Register(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID:   "change-plugin-registry",
		Method:        http.MethodPatch,
		Path:          "/plugins/store/registries",
		Summary:       "Add, enable, disable or remove a plugin registry",
		Tags:          []string{"Plugins"},
		Security:      handlerutil.DefaultOperationSecurity(),
		DefaultStatus: http.StatusNoContent,
	}), h.changeRegistry)
	huma.Register(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID:     "import-plugin",
		Method:          http.MethodPost,
		Path:            "/plugins/store",
		Summary:         "Add a ZIP to the plugin store",
		Tags:            []string{"Plugins"},
		Security:        handlerutil.DefaultOperationSecurity(),
		MaxBodyBytes:    plugin.MaxArchive,
		BodyReadTimeout: 10 * time.Minute,
	}), h.upload)
	huma.Register(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID: "uninstall-plugin",
		Method:      http.MethodDelete,
		Path:        "/plugins/store/{pluginId}",
		Summary:     "Uninstall a plugin from an environment or all enabled agents",
		Tags:        []string{"Plugins"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}), h.uninstall)
	huma.Register(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID: "install-plugin",
		Method:      http.MethodPost,
		Path:        "/plugins/store/{pluginId}/install",
		Summary:     "Install a plugin on the manager and all agents",
		Tags:        []string{"Plugins"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}), h.install)
}
