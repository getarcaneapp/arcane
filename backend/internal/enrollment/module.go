package enrollment

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

type (
	Module struct {
		service  *EnrollmentService
		managers *ManagerService
	}
)

func New(service *EnrollmentService, managers *ManagerService) *Module {
	return &Module{
		service:  service,
		managers: managers,
	}
}

func (m *Module) RegisterRoutes(api huma.API, cfg *config.Config) {
	if m == nil {
		RegisterEnrollment(api, nil, nil, cfg)
		return
	}
	RegisterEnrollment(api, m.service, m.managers, cfg)
}

func RegisterEnrollment(api huma.API, service *EnrollmentService, managers *ManagerService, cfg *config.Config) {
	if cfg.AgentEnabled {
		return
	}
	h := &EnrollmentHandler{service: service}

	huma.Register(api, huma.Operation{
		OperationID: "get-agent-install-script",
		Method:      http.MethodGet,
		Path:        "/agents/install.sh",
		Summary:     "Get the agent install script",
		Description: "Interactive shell script that installs the agent as a systemd service, with Docker Compose or with docker run",
		Tags:        []string{"Enrollment"},
		Security:    []map[string][]string{},
	}, h.GetInstallScript)

	huma.Register(api, huma.Operation{
		OperationID:  "enroll-agent",
		Method:       http.MethodPost,
		Path:         "/agents/enroll",
		Summary:      "Enroll an agent",
		Description:  "An agent presents an enrollment token to register itself and receive its own agent token",
		Tags:         []string{"Enrollment"},
		MaxBodyBytes: 1024,
		Security:     []map[string][]string{},
	}, h.EnrollAgent)

	huma.Register(api, huma.Operation{
		OperationID:  "enroll-agent-mtls",
		Method:       http.MethodPost,
		Path:         "/tunnel/mtls/enroll",
		Summary:      "Enroll an agent mTLS certificate",
		Tags:         []string{"Environments"},
		Hidden:       true,
		MaxBodyBytes: 64 << 10,
		Security:     []map[string][]string{},
		Metadata:     map[string]any{authz.MetaAccess: authz.EndpointAccessAgentToken},
		Middlewares: huma.Middlewares{
			middleware.EchoMiddleware(middleware.PerIPRateLimit(10, 3)),
			middleware.EchoMiddleware(middleware.PerAgentTokenRateLimit(10, 3)),
			func(ctx huma.Context, next func(huma.Context)) {
				ctx.SetHeader("Cache-Control", "no-store")
				ctx.SetHeader("Pragma", "no-cache")
				next(huma.WithContext(ctx, context.WithValue(ctx.Context(), middleware.ContextKeyRemoteAddr, humaecho.Unwrap(ctx).RealIP())))
			},
		},
	}, h.EnrollMTLS)

	middleware.RegisterWithPermission(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID: "list-managers",
		Method:      http.MethodGet,
		Path:        "/managers",
		Summary:     "List managers",
		Description: "List the managers that share this manager's database. Requires a global admin",
		Tags:        []string{"Managers"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}), authz.PermSettingsRead, managers.list)

	middleware.RegisterWithPermission(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID: "use-postgres",
		Method:      http.MethodPost,
		Path:        "/managers/database",
		Summary:     "Prepare for more managers",
		Description: "Save the address of this manager and restart, so that other managers can join. A manager on SQLite also copies its data to the given PostgreSQL database. Requires a global admin",
		Tags:        []string{"Managers"},
		Security:    []map[string][]string{{"BearerAuth": {}}},
	}), authz.PermSettingsUpdate, managers.usePostgres)

	middleware.RegisterWithPermission(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID: "create-manager-token",
		Method:      http.MethodPost,
		Path:        "/managers/token",
		Summary:     "Create a manager join token",
		Description: "Create a token that lets one manager join within an hour, and return the commands that use it. Requires a global admin",
		Tags:        []string{"Managers"},
		Security:    []map[string][]string{{"BearerAuth": {}}},
	}), authz.PermSettingsUpdate, managers.createToken)

	huma.Register(api, huma.Operation{
		OperationID:  "join-manager",
		Method:       http.MethodPost,
		Path:         "/managers/join",
		Summary:      "Join as a manager",
		Description:  "A new manager exchanges its join token for the database connection and the encryption key, encrypted with the token's secret",
		Tags:         []string{"Managers"},
		MaxBodyBytes: 4096,
		Security:     []map[string][]string{},
		Middlewares: huma.Middlewares{
			middleware.EchoMiddleware(middleware.PerIPRateLimit(10, 3)),
			func(ctx huma.Context, next func(huma.Context)) {
				ctx.SetHeader("Cache-Control", "no-store")
				next(huma.WithContext(ctx, context.WithValue(ctx.Context(), middleware.ContextKeyRemoteAddr, humaecho.Unwrap(ctx).RealIP())))
			},
		},
	}, managers.join)
}
