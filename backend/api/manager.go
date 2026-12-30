package api

import (
	"context"
	"io/fs"
	"net/http"
	"os"

	"github.com/danielgtaylor/huma/v2"
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	"getarcane.dev/arcane/v3/api/handlers"
	apikeyInternal "getarcane.dev/arcane/v3/internal/apikey"
	apnsInternal "getarcane.dev/arcane/v3/internal/apns"
	appimagesInternal "getarcane.dev/arcane/v3/internal/appimages"
	authInternal "getarcane.dev/arcane/v3/internal/auth"
	enrollmentInternal "getarcane.dev/arcane/v3/internal/enrollment"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	federatedInternal "getarcane.dev/arcane/v3/internal/federated"
	groupInternal "getarcane.dev/arcane/v3/internal/group"
	ldapInternal "getarcane.dev/arcane/v3/internal/ldap"
	"getarcane.dev/arcane/v3/internal/middleware"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	oidcInternal "getarcane.dev/arcane/v3/internal/oidc"
	passkeyInternal "getarcane.dev/arcane/v3/internal/passkey"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	scimInternal "getarcane.dev/arcane/v3/internal/scim"
	searchInternal "getarcane.dev/arcane/v3/internal/search"
	telemetryInternal "getarcane.dev/arcane/v3/internal/telemetry"
	templateInternal "getarcane.dev/arcane/v3/internal/template"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	webhookInternal "getarcane.dev/arcane/v3/internal/webhook"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/resources"
)

type ManagerHandlerDeps struct {
	fx.In

	AppImages    *appimagesInternal.ApplicationImagesService
	User         *userInternal.Module
	Environment  *environmentInternal.Module
	Enrollment   *enrollmentInternal.Module
	Auth         *authInternal.Module
	Passkey      *passkeyInternal.PasskeyService
	Oidc         *oidcInternal.OidcService
	Template     *templateInternal.Module
	Notification *notificationInternal.Module
	ApiKey       *apikeyInternal.Module
	Apns         *apnsInternal.Module
	Federated    *federatedInternal.FederatedCredentialService
	Webhook      *webhookInternal.Module
	Role         *roleInternal.Module
	Group        *groupInternal.Module
	Ldap         *ldapInternal.Module
	Scim         *scimInternal.Module
}

const scalarDocsHTML = `<!doctype html>
<html>
  <head>
    <title>Arcane API Reference</title>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
  </head>
  <body>
    <script
      id="api-reference"
      data-url="/api/openapi.json"
      data-configuration='{
        "theme": "purple",
        "darkMode": true,
        "layout": "modern",
        "hiddenClients": ["unirest"],
        "defaultHttpClient": { "targetKey": "shell", "clientKey": "curl" }
      }'></script>
    <script src="/api/docs/scalar.js"></script>
  </body>
</html>`

func registerManagerRoutes(api huma.API, p SetupParams) {
	p.ManagerDeps.Auth.RegisterRoutes(api, p.Deps.Plugin.SignIn)
	passkeyInternal.RegisterPasskeys(api, p.ManagerDeps.Passkey, p.Deps.AuthService, p.ManagerDeps.User.Service())
	p.ManagerDeps.ApiKey.RegisterRoutes(api)
	federatedInternal.RegisterFederatedCredentials(api, p.ManagerDeps.Federated)
	p.ManagerDeps.Role.RegisterRoutes(api)
	p.ManagerDeps.Group.RegisterRoutes(api)
	appimagesInternal.RegisterAppImages(api, p.ManagerDeps.AppImages)
	p.ManagerDeps.User.RegisterRoutes(api)
	oidcInternal.RegisterOidc(api, p.Deps.AuthService, p.ManagerDeps.Passkey, p.ManagerDeps.Oidc, p.Deps.RoleService, p.ManagerDeps.User.Service(), p.Config)
	p.ManagerDeps.Environment.RegisterRoutes(api, p.AppContext, p.Deps.Version.GetAppVersionInfo)
	p.ManagerDeps.Enrollment.RegisterRoutes(api, p.Config)
	p.ManagerDeps.Template.RegisterRoutes(api)
	searchInternal.RegisterRoutes(api, func(ctx context.Context) int {
		return p.Deps.Settings.Service().GetIntSetting(ctx, "allEnvironmentsLimit")
	})
	p.ManagerDeps.Notification.RegisterRoutes(api)
	p.ManagerDeps.Apns.RegisterRoutes(api)
	p.ManagerDeps.Webhook.RegisterRoutes(api, p.AppContext)
	handlers.RegisterStream(handlers.StreamParams{
		API:                api,
		ActivityHandler:    p.Deps.Activity.Handler(),
		EnvironmentHandler: p.ManagerDeps.Environment.Handler(),
		EventService:       p.Deps.Event.Service(),
		VersionService:     p.Deps.Version,
		SystemService:      p.Deps.System.Service(),
	})
	telemetryInternal.RegisterRoutes(api, telemetryInternal.NewService())
	p.Deps.Plugin.RegisterProxy(api, p.PluginProxy)
	p.ManagerDeps.Ldap.RegisterRoutes(api)
	p.ManagerDeps.Scim.RegisterRoutes(api)
	huma.Register(api, huma.Operation{
		OperationID: "get-api-docs",
		Method:      http.MethodGet,
		Path:        "/docs",
		Tags:        []string{"Docs"},
		Hidden:      true,
		Security:    []map[string][]string{},
		Metadata:    map[string]any{authz.MetaAccess: authz.EndpointAccessPublic},
	}, middleware.EchoHandler(func(c *echo.Context) error {
		return c.HTML(http.StatusOK, scalarDocsHTML)
	}))
	huma.Register(api, huma.Operation{
		OperationID: "get-api-docs-script",
		Method:      http.MethodGet,
		Path:        "/docs/scalar.js",
		Tags:        []string{"Docs"},
		Hidden:      true,
		Security:    []map[string][]string{},
		Metadata:    map[string]any{authz.MetaAccess: authz.EndpointAccessPublic},
	}, middleware.EchoHandler(func(c *echo.Context) error {
		if _, err := fs.Stat(resources.FS, "scalar/standalone.js.gz"); err == nil {
			return httpx.ServeGzip(c, "scalar/standalone.js", resources.FS)
		}
		if _, err := os.Stat("resources/scalar/standalone.js.gz"); err == nil {
			return httpx.ServeGzip(c, "scalar/standalone.js", os.DirFS("resources"))
		}
		return c.Redirect(http.StatusTemporaryRedirect, "https://cdn.jsdelivr.net/npm/@scalar/api-reference")
	}))
}
