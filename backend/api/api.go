package api

import (
	"context"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/danielgtaylor/huma/v2/sse"
	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	"getarcane.dev/arcane/v3/api/handlers"
	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	apikeyInternal "getarcane.dev/arcane/v3/internal/apikey"
	authInternal "getarcane.dev/arcane/v3/internal/auth"
	buildInternal "getarcane.dev/arcane/v3/internal/build"
	"getarcane.dev/arcane/v3/internal/config"
	containerInternal "getarcane.dev/arcane/v3/internal/container"
	destinationInternal "getarcane.dev/arcane/v3/internal/destination"
	diagnosticsInternal "getarcane.dev/arcane/v3/internal/diagnostics"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	gitopsInternal "getarcane.dev/arcane/v3/internal/gitops"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	healthInternal "getarcane.dev/arcane/v3/internal/health"
	imageInternal "getarcane.dev/arcane/v3/internal/image"
	imageupdateInternal "getarcane.dev/arcane/v3/internal/imageupdate"
	jobInternal "getarcane.dev/arcane/v3/internal/job"
	metricsInternal "getarcane.dev/arcane/v3/internal/metrics"
	"getarcane.dev/arcane/v3/internal/middleware"
	networkInternal "getarcane.dev/arcane/v3/internal/network"
	pluginInternal "getarcane.dev/arcane/v3/internal/plugin"
	podmanInternal "getarcane.dev/arcane/v3/internal/podman"
	portInternal "getarcane.dev/arcane/v3/internal/port"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	swarmInternal "getarcane.dev/arcane/v3/internal/swarm"
	systemInternal "getarcane.dev/arcane/v3/internal/system"
	updaterInternal "getarcane.dev/arcane/v3/internal/updater"
	uploadInternal "getarcane.dev/arcane/v3/internal/upload"
	variableInternal "getarcane.dev/arcane/v3/internal/variable"
	versionInternal "getarcane.dev/arcane/v3/internal/version"
	volumeInternal "getarcane.dev/arcane/v3/internal/volume"
	vulnerabilityInternal "getarcane.dev/arcane/v3/internal/vulnerability"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/jsonx"
)

type (
	HandlerDeps struct {
		fx.In

		Project            *projectInternal.Module
		EnvironmentService *environmentInternal.EnvironmentService
		Settings           *settingsInternal.Module
		JobSchedule        *jobInternal.Module
		Container          *containerInternal.Module
		Image              *imageInternal.Module
		Build              *buildInternal.BuildService
		Volume             *volumeInternal.Module
		RemoteDestination  *destinationInternal.Module
		Network            *networkInternal.NetworkService
		Port               *portInternal.PortService
		Swarm              *swarmInternal.Module
		Plugin             *pluginInternal.Service
		Podman             *podmanInternal.Module
		ImageUpdate        *imageupdateInternal.Module
		AuthService        *authInternal.AuthService
		ApiKeyService      *apikeyInternal.ApiKeyService
		RoleService        *roleInternal.RoleService
		Docker             *dockerInternal.DockerClientService
		ContainerRegistry  *registryInternal.Module
		System             *systemInternal.Module
		Diagnostics        *diagnosticsInternal.DiagnosticsService
		Updater            *updaterInternal.Module
		Event              *eventInternal.Module
		Activity           *activityInternal.Module
		Version            *versionInternal.VersionService
		GitRepository      *gitrepoInternal.Module
		GitOpsSync         *gitopsInternal.Module
		Vulnerability      *vulnerabilityInternal.Module
		Variable           *variableInternal.Module
		Upload             *uploadInternal.Module
		Health             *healthInternal.Module
		Metrics            *metricsInternal.Module
	}

	SetupParams struct {
		Echo        *echo.Echo
		Group       *echo.Group
		AppContext  handlerutil.ActivityAppContext
		Config      *config.Config
		Deps        HandlerDeps
		ManagerDeps ManagerHandlerDeps
		Tunnel      *agent.TunnelServer
		PluginProxy pluginInternal.ProxyOptions
	}
)

const (
	openAPIPath = "/openapi"
	schemasPath = "/schemas"
)

var featureRoutes []func(huma.API, SetupParams)

func omitSubmittedValues(_ huma.Context, _ string, value any) (any, error) {
	var problem *huma.ErrorModel
	switch response := value.(type) {
	case *huma.ErrorModel:
		problem = response
	case *handlerutil.ProblemError:
		problem = response.ErrorModel
	default:
		return value, nil
	}
	for i, detail := range problem.Errors {
		if detail != nil {
			problem.Errors[i] = &huma.ErrorDetail{Message: detail.Message, Location: detail.Location}
		}
	}
	return value, nil
}

func SetupAPI(p SetupParams) *authz.OperationRecorder {
	p.Echo.JSONSerializer = jsonx.Serializer{}
	sse.WriteTimeout = time.Hour

	humaConfig := huma.DefaultConfig("Arcane API", config.Version)
	humaConfig.Formats = maps.Clone(humaConfig.Formats)
	humaConfig.Formats["application/json"] = jsonx.HumaFormat
	humaConfig.Formats["json"] = jsonx.HumaFormat
	humaConfig.Info.Description = "Modern Docker Management, Designed for Everyone"
	if !p.Config.AgentEnabled {
		humaConfig.OpenAPIPath = openAPIPath
		humaConfig.SchemasPath = schemasPath
	} else {
		humaConfig.OpenAPIPath = ""
		humaConfig.SchemasPath = ""
	}
	humaConfig.DocsPath = ""
	humaConfig.Transformers = append(humaConfig.Transformers, omitSubmittedValues)
	humaConfig.Servers = []*huma.Server{{URL: p.Config.GetAppURL() + "/api"}}
	humaConfig.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"BearerAuth": {
			Type:         "http",
			Scheme:       "bearer",
			BearerFormat: "JWT",
			Description:  "JWT Bearer token authentication",
		},
		"ApiKeyAuth": {
			Type:        "apiKey",
			In:          "header",
			Name:        "X-API-Key",
			Description: "API Key authentication",
		},
	}
	humaConfig.Security = []map[string][]string{
		{"BearerAuth": {}},
		{"ApiKeyAuth": {}},
	}
	humaConfig.Components.Schemas = huma.NewMapRegistry("#/components/schemas/", func(t reflect.Type, hint string) string {
		return strings.ReplaceAll(huma.DefaultSchemaNamer(t, hint), " {}", "")
	})
	for t, alias := range schemaTypeAliases {
		humaConfig.Components.Schemas.RegisterTypeAlias(t, alias)
	}

	api := &authz.OperationRecorder{
		API:  humaecho.NewWithGroup(p.Echo, p.Group, humaConfig),
		ByID: make(map[string]*huma.Operation),
	}

	api.UseMiddleware(authInternal.NewHumaMiddleware(authInternal.HumaMiddlewareParams{
		API:              api,
		AuthService:      p.Deps.AuthService,
		APIKeyService:    p.Deps.ApiKeyService,
		PermResolver:     p.Deps.RoleService,
		EnvTokenResolver: p.Deps.EnvironmentService,
		Config:           p.Config,
	}))
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		if actor, ok := handlerutil.CurrentUserFromContext(ctx.Context()); ok {
			middleware.RecordAuthenticatedRequest(ctx.Context(), humaecho.Unwrap(ctx).Request().Header, actor)
		}
		next(ctx)
	})
	api.UseMiddleware(middleware.NewActivityBatchID())
	registerNormalization(api)
	p.Deps.Plugin.RegisterRoutes(api, p.Config)

	p.Deps.Health.RegisterRoutes(api)
	p.Deps.Project.RegisterRoutes(api, p.AppContext)
	versionInternal.RegisterVersion(api, p.Deps.Version)
	p.Deps.Event.RegisterRoutes(api, p.Deps.EnvironmentService.ResolveEventEnvironmentByAccessToken)
	p.Deps.Activity.RegisterRoutes(api)
	p.Deps.ContainerRegistry.RegisterRoutes(api)
	p.Deps.Variable.RegisterRoutes(api, p.Config)
	p.Deps.Image.RegisterRoutes(api, p.AppContext)
	p.Deps.Upload.RegisterRoutes(api)
	buildInternal.RegisterBuildWorkspaces(api, p.Deps.Build, p.Deps.Upload.Service())
	p.Deps.ImageUpdate.RegisterRoutes(api, p.AppContext)
	p.Deps.Settings.RegisterRoutes(api)
	p.Deps.RemoteDestination.RegisterRoutes(api)
	p.Deps.JobSchedule.RegisterRoutes(api)
	p.Deps.Volume.RegisterRoutes(api, p.AppContext)
	p.Deps.Container.RegisterRoutes(api, p.AppContext)
	portInternal.RegisterPorts(api, p.Deps.Port)
	p.Deps.Metrics.RegisterRoutes(api)
	networkInternal.RegisterNetworks(api, p.Deps.Network, p.Deps.Docker, p.Deps.Activity.Service(), p.AppContext)
	p.Deps.Swarm.RegisterRoutes(api)
	p.Deps.Podman.RegisterRoutes(api)
	p.Deps.Updater.RegisterRoutes(api, p.AppContext)
	p.Deps.System.RegisterRoutes(api, p.AppContext)
	handlers.RegisterDiagnostics(api, p.Deps.Diagnostics)
	p.Deps.GitRepository.RegisterRoutes(api)
	p.Deps.GitOpsSync.RegisterRoutes(api)
	p.Deps.Vulnerability.RegisterRoutes(api, p.AppContext)

	if !p.Config.AgentEnabled {
		registerManagerRoutes(api, p)
	}
	for _, register := range featureRoutes {
		register(api, p)
	}

	return api
}

func SpecRoutes() []authz.PermissionRoute {
	return []authz.PermissionRoute{
		{
			Method: http.MethodGet,
			Path:   openAPIPath + ".json",
			Access: authz.EndpointAccessPublic,
		},
		{
			Method: http.MethodGet,
			Path:   openAPIPath + "-3.0.json",
			Access: authz.EndpointAccessPublic,
		},
		{
			Method: http.MethodGet,
			Path:   openAPIPath + ".yaml",
			Access: authz.EndpointAccessPublic,
		},
		{
			Method: http.MethodGet,
			Path:   openAPIPath + "-3.0.yaml",
			Access: authz.EndpointAccessPublic,
		},
		{
			Method: http.MethodGet,
			Path:   schemasPath + "/:schema",
			Access: authz.EndpointAccessPublic,
		},
	}
}

func SetupAPIForSpec() *authz.OperationRecorder {
	e := echo.New()
	return SetupAPI(SetupParams{
		Echo:       e,
		Group:      e.Group("/api"),
		AppContext: handlerutil.NewActivityAppContext(context.Background()), //nolint:forbidigo // Schema discovery has no running request or application lifecycle.
		Config:     &config.Config{},
		Deps:       HandlerDeps{Health: healthInternal.New(&healthInternal.Service{})},
	})
}
