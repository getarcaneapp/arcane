package auth

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/database"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
)

type (
	signInProvider func(context.Context, types.SessionMeta) (types.AuthLogin, error)

	Module struct {
		service                *AuthService
		user                   *userInternal.UserService
		settings               *settingsInternal.SettingsService
		beginMFAAuthentication func(context.Context, *database.User, types.SessionMeta, string) (*types.MFAChallenge, error)
	}
)

var buildableRoutes []func(huma.API, *AuthService)

func New(
	service *AuthService,
	userService *userInternal.UserService,
	settingsService *settingsInternal.SettingsService,
	beginMFAAuthentication func(
		context.Context,
		*database.User,
		types.SessionMeta,
		string,
	) (
		*types.MFAChallenge,
		error,
	),
) *Module {
	return &Module{service: service, user: userService, settings: settingsService, beginMFAAuthentication: beginMFAAuthentication}
}

func (m *Module) Service() *AuthService {
	if m == nil {
		return nil
	}
	return m.service
}

func (m *Module) RegisterRoutes(api huma.API, signIn signInProvider) {
	for _, register := range buildableRoutes {
		register(api, m.Service())
	}
	if m == nil {
		m = &Module{}
	}
	h := &AuthHandler{
		signIn:                 signIn,
		userService:            m.user,
		authService:            m.service,
		beginMFAAuthentication: m.beginMFAAuthentication,
		settingsService:        m.settings,
	}

	huma.Register(api, huma.Operation{
		OperationID: "plugin-sign-in",
		Method:      http.MethodPost,
		Path:        "/auth/plugins",
		Hidden:      true,
		Security:    []map[string][]string{},
	}, h.PluginSignIn)

	huma.Register(api, huma.Operation{
		OperationID: "login",
		Method:      http.MethodPost,
		Path:        "/auth/login",
		Summary:     "Login",
		Description: "Authenticate a user with username and password",
		Tags:        []string{"Auth"},
		Security:    []map[string][]string{},
	}, h.Login)

	huma.Register(api, huma.Operation{
		OperationID: "logout",
		Method:      http.MethodPost,
		Path:        "/auth/logout",
		Summary:     "Logout",
		Description: "Clear authentication session",
		Tags:        []string{"Auth"},
		Security:    []map[string][]string{},
	}, h.Logout)

	huma.Register(api, huma.Operation{
		OperationID: "get-current-user",
		Method:      http.MethodGet,
		Path:        "/auth/me",
		Summary:     "Get current user",
		Description: "Get the currently authenticated user's information",
		Tags:        []string{"Auth"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, h.GetCurrentUser)

	huma.Register(api, huma.Operation{
		OperationID: "get-session-bootstrap",
		Method:      http.MethodGet,
		Path:        "/auth/bootstrap",
		Summary:     "Get session bootstrap",
		Description: "Get the current user, app version, accessible environments, and permission manifest in one response",
		Tags:        []string{"Auth"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, h.GetSessionBootstrap)

	huma.Register(api, huma.Operation{
		OperationID: "refresh-token",
		Method:      http.MethodPost,
		Path:        "/auth/refresh",
		Summary:     "Refresh token",
		Description: "Obtain a new access token using a refresh token",
		Tags:        []string{"Auth"},
		Security:    []map[string][]string{},
	}, h.RefreshToken)

	huma.Register(api, huma.Operation{
		OperationID: "change-password",
		Method:      http.MethodPost,
		Path:        "/auth/password",
		Summary:     "Change password",
		Description: "Change the current user's password",
		Tags:        []string{"Auth"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, h.ChangePassword)

	huma.Register(api, huma.Operation{
		OperationID: "logout-all-other-sessions",
		Method:      http.MethodDelete,
		Path:        "/auth/sessions",
		Summary:     "Logout all other sessions",
		Description: "Revoke every session for the current user except the one making this request",
		Tags:        []string{"Auth"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, h.LogoutAllOtherSessions)

	huma.Register(api, huma.Operation{
		OperationID: "update-my-profile",
		Method:      http.MethodPatch,
		Path:        "/auth/me/profile",
		Summary:     "Update own profile",
		Description: "Update the current user's display name and email. Forbidden for OIDC-managed accounts.",
		Tags:        []string{"Auth"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, h.UpdateMyProfile)

	huma.Register(api, huma.Operation{
		OperationID: "upload-my-avatar",
		Method:      http.MethodPost,
		Path:        "/auth/me/avatar",
		Summary:     "Upload own avatar",
		Description: "Upload a custom profile picture (PNG, JPEG or WebP). Replaces any existing avatar.",
		Tags:        []string{"Auth"},
		Security:    handlerutil.DefaultOperationSecurity(),
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"multipart/form-data": {
					Schema: &huma.Schema{
						Type: "object",
						Properties: map[string]*huma.Schema{
							"file": {Type: "string", Format: "binary"},
						},
					},
				},
			},
		},
	}, h.UploadMyAvatar)

	huma.Register(api, huma.Operation{
		OperationID: "delete-my-avatar",
		Method:      http.MethodDelete,
		Path:        "/auth/me/avatar",
		Summary:     "Delete own avatar",
		Description: "Remove the current user's custom profile picture, reverting to the default avatar.",
		Tags:        []string{"Auth"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, h.DeleteMyAvatar)

	huma.Register(api, huma.Operation{
		OperationID: "get-my-backdrop",
		Method:      http.MethodGet,
		Path:        "/auth/me/backdrop",
		Summary:     "Get own background image",
		Description: "Get the current user's uploaded background image.",
		Tags:        []string{"Auth"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, h.GetMyBackdrop)

	huma.Register(api, huma.Operation{
		OperationID: "upload-my-backdrop",
		Method:      http.MethodPost,
		Path:        "/auth/me/backdrop",
		Summary:     "Upload own background image",
		Description: "Upload a background image (PNG, JPEG or WebP, up to 10 MB) shown behind the app. Replaces any existing upload.",
		Tags:        []string{"Auth"},
		Security:    handlerutil.DefaultOperationSecurity(),
		// Headroom over the image limit for the multipart envelope.
		MaxBodyBytes: userInternal.BackdropMaxBytes + 1<<20,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"multipart/form-data": {
					Schema: &huma.Schema{
						Type: "object",
						Properties: map[string]*huma.Schema{
							"file": {Type: "string", Format: "binary"},
						},
					},
				},
			},
		},
	}, h.UploadMyBackdrop)

	huma.Register(api, huma.Operation{
		OperationID: "delete-my-backdrop",
		Method:      http.MethodDelete,
		Path:        "/auth/me/backdrop",
		Summary:     "Delete own background image",
		Description: "Remove the current user's uploaded background image.",
		Tags:        []string{"Auth"},
		Security:    handlerutil.DefaultOperationSecurity(),
	}, h.DeleteMyBackdrop)
}
