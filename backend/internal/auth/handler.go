package auth

import (
	"bytes"
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/labstack/echo/v5"

	kit "kit.getarcane.app"

	apikeyInternal "getarcane.dev/arcane/v3/internal/apikey"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/middleware"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/cookie"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/types/v3"
)

type (
	AuthHandler struct {
		signIn                 signInProvider
		userService            *userInternal.UserService
		authService            *AuthService
		beginMFAAuthentication func(context.Context, *userInternal.User, types.SessionMeta, string) (*types.MFAChallenge, error)
		settingsService        *settingsInternal.SettingsService
	}

	PluginSignInInput struct {
		UserAgent string `header:"User-Agent"`
	}
	LoginInput struct {
		UserAgent string `header:"User-Agent"`
		Body      types.AuthLogin
	}

	LoginOutput struct {
		SetCookie []string `header:"Set-Cookie" doc:"Session cookie"`
		Body      types.ApiResponse[types.AuthenticationResponse]
	}

	LogoutInput struct {
		Body                  *types.AuthLogout `required:"false"`
		SecureRefreshCookie   string            `cookie:"__Secure-refresh" doc:"Refresh cookie (HTTPS)"`
		InsecureRefreshCookie string            `cookie:"refresh" doc:"Refresh cookie (HTTP)"`
	}

	LogoutOutput struct {
		SetCookie []string `header:"Set-Cookie" doc:"Cleared session cookie"`
		Body      types.ApiResponse[types.MessageResponse]
	}

	RefreshTokenInput struct {
		Body                  *types.AuthRefresh `required:"false"`
		UserAgent             string             `header:"User-Agent"`
		SecureRefreshCookie   string             `cookie:"__Secure-refresh" doc:"Refresh cookie (HTTPS)"`
		InsecureRefreshCookie string             `cookie:"refresh" doc:"Refresh cookie (HTTP)"`
	}

	RefreshTokenOutput struct {
		SetCookie []string `header:"Set-Cookie" doc:"Updated session cookie"`
		Body      types.ApiResponse[types.TokenRefreshResponse]
	}

	ChangePasswordInput struct {
		Body types.PasswordChange
	}

	UpdateMyProfileInput struct {
		types.Update[types.User]
	}

	UploadMyAvatarInput struct {
		RawBody multipart.Form `contentType:"multipart/form-data"`
	}

	UploadMyBackdropInput struct {
		RawBody multipart.Form `contentType:"multipart/form-data"`
	}

	GetMyBackdropOutput struct {
		ContentType         string `header:"Content-Type"`
		CacheControl        string `header:"Cache-Control"`
		XContentTypeOptions string `header:"X-Content-Type-Options"`
		Body                []byte
	}

	securityRequirements struct {
		isRequired bool
		bearerAuth bool
		apiKeyAuth bool
	}

	operationProvider interface {
		Operation() *huma.Operation
	}

	HumaMiddlewareParams struct {
		API              huma.API
		AuthService      *AuthService
		APIKeyService    *apikeyInternal.ApiKeyService
		PermResolver     PermissionResolver
		EnvTokenResolver EnvironmentAccessTokenResolver
		Config           *config.Config
	}

	AuthOptions struct {
		AdminRequired   bool
		SuccessOptional bool
	}

	ApiKeyValidator interface {
		ValidateApiKeyWithID(ctx context.Context, rawKey string) (*userInternal.User, *apikeyInternal.ApiKey, error)
	}

	EnvironmentAccessTokenResolver interface {
		ResolveEnvironmentByAccessToken(ctx context.Context, token string) (*environmentInternal.Environment, error)
	}

	PermissionResolver interface {
		ResolvePermissions(ctx context.Context, userID string) (*authz.PermissionSet, error)
		ResolveApiKeyPermissions(ctx context.Context, apiKeyID string) (*authz.PermissionSet, error)
	}

	AuthMiddleware struct {
		authService      *AuthService
		apiKeyValidator  ApiKeyValidator
		envTokenResolver EnvironmentAccessTokenResolver
		roleResolver     PermissionResolver
		cfg              *config.Config
		options          AuthOptions
	}
)

func (h *AuthHandler) Login(ctx context.Context, input *LoginInput) (*LoginOutput, error) {
	meta := handlerutil.SessionMetaFromContext(ctx, input.UserAgent)
	userModel, err := h.authService.AuthenticateLocalPrimary(ctx, input.Body.Username, input.Body.Password)
	if err != nil {
		return nil, loginHTTPError(err)
	}

	if userModel.PasskeyMFAEnabled {
		challenge, beginMFAAuthenticationErr := h.beginMFAAuthentication(ctx, userModel, meta, sessionInternal.UserSessionSourceLocal)
		if beginMFAAuthenticationErr != nil {
			return nil, huma.Error500InternalServerError("Authentication failed")
		}
		return &LoginOutput{
			Body: types.ApiResponse[types.AuthenticationResponse]{
				Success: true,
				Data: types.AuthenticationResponse{
					Success: true,
					Status:  types.AuthenticationStatusMFARequired,
					MFA:     challenge,
				},
			},
		}, nil
	}

	tokenPair, err := h.authService.CompleteLogin(ctx, userModel, meta, sessionInternal.UserSessionSourceLocal, "")
	if err != nil {
		return nil, loginHTTPError(err)
	}

	return h.loginResponse(ctx, userModel, tokenPair)
}

func loginHTTPError(err error) error {
	switch {
	case errors.Is(err, ErrInvalidCredentials):
		return huma.Error401Unauthorized("Invalid username or password")
	case errors.Is(err, ErrLocalAuthDisabled):
		return huma.Error400BadRequest("Local authentication is disabled")
	case errors.Is(err, common.ErrUserDisabled):
		return handlerutil.APIError(err)
	default:
		return huma.Error500InternalServerError("Authentication failed")
	}
}

func (h *AuthHandler) PluginSignIn(ctx context.Context, input *PluginSignInInput) (*LoginOutput, error) {
	meta := handlerutil.SessionMetaFromContext(ctx, input.UserAgent)
	credentials, err := h.signIn(ctx, meta)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	user, tokens, err := h.authService.Login(ctx, credentials.Username, credentials.Password, meta)
	if err != nil {
		return nil, huma.Error401Unauthorized("Sign-in declined")
	}
	return h.loginResponse(ctx, user, tokens)
}

func (h *AuthHandler) loginResponse(ctx context.Context, userModel *userInternal.User, tokenPair *TokenPair) (*LoginOutput, error) {
	userResp, err := h.userService.ToUserResponseDto(ctx, *userModel)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to map user")
	}

	return &LoginOutput{
		SetCookie: tokenPair.CookieHeaders(cookie.SecureCookieFromContext(ctx)),
		Body: types.ApiResponse[types.AuthenticationResponse]{
			Success: true,
			Data: types.AuthenticationResponse{
				Success:      true,
				Status:       types.AuthenticationStatusAuthenticated,
				Token:        tokenPair.AccessToken,
				RefreshToken: tokenPair.RefreshToken,
				ExpiresAt:    new(tokenPair.ExpiresAt),
				User:         &userResp,
			},
		},
	}, nil
}

func (h *AuthHandler) Logout(ctx context.Context, input *LogoutInput) (*LogoutOutput, error) {
	if sessionID, exists := middleware.GetCurrentSessionIDFromContext(ctx); exists {
		if err := h.authService.RevokeSession(ctx, sessionID); err != nil {
			slog.ErrorContext(ctx, "Failed to revoke session on logout; clearing cookie anyway", "sessionId", sessionID, "error", err)
		}
	}
	if refreshToken := cmp.Or(kit.FromPtr(input.Body).RefreshToken, input.SecureRefreshCookie, input.InsecureRefreshCookie); refreshToken != "" {
		if err := h.authService.RevokeSessionByRefreshToken(ctx, refreshToken); err != nil {
			slog.WarnContext(ctx, "Failed to revoke refresh token session on logout", "error", err)
		}
	}
	if userModel, exists := userInternal.CurrentUserFromContext(ctx); exists {
		h.authService.LogLogout(ctx, userModel)
	}

	return &LogoutOutput{
		SetCookie: append(
			cookie.BuildClearTokenCookieStringsFor(cookie.SecureCookieFromContext(ctx)),
			cookie.BuildClearRefreshCookieStringsFor(cookie.SecureCookieFromContext(ctx))...,
		),
		Body: types.ApiResponse[types.MessageResponse]{
			Success: true,
			Data: types.MessageResponse{
				Message: "Logged out successfully",
			},
		},
	}, nil
}

func (h *AuthHandler) GetCurrentUser(ctx context.Context, input *struct{}) (*handlerutil.Out[types.User], error) {
	currentUser, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	userModel, err := h.userService.GetUser(ctx, currentUser.ID)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to get user information")
	}

	out, err := h.userService.ToUserResponseDto(ctx, *userModel)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to map user")
	}

	return &handlerutil.Out[types.User]{
		Body: types.ApiResponse[types.User]{
			Success: true,
			Data:    out,
		},
	}, nil
}

func (h *AuthHandler) GetSessionBootstrap(ctx context.Context, _ *struct{}) (*handlerutil.Out[types.SessionBootstrap], error) {
	currentUser, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	ps, _ := middleware.PermissionsFromContext(ctx)
	bootstrap, err := h.authService.GetSessionBootstrap(ctx, currentUser.ID, ps)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to load session")
	}

	return &handlerutil.Out[types.SessionBootstrap]{
		Body: types.ApiResponse[types.SessionBootstrap]{
			Success: true,
			Data:    *bootstrap,
		},
	}, nil
}

func (h *AuthHandler) RefreshToken(ctx context.Context, input *RefreshTokenInput) (*RefreshTokenOutput, error) {
	refreshToken := cmp.Or(kit.FromPtr(input.Body).RefreshToken, input.SecureRefreshCookie, input.InsecureRefreshCookie)
	if refreshToken == "" {
		return nil, huma.Error401Unauthorized("Invalid or expired refresh token")
	}
	tokenPair, err := h.authService.RefreshToken(ctx, refreshToken, handlerutil.SessionMetaFromContext(ctx, input.UserAgent))
	if err != nil {
		switch {
		case errors.Is(err, common.ErrInvalidToken),
			errors.Is(err, common.ErrExpiredToken),
			errors.Is(err, common.ErrTokenValidation),
			errors.Is(err, common.ErrSessionRevoked),
			errors.Is(err, common.ErrTokenVersionMismatch),
			errors.Is(err, common.ErrUserNotFound):
			return nil, huma.Error401Unauthorized("Invalid or expired refresh token")
		default:
			return nil, huma.Error500InternalServerError("Failed to refresh token")
		}
	}

	return &RefreshTokenOutput{
		SetCookie: tokenPair.CookieHeaders(cookie.SecureCookieFromContext(ctx)),
		Body: types.ApiResponse[types.TokenRefreshResponse]{
			Success: true,
			Data: types.TokenRefreshResponse{
				Token:        tokenPair.AccessToken,
				RefreshToken: tokenPair.RefreshToken,
				ExpiresAt:    tokenPair.ExpiresAt,
			},
		},
	}, nil
}

func (h *AuthHandler) ChangePassword(ctx context.Context, input *ChangePasswordInput) (*handlerutil.Out[types.MessageResponse], error) {
	userModel, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}

	if input.Body.CurrentPassword == "" {
		return nil, huma.Error400BadRequest("Current password is required")
	}

	currentSessionID, _ := middleware.GetCurrentSessionIDFromContext(ctx)
	err = h.authService.ChangePassword(ctx, ChangePasswordRequest{
		UserID:           userModel.ID,
		CurrentPassword:  input.Body.CurrentPassword,
		NewPassword:      input.Body.NewPassword,
		CurrentSessionID: currentSessionID,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidCredentials):
			return nil, huma.Error401Unauthorized("Current password is incorrect")
		case errors.Is(err, common.ErrForbidden):
			return nil, huma.Error403Forbidden(err.Error())
		case errors.Is(err, common.ErrValidation):
			return nil, handlerutil.PasswordPolicyProblem(err)
		default:
			return nil, huma.Error500InternalServerError("Failed to change password")
		}
	}

	return handlerutil.MessageOutput("Password changed successfully", ""), nil
}

func (h *AuthHandler) LogoutAllOtherSessions(ctx context.Context, input *struct{}) (*handlerutil.Out[types.MessageResponse], error) {
	userModel, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}

	currentSessionID, _ := middleware.GetCurrentSessionIDFromContext(ctx)
	if logoutAllOtherSessionsErr := h.authService.LogoutAllOtherSessions(ctx, userModel.ID, currentSessionID); logoutAllOtherSessionsErr != nil {
		slog.ErrorContext(ctx, "Failed to revoke other sessions", "userId", userModel.ID, "error", logoutAllOtherSessionsErr)
		return nil, huma.Error500InternalServerError("failed to revoke sessions")
	}

	return handlerutil.MessageOutput("All other sessions signed out", ""), nil
}

// OIDC-managed accounts are read-only here.
func (h *AuthHandler) UpdateMyProfile(ctx context.Context, input *UpdateMyProfileInput) (*handlerutil.Out[types.User], error) {
	currentUser, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}

	submitted, err := input.SubmittedFields()
	if err != nil {
		return nil, huma.Error400BadRequest("invalid request body")
	}

	if kit.FromPtr(currentUser.OidcSubjectId) != "" && (submitted["displayName"] || submitted["email"]) {
		return nil, huma.Error403Forbidden("display name and email are managed by your identity provider")
	}

	var preferencesPatch *types.UserPreferences
	if p := input.Body.Preferences; submitted["preferences"] {
		// Huma's enum tags cannot express these checks. The "default" accent
		// sentinel means "no override"; anything else must be a color literal
		// safe to inject into CSS.
		if v := kit.FromPtr(p.AccentColor); v != "" && v != "default" && !types.SafeAccentColor.MatchString(v) {
			return nil, huma.Error400BadRequest("invalid accentColor value")
		}
		// Keys are environment IDs; the caps keep one user's preferences from growing without bound.
		if v := p.EnvironmentColors; v != nil {
			for id, color := range *v {
				if len(*v) > 1000 || id == "" || len(id) > 64 || !types.SafeAccentColor.MatchString(color) {
					return nil, huma.Error400BadRequest("invalid environmentColors value")
				}
			}
		}
		// Keep the landing page a same-origin relative path. The frontend
		// additionally validates it against the known nav pages, falling back to
		// /dashboard.
		if v := p.DefaultLandingPage; v != nil && (!strings.HasPrefix(*v, "/") || strings.HasPrefix(*v, "//")) {
			return nil, huma.Error400BadRequest("invalid defaultLandingPage value")
		}
		preferencesPatch = &p
	}

	updated, err := h.userService.UpdateProfile(ctx, currentUser.ID, userInternal.ProfileUpdate{
		DisplayName:       input.Body.DisplayName,
		UpdateDisplayName: submitted["displayName"],
		Email:             input.Body.Email,
		UpdateEmail:       submitted["email"],
		Locale:            input.Body.Locale,
		UpdateLocale:      submitted["locale"],
		TimeFormat:        input.Body.TimeFormat,
		UpdateTimeFormat:  submitted["timeFormat"],
		FontSize:          input.Body.FontSize,
		UpdateFontSize:    submitted["fontSize"],
		Preferences:       preferencesPatch,
	})
	if err != nil {
		if errors.Is(err, userInternal.ErrEmailTaken) {
			return nil, huma.Error409Conflict(userInternal.ErrEmailTaken.Error())
		}
		if errors.Is(err, userInternal.ErrEmailChangeBlocked) {
			return nil, huma.Error403Forbidden(userInternal.ErrEmailChangeBlocked.Error())
		}
		if errors.Is(err, userInternal.ErrLdapManaged) {
			return nil, handlerutil.APIError(err)
		}
		if errors.Is(err, common.ErrValidation) {
			return nil, handlerutil.APIError(err)
		}
		return nil, huma.Error500InternalServerError("Failed to update user")
	}
	h.authService.tokens.InvalidateUser(updated.ID)

	out, err := h.userService.ToUserResponseDto(ctx, *updated)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to map user")
	}

	return &handlerutil.Out[types.User]{
		Body: types.ApiResponse[types.User]{
			Success: true,
			Data:    out,
		},
	}, nil
}

func (h *AuthHandler) UploadMyAvatar(ctx context.Context, input *UploadMyAvatarInput) (*handlerutil.Out[types.User], error) {
	currentUser, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}

	files := input.RawBody.File["file"]
	if len(files) == 0 {
		return nil, huma.Error400BadRequest("no file uploaded; include a 'file' field in the multipart form")
	}

	fileHeader := files[0]

	f, err := fileHeader.Open()
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to read uploaded file: " + err.Error())
	}
	defer func() { _ = f.Close() }()

	const defaultAvatarMaxUploadSizeMb = 2
	configuredMb := h.settingsService.GetIntSetting(ctx, "avatarMaxUploadSizeMb")
	maxSizeMb := kit.Ternary(configuredMb <= 0, defaultAvatarMaxUploadSizeMb, configuredMb)
	maxSizeBytes := int64(maxSizeMb) * 1024 * 1024

	// Read one byte past the configured ceiling so oversized files are rejected
	// without buffering the full multipart payload.
	buf := new(bytes.Buffer)
	if _, readFromErr := buf.ReadFrom(io.LimitReader(f, maxSizeBytes+1)); readFromErr != nil {
		return nil, huma.Error500InternalServerError("failed to read file data: " + readFromErr.Error())
	}

	if int64(buf.Len()) > maxSizeBytes {
		return nil, huma.NewError(http.StatusRequestEntityTooLarge, fmt.Sprintf("avatar file must be %d MB or smaller", maxSizeMb))
	}
	data := buf.Bytes()

	mimeType := http.DetectContentType(data)
	if mimeType != "image/png" && mimeType != "image/jpeg" && mimeType != "image/webp" {
		return nil, huma.Error400BadRequest("unsupported image format: only PNG, JPEG and WebP are accepted")
	}
	data, mimeType = normalizeAvatarImage(data, mimeType)

	if uploadAvatarErr := h.userService.UploadAvatar(ctx, currentUser.ID, data, mimeType); uploadAvatarErr != nil {
		slog.ErrorContext(ctx, "Failed to save avatar", "userId", currentUser.ID, "error", uploadAvatarErr)
		return nil, huma.Error500InternalServerError("failed to save avatar")
	}
	return h.refreshedUserOut(ctx, currentUser.ID)
}

func (h *AuthHandler) DeleteMyAvatar(ctx context.Context, input *struct{}) (*handlerutil.Out[types.User], error) {
	currentUser, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}

	if deleteAvatarErr := h.userService.DeleteAvatar(ctx, currentUser.ID); deleteAvatarErr != nil {
		slog.ErrorContext(ctx, "Failed to delete avatar", "userId", currentUser.ID, "error", deleteAvatarErr)
		return nil, huma.Error500InternalServerError("failed to delete avatar")
	}
	return h.refreshedUserOut(ctx, currentUser.ID)
}

func (h *AuthHandler) UploadMyBackdrop(ctx context.Context, input *UploadMyBackdropInput) (*handlerutil.Out[types.User], error) {
	currentUser, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}

	files := input.RawBody.File["file"]
	if len(files) == 0 {
		return nil, huma.Error400BadRequest("no file uploaded; include a 'file' field in the multipart form")
	}
	f, err := files[0].Open()
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to read uploaded file: " + err.Error())
	}
	defer func() { _ = f.Close() }()

	if uploadErr := h.userService.UploadBackdrop(ctx, currentUser.ID, f); uploadErr != nil {
		if errors.Is(uploadErr, common.ErrValidation) {
			return nil, handlerutil.APIError(uploadErr)
		}
		slog.ErrorContext(ctx, "Failed to save background image", "userId", currentUser.ID, "error", uploadErr)
		return nil, huma.Error500InternalServerError("failed to save background image")
	}
	return h.refreshedUserOut(ctx, currentUser.ID)
}

func (h *AuthHandler) DeleteMyBackdrop(ctx context.Context, input *struct{}) (*handlerutil.Out[types.User], error) {
	currentUser, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}

	if deleteErr := h.userService.DeleteBackdrop(ctx, currentUser.ID); deleteErr != nil {
		slog.ErrorContext(ctx, "Failed to delete background image", "userId", currentUser.ID, "error", deleteErr)
		return nil, huma.Error500InternalServerError("failed to delete background image")
	}
	return h.refreshedUserOut(ctx, currentUser.ID)
}

func (h *AuthHandler) GetMyBackdrop(ctx context.Context, input *struct{}) (*GetMyBackdropOutput, error) {
	currentUser, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}

	data, mimeType, err := h.userService.GetBackdrop(ctx, currentUser.ID)
	if err != nil {
		return nil, handlerutil.APIError(err)
	}
	return &GetMyBackdropOutput{
		ContentType:         mimeType,
		CacheControl:        "private, max-age=31536000, immutable",
		XContentTypeOptions: "nosniff",
		Body:                data,
	}, nil
}

// refreshedUserOut drops the user from the token cache and returns the reloaded user.
func (h *AuthHandler) refreshedUserOut(ctx context.Context, userID string) (*handlerutil.Out[types.User], error) {
	h.authService.tokens.InvalidateUser(userID)

	updatedUser, err := h.userService.GetUser(ctx, userID)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to get user information")
	}

	out, err := h.userService.ToUserResponseDto(ctx, *updatedUser)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to map user")
	}

	return &handlerutil.Out[types.User]{
		Body: types.ApiResponse[types.User]{
			Success: true,
			Data:    out,
		},
	}, nil
}

func normalizeAvatarImage(data []byte, mimeType string) ([]byte, string) {
	const maxAvatarNormalizePixels = 16 * 1024 * 1024
	if mimeType != "image/png" {
		return data, mimeType
	}

	imageConfig, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || imageConfig.Width <= 0 || imageConfig.Height <= 0 {
		return data, mimeType
	}
	if imageConfig.Width > maxAvatarNormalizePixels/imageConfig.Height {
		return data, mimeType
	}

	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || imageHasTransparency(img) {
		return data, mimeType
	}

	var out bytes.Buffer
	if encodeErr := jpeg.Encode(&out, img, &jpeg.Options{Quality: 92}); encodeErr != nil {
		return data, mimeType
	}
	if out.Len() == 0 || out.Len() >= len(data) {
		return data, mimeType
	}

	return out.Bytes(), "image/jpeg"
}

func imageHasTransparency(img image.Image) bool {
	if opaque, ok := img.(interface{ Opaque() bool }); ok {
		return !opaque.Opaque()
	}
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			_, _, _, alpha := img.At(x, y).RGBA()
			if alpha != 0xffff {
				return true
			}
		}
	}
	return false
}

func parseSecurityRequirements(api huma.API, ctx operationProvider) securityRequirements {
	reqs := securityRequirements{}
	if ctx.Operation() == nil {
		return reqs
	}

	security := ctx.Operation().Security
	if security == nil && api != nil && api.OpenAPI() != nil {
		security = api.OpenAPI().Security
	}
	if len(security) == 0 {
		return reqs
	}

	optional := false
	for _, secReq := range security {
		if len(secReq) == 0 {
			optional = true
			continue
		}
		if _, ok := secReq["BearerAuth"]; ok {
			reqs.bearerAuth = true
		}
		if _, ok := secReq["ApiKeyAuth"]; ok {
			reqs.apiKeyAuth = true
		}
	}

	reqs.isRequired = !optional && (reqs.bearerAuth || reqs.apiKeyAuth)

	return reqs
}

func tryBearerAuth(ctx huma.Context, authService *AuthService) (*userInternal.User, string, string, error) {
	token, fromCookie := extractBearerToken(ctx)
	if token == "" {
		return nil, "", "", nil
	}
	return kit.Ternary(fromCookie, authService.VerifyBrowserToken, authService.VerifyToken)(ctx.Context(), token)
}

func tryEnvironmentAccessTokenAuth(ctx huma.Context, resolver EnvironmentAccessTokenResolver, token string) (*userInternal.User, *environmentInternal.Environment, bool) {
	if resolver == nil || strings.TrimSpace(token) == "" {
		return nil, nil, false
	}

	env, err := resolver.ResolveEnvironmentByAccessToken(ctx.Context(), token)
	if err != nil || env == nil {
		return nil, nil, false
	}

	return createEnvironmentUser(env), env, true
}

func createAgentSudoUser() *userInternal.User {
	return &userInternal.User{
		ID:       "agent",
		Email:    new("agent@getarcane.app"),
		Username: "agent",
	}
}

func applyProxiedIconCatalog(ctx huma.Context, authenticatedUser *userInternal.User) {
	if authenticatedUser == nil {
		return
	}
	catalog := strings.TrimSpace(ctx.Header(middleware.HeaderIconCatalog))
	if catalog == "" {
		return
	}
	authenticatedUser.Preferences.IconCatalog = &catalog
}

func environmentAuthContext(ctx huma.Context, user *userInternal.User, env *environmentInternal.Environment) huma.Context {
	applyProxiedIconCatalog(ctx, user)
	authenticated := setUserInContext(ctx.Context(), user, authz.EnvironmentPermissionSet(env.ID))
	return huma.WithContext(ctx, context.WithValue(authenticated, middleware.ContextKeyEnvironmentTokenHash, kit.SHA256Hex(kit.FromPtr(env.AccessToken))))
}

func createEnvironmentUser(env *environmentInternal.Environment) *userInternal.User {
	return &userInternal.User{
		ID:       "environment:" + env.ID,
		Username: env.Name,
	}
}

func NewHumaMiddleware(p HumaMiddlewareParams) func(
	ctx huma.Context,
	next func(
		huma.Context,
	),
) {
	return func(ctx huma.Context, next func(huma.Context)) {
		ctx = huma.WithContext(ctx, context.WithValue(ctx.Context(), middleware.ContextKeyRemoteAddr, ctx.RemoteAddr()))
		// In-process plugin requests carry a restricted copy of the caller's grants.
		if target, internal := ctx.Context().Value(middleware.ContextKeyPluginOperation).(string); internal {
			if _, ok := middleware.PermissionsFromContext(ctx.Context()); !ok || target == "" || target != ctx.Operation().OperationID {
				_ = huma.WriteErr(p.API, ctx, http.StatusForbidden, "invalid plugin operation")
				return
			}
			next(ctx)
			return
		}
		if _, ownAccess := kit.FromPtr(ctx.Operation()).Metadata[authz.MetaAccess]; ownAccess {
			next(ctx)
			return
		}
		if newCtx, ok := tryAgentAuth(ctx, p.Config); ok {
			next(newCtx)
			return
		}

		reqs := parseSecurityRequirements(p.API, ctx)
		if !reqs.isRequired {
			// Public routes (e.g. logout) still learn who the caller is when a
			// valid bearer token is present, but never fail the request.
			if authenticatedUser, sessionID, sessionSource, err := tryBearerAuth(ctx, p.AuthService); err == nil && authenticatedUser != nil &&
				p.AuthService.RequirePasswordChanged(authenticatedUser, kit.FromPtr(ctx.Operation()).OperationID) == nil {
				newCtx := setUserInContext(ctx.Context(), authenticatedUser, resolveUserPermissions(ctx.Context(), p.PermResolver, authenticatedUser))
				newCtx = context.WithValue(newCtx, middleware.ContextKeyCurrentSessionID, sessionID)
				newCtx = context.WithValue(newCtx, middleware.ContextKeyCurrentSessionSource, sessionSource)
				ctx = huma.WithContext(ctx, newCtx)
			}
			next(ctx)
			return
		}

		if reqs.apiKeyAuth && ctx.Header(middleware.HeaderApiKey) != "" {
			handleApiKeyAuth(p.API, ctx, p.AuthService, p.APIKeyService, p.PermResolver, p.EnvTokenResolver, reqs.bearerAuth, next)
			return
		}

		if authenticatedUser, env, ok := tryEnvironmentAccessTokenAuth(ctx, p.EnvTokenResolver, ctx.Header(middleware.HeaderAgentToken)); ok {
			next(environmentAuthContext(ctx, authenticatedUser, env))
			return
		}

		if reqs.bearerAuth {
			nextCtx, handled := handleBearerAuth(p.API, ctx, p.AuthService, p.PermResolver)
			if handled {
				if nextCtx != nil {
					next(nextCtx)
				}
				return
			}
		}

		_ = huma.WriteErr(p.API, ctx, http.StatusUnauthorized, "Unauthorized: valid authentication required")
	}
}

func tryAgentAuth(ctx huma.Context, cfg *config.Config) (huma.Context, bool) {
	if !cfg.AgentEnabled {
		return ctx, false
	}
	if !AgentTokenMatches(ctx.Header(middleware.HeaderAgentToken), cfg.AgentToken) &&
		!AgentTokenMatches(ctx.Header(middleware.HeaderApiKey), cfg.AgentToken) {
		return ctx, false
	}
	authenticatedUser := createAgentSudoUser()
	applyProxiedIconCatalog(ctx, authenticatedUser)
	authCtx := setUserInContext(ctx.Context(), authenticatedUser, agentPermissions(ctx.Context(), ctx.Header(middleware.HeaderForwardedPermissions)))
	// Identity only: permissions still come from agentPermissions above.
	authCtx = activity.WithProxyInitiator(authCtx, authenticatedUser.ID, types.Actor{
		ID:          strings.TrimSpace(ctx.Header(middleware.HeaderUpdateInitiatorID)),
		Username:    strings.TrimSpace(ctx.Header(middleware.HeaderUpdateInitiatorName)),
		DisplayName: kit.NonZeroPtr(strings.TrimSpace(ctx.Header(middleware.HeaderUpdateInitiatorDisplayName))),
	})
	return huma.WithContext(ctx, authCtx), true
}

func handleApiKeyAuth(
	api huma.API,
	ctx huma.Context,
	authService *AuthService,
	apiKeyService *apikeyInternal.ApiKeyService,
	permResolver PermissionResolver,
	envTokenResolver EnvironmentAccessTokenResolver,
	allowBearerFallback bool,
	next func(
		huma.Context,
	),
) {
	if authenticatedUser, key, err := apiKeyService.ValidateApiKeyWithID(ctx.Context(), ctx.Header(middleware.HeaderApiKey)); err == nil && authenticatedUser != nil {
		// Personal keys inherit the owner's role permissions (same resolution
		// as session auth); scoped keys are limited to their own grants.
		var ps *authz.PermissionSet
		if key.Kind == apikeyInternal.ApiKeyKindPersonal {
			ps = resolveUserPermissions(ctx.Context(), permResolver, authenticatedUser)
		} else if permResolver != nil && key.ID != "" {
			if ps, err = permResolver.ResolveApiKeyPermissions(ctx.Context(), key.ID); err != nil {
				slog.WarnContext(ctx.Context(), "failed to resolve api key permissions", "error", err, "apiKeyId", key.ID)
				ps = nil
			}
		}
		newCtx := setUserInContext(ctx.Context(), authenticatedUser, ps)
		newCtx = context.WithValue(newCtx, middleware.ContextKeyApiKeyID, key.ID)
		next(huma.WithContext(ctx, newCtx))
		return
	}
	if authenticatedUser, env, ok := tryEnvironmentAccessTokenAuth(ctx, envTokenResolver, ctx.Header(middleware.HeaderApiKey)); ok {
		if token, _ := extractBearerToken(ctx); allowBearerFallback && token != "" {
			nextCtx, handled := handleBearerAuth(api, ctx, authService, permResolver)
			if handled {
				if nextCtx != nil {
					next(nextCtx)
				}
				return
			}
		}
		next(environmentAuthContext(ctx, authenticatedUser, env))
		return
	}
	_ = huma.WriteErr(api, ctx, http.StatusUnauthorized, "Unauthorized: invalid API key")
}

func handleBearerAuth(api huma.API, ctx huma.Context, authService *AuthService, permResolver PermissionResolver) (huma.Context, bool) {
	authenticatedUser, sessionID, sessionSource, err := tryBearerAuth(ctx, authService)
	if err == nil && authenticatedUser != nil {
		if gateErr := authService.RequirePasswordChanged(authenticatedUser, kit.FromPtr(ctx.Operation()).OperationID); gateErr != nil {
			_ = huma.WriteErr(api, ctx, http.StatusForbidden, gateErr.Error())
			return nil, true
		}
		ps := resolveUserPermissions(ctx.Context(), permResolver, authenticatedUser)
		newCtx := setUserInContext(ctx.Context(), authenticatedUser, ps)
		newCtx = context.WithValue(newCtx, middleware.ContextKeyCurrentSessionID, sessionID)
		newCtx = context.WithValue(newCtx, middleware.ContextKeyCurrentSessionSource, sessionSource)
		return huma.WithContext(ctx, newCtx), true
	}
	if errors.Is(err, common.ErrTokenVersionMismatch) {
		_ = huma.WriteErr(api, ctx, http.StatusUnauthorized, "Application has been updated. Refreshing session.")
		return nil, true
	}
	if errors.Is(err, common.ErrSessionRevoked) || errors.Is(err, common.ErrTokenValidation) {
		for _, cookieHeader := range cookie.BuildClearTokenCookieStringsFor(cookie.SecureCookieFromContext(ctx.Context())) {
			ctx.AppendHeader("Set-Cookie", cookieHeader)
		}
		_ = huma.WriteErr(api, ctx, http.StatusUnauthorized, "Session expired. Please log in again.")
		return nil, true
	}
	return nil, false
}

func resolveUserPermissions(ctx context.Context, permResolver PermissionResolver, authenticatedUser *userInternal.User) *authz.PermissionSet {
	if permResolver == nil || authenticatedUser == nil {
		return nil
	}
	ps, err := permResolver.ResolvePermissions(ctx, authenticatedUser.ID)
	if err != nil {
		slog.WarnContext(ctx, "failed to resolve user permissions", "error", err, "userId", authenticatedUser.ID)
		return nil
	}
	return ps
}

func extractBearerToken(ctx huma.Context) (string, bool) {
	authHeader := ctx.Header("Authorization")
	if len(authHeader) > 7 && strings.ToLower(authHeader[:7]) == "bearer " {
		return authHeader[7:], false
	}

	if cookieHeader := ctx.Header("Cookie"); cookieHeader != "" {
		if token, err := cookie.GetTokenCookie(&http.Request{Header: http.Header{"Cookie": []string{cookieHeader}}}); err == nil {
			return token, true
		}
	}

	return "", false
}

func setUserInContext(ctx context.Context, authenticatedUser *userInternal.User, ps *authz.PermissionSet) context.Context {
	if ps == nil {
		ps = authz.NewPermissionSet()
	}
	ctx = context.WithValue(ctx, middleware.ContextKeyUserID, authenticatedUser.ID)
	ctx = context.WithValue(ctx, types.CurrentUserContextKey{}, authenticatedUser)
	ctx = context.WithValue(ctx, middleware.ContextKeyUserPermissions, ps)
	ctx = context.WithValue(ctx, middleware.ContextKeyIsServiceAccount, authenticatedUser.IsServiceAccount)
	return ctx
}

func NewAuthMiddleware(authService *AuthService, cfg *config.Config) *AuthMiddleware {
	return &AuthMiddleware{
		authService: authService,
		cfg:         cfg,
		options:     AuthOptions{},
	}
}

func (m *AuthMiddleware) WithApiKeyValidator(validator ApiKeyValidator) *AuthMiddleware {
	clone := *m
	clone.apiKeyValidator = validator
	return &clone
}

func (m *AuthMiddleware) WithEnvironmentAccessTokenResolver(resolver EnvironmentAccessTokenResolver) *AuthMiddleware {
	clone := *m
	clone.envTokenResolver = resolver
	return &clone
}

func (m *AuthMiddleware) WithPermissionResolver(resolver PermissionResolver) *AuthMiddleware {
	clone := *m
	clone.roleResolver = resolver
	return &clone
}

func (m *AuthMiddleware) WithAdminNotRequired() *AuthMiddleware {
	clone := *m
	clone.options.AdminRequired = false
	return &clone
}

func (m *AuthMiddleware) WithAdminRequired() *AuthMiddleware {
	clone := *m
	clone.options.AdminRequired = true
	return &clone
}

func (m *AuthMiddleware) Add() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			reqCtx := c.Request().Context()
			if m.cfg.AgentEnabled {
				return m.agentAuth(reqCtx, c, next)
			}
			return m.managerAuth(reqCtx, c, next)
		}
	}
}

func (m *AuthMiddleware) agentAuth(ctx context.Context, c *echo.Context, next echo.HandlerFunc) error {
	if c.Request().Method == http.MethodOptions {
		return next(c)
	}

	req := c.Request()
	if AgentTokenMatches(req.Header.Get(middleware.HeaderAgentToken), m.cfg.AgentToken) ||
		AgentTokenMatches(req.Header.Get(middleware.HeaderApiKey), m.cfg.AgentToken) {
		ps := agentPermissions(ctx, req.Header.Get(middleware.HeaderForwardedPermissions))
		setAgentUser(c, ps)
		return m.authorizeAndContinue(c, next, ps)
	}

	slog.WarnContext(
		ctx, "Agent auth forbidden",
		"path", req.URL.Path,
		"method", req.Method,
		"hasAgentTokenHdr", req.Header.Get(middleware.HeaderAgentToken) != "",
		"agentTokenConfigSet", m.cfg.AgentToken != "",
	)
	return c.JSON(http.StatusForbidden, common.APIError{
		Code:    "FORBIDDEN",
		Message: "Invalid or missing agent token",
	})
}

func AgentTokenMatches(presented, configured string) bool {
	if presented == "" || configured == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(presented), []byte(configured)) == 1
}

func (m *AuthMiddleware) managerAuth(ctx context.Context, c *echo.Context, next echo.HandlerFunc) error {
	req := c.Request()
	if agentToken := req.Header.Get(middleware.HeaderAgentToken); agentToken != "" {
		if env, ok := m.resolveEnvironmentAccessToken(ctx, agentToken).Get(); ok {
			ps := environmentScoped(c, env)
			return m.authorizeAndContinue(c, next, ps)
		}
	}

	if apiKey := req.Header.Get(middleware.HeaderApiKey); apiKey != "" {
		return m.apiKeyHeaderAuth(ctx, c, next, apiKey)
	}

	token, hasBearer := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	if !hasBearer {
		token, _ = cookie.GetTokenCookie(req)
	}
	if token == "" {
		if m.options.SuccessOptional {
			return next(c)
		}
		return c.JSON(http.StatusUnauthorized, common.APIError{
			Code:    common.APIErrorCodeUnauthorized,
			Message: "Authentication required",
		})
	}

	verify := kit.Ternary(hasBearer, m.authService.VerifyToken, m.authService.VerifyBrowserToken)
	authenticatedUser, sessionID, sessionSource, err := verify(ctx, token)
	if err != nil {
		if errors.Is(err, common.ErrTokenVersionMismatch) {
			return c.JSON(http.StatusUnauthorized, common.APIError{
				Code:    common.APIErrorCodeUnauthorized,
				Message: "Application has been updated. Refreshing session.",
			})
		}

		if errors.Is(err, common.ErrSessionRevoked) || errors.Is(err, common.ErrTokenValidation) {
			cookie.ClearTokenCookie(c.Response(), req)
			return c.JSON(http.StatusUnauthorized, common.APIError{
				Code:    common.APIErrorCodeUnauthorized,
				Message: "Session expired. Please log in again.",
			})
		}

		if m.options.SuccessOptional {
			return next(c)
		}
		return c.JSON(http.StatusUnauthorized, common.APIError{
			Code:    common.APIErrorCodeUnauthorized,
			Message: "Invalid or expired token",
		})
	}

	if gateErr := m.authService.RequirePasswordChanged(authenticatedUser, ""); gateErr != nil {
		return c.JSON(http.StatusForbidden, common.APIError{
			Code:    common.APIErrorCodePasswordChangeRequired,
			Message: gateErr.Error(),
		})
	}

	ps := m.resolvePermissionsOrDeny(ctx, authenticatedUser)
	c.Set(string(middleware.ContextKeyUserID), authenticatedUser.ID)
	c.Set(string(middleware.ContextKeyCurrentUser), authenticatedUser)
	c.Set(string(middleware.ContextKeyCurrentSessionID), sessionID)
	c.Set(string(middleware.ContextKeyCurrentSessionSource), sessionSource)
	c.Set(string(middleware.ContextKeyUserPermissions), ps)
	return m.authorizeAndContinue(c, next, ps)
}

func (m *AuthMiddleware) apiKeyHeaderAuth(ctx context.Context, c *echo.Context, next echo.HandlerFunc, apiKey string) error {
	authenticatedUser, key, err := m.apiKeyValidator.ValidateApiKeyWithID(ctx, apiKey)
	if err == nil && authenticatedUser != nil {
		// Personal keys inherit the owner's role permissions (same
		// resolution as session auth); scoped keys use their own grants.
		var ps *authz.PermissionSet
		// Falling back to the owner's role permissions would defeat per-key
		// scoping, so scoped-key resolution failures are explicitly denied.
		switch {
		case key.Kind == apikeyInternal.ApiKeyKindPersonal:
			ps = m.resolvePermissionsOrDeny(ctx, authenticatedUser)
		case key.ID == "":
			ps = authz.NewPermissionSet()
		default:
			if ps, err = m.roleResolver.ResolveApiKeyPermissions(ctx, key.ID); err != nil || ps == nil {
				slog.WarnContext(ctx, "failed to resolve api key permissions for Echo auth", "error", err)
				ps = authz.NewPermissionSet()
			}
		}
		c.Set(string(middleware.ContextKeyUserID), authenticatedUser.ID)
		c.Set(string(middleware.ContextKeyCurrentUser), authenticatedUser)
		c.Set(string(middleware.ContextKeyUserPermissions), ps)
		c.Set(string(middleware.ContextKeyAuthMethod), "api_key")
		return m.authorizeAndContinue(c, next, ps)
	}
	if env, ok := m.resolveEnvironmentAccessToken(ctx, apiKey).Get(); ok {
		ps := environmentScoped(c, env)
		return m.authorizeAndContinue(c, next, ps)
	}
	return c.JSON(http.StatusUnauthorized, common.APIError{
		Code:    common.APIErrorCodeUnauthorized,
		Message: "Invalid or expired API key",
	})
}

func (m *AuthMiddleware) authorizeAndContinue(c *echo.Context, next echo.HandlerFunc, ps *authz.PermissionSet) error {
	if m.options.AdminRequired && !ps.IsGlobalAdmin() {
		return c.JSON(http.StatusForbidden, common.APIError{
			Code:    "FORBIDDEN",
			Message: "You don't have permission to access this resource",
		})
	}
	c.SetRequest(c.Request().WithContext(context.WithValue(c.Request().Context(), middleware.ContextKeyUserPermissions, ps)))
	return next(c)
}

func (m *AuthMiddleware) resolvePermissionsOrDeny(ctx context.Context, authenticatedUser *userInternal.User) *authz.PermissionSet {
	if authenticatedUser == nil {
		return authz.NewPermissionSet()
	}
	ps, err := m.roleResolver.ResolvePermissions(ctx, authenticatedUser.ID)
	if err != nil || ps == nil {
		slog.WarnContext(ctx, "failed to resolve user permissions for Echo auth", "error", err)
		return authz.NewPermissionSet()
	}
	return ps
}

func (m *AuthMiddleware) resolveEnvironmentAccessToken(ctx context.Context, token string) kit.Option[*environmentInternal.Environment] {
	env, err := m.envTokenResolver.ResolveEnvironmentByAccessToken(ctx, token)
	if err != nil || env == nil {
		return kit.None[*environmentInternal.Environment]()
	}

	return kit.Some(env)
}

func setAgentUser(c *echo.Context, ps *authz.PermissionSet) {
	agentUser := createAgentSudoUser()
	c.Set(string(middleware.ContextKeyUserID), agentUser.ID)
	c.Set(string(middleware.ContextKeyCurrentUser), agentUser)
	c.Set(string(middleware.ContextKeyUserPermissions), ps)
	c.Set(string(middleware.ContextKeyAuthMethod), "agent_token")
}

func agentPermissions(ctx context.Context, forwarded string) *authz.PermissionSet {
	if forwarded == "" {
		return authz.SudoPermissionSet()
	}
	var perms authz.ForwardedPermissions
	if err := json.Unmarshal([]byte(forwarded), &perms); err != nil {
		slog.WarnContext(ctx, "Rejecting malformed forwarded permissions", "error", err)
		return authz.NewPermissionSet()
	}
	return perms.PermissionSet(types.LocalDockerEnvironmentID)
}

func environmentScoped(c *echo.Context, env *environmentInternal.Environment) *authz.PermissionSet {
	envUser := createEnvironmentUser(env)
	c.Set(string(middleware.ContextKeyUserID), envUser.ID)
	c.Set(string(middleware.ContextKeyCurrentUser), envUser)
	ps := authz.EnvironmentPermissionSet(env.ID)
	c.Set(string(middleware.ContextKeyUserPermissions), ps)
	c.Set(string(middleware.ContextKeyAuthMethod), "environment_access_token")
	return ps
}
