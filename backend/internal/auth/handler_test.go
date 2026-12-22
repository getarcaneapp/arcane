package auth

import (
	"bytes"
	"context"
	"crypto/mldsa"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/go-openapi/testify/v2/require"
	"github.com/labstack/echo/v5"
	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwt"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	kit "kit.getarcane.app"

	apikeyInternal "getarcane.dev/arcane/v3/internal/apikey"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/middleware"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/cookie"
	"getarcane.dev/types/v3"
)

type (
	secureInput struct{}

	secureOutput struct {
		Body struct {
			UserID string `json:"userId"`
		} `json:"body"`
	}

	testEnvironmentAccessResolver struct {
		env *environmentInternal.Environment
	}

	staticPermissionResolver struct {
		ps *authz.PermissionSet
	}

	testOperationProvider struct {
		operation *huma.Operation
	}

	testEnvironmentTokenResolver struct {
		env *environmentInternal.Environment
	}

	testApiKeyValidator struct {
		user *userInternal.User
		key  *apikeyInternal.ApiKey
	}

	testPermissionResolver struct{}
)

var ErrInvalidEnvironmentAccessTokenForTest = context.Canceled

func TestNewHumaMiddleware_AcceptsEnvironmentAccessTokenViaAPIKey(t *testing.T) {
	token := "env-access-token"
	router := echo.New()
	apiGroup := router.Group("/api")

	humaConfig := huma.DefaultConfig("test", "1.0.0")
	humaConfig.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"ApiKeyAuth": {
			Type: "apiKey",
			In:   "header",
			Name: "X-API-Key",
		},
	}

	api := humaecho.NewWithGroup(router, apiGroup, humaConfig)
	api.UseMiddleware(NewHumaMiddleware(HumaMiddlewareParams{
		API:         api,
		AuthService: &AuthService{},
		EnvTokenResolver: testEnvironmentAccessResolver{
			env: &environmentInternal.Environment{
				ID:          "env-self",
				Name:        "Self Target",
				AccessToken: &token,
			},
		},
		Config: &config.Config{},
	}))

	huma.Register(api, huma.Operation{
		OperationID: "secure",
		Method:      http.MethodGet,
		Path:        "/secure",
		Security:    []map[string][]string{{"ApiKeyAuth": {}}},
	}, func(ctx context.Context, _ *secureInput) (*secureOutput, error) {
		localUser, ok := userInternal.CurrentUserFromContext(ctx)
		require.True(t, ok)
		require.Equal(t, "environment:env-self", localUser.ID)
		require.Equal(t, kit.SHA256Hex(token), ctx.Value(middleware.ContextKeyEnvironmentTokenHash))
		require.Equal(t, "Self Target", localUser.Username)

		ps, ok := middleware.PermissionsFromContext(ctx)
		require.True(t, ok)
		require.True(t, ps.Allows(authz.PermContainersStart, "env-self"))
		require.False(t, ps.Allows(authz.PermContainersStart, "env-other"))
		require.False(t, ps.Allows(authz.PermUsersList, ""))
		require.False(t, ps.IsGlobalAdmin())

		resp := &secureOutput{}
		resp.Body.UserID = localUser.ID
		return resp, nil
	})

	req := httptest.NewRequest(http.MethodGet, "/api/secure", http.NoBody)
	req.Header.Set("X-API-Key", token)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "environment:env-self")
}

func TestNewHumaMiddleware_UsesBearerWhenLoopbackProxySendsEnvironmentAccessToken(t *testing.T) {
	db := setupAuthMiddlewareTestDB(t)
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	sessionSvc := sessionInternal.NewSessionService(db)

	signingKey := newTestSigningKey()
	authSvc := NewAuthService(AuthServiceParams{
		TokenCache:     NewTokenCache(),
		UserService:    userSvc,
		SessionService: sessionSvc,
		Config:         &config.Config{JWTRefreshExpiry: 24 * time.Hour},
	}).WithSigningKey(signingKey)
	bearerToken := mintHumaMiddlewareTestToken(t, userSvc, sessionSvc, signingKey, "u-loopback")

	ps := authz.NewPermissionSet()
	ps.AddEnv("0", authz.PermContainersStart)

	envToken := "remote-env-access-token"
	router := echo.New()
	apiGroup := router.Group("/api")

	humaConfig := huma.DefaultConfig("test", "1.0.0")
	humaConfig.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"BearerAuth": {Type: "http", Scheme: "bearer"},
		"ApiKeyAuth": {Type: "apiKey", In: "header", Name: "X-API-Key"},
	}

	api := humaecho.NewWithGroup(router, apiGroup, humaConfig)
	api.UseMiddleware(NewHumaMiddleware(HumaMiddlewareParams{
		API:          api,
		AuthService:  authSvc,
		PermResolver: staticPermissionResolver{ps: ps},
		EnvTokenResolver: testEnvironmentAccessResolver{
			env: &environmentInternal.Environment{
				ID:          "remote-env",
				Name:        "Remote Env",
				AccessToken: &envToken,
			},
		},
		Config: &config.Config{},
	}))

	huma.Register(api, huma.Operation{
		OperationID: "loopback-start",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/containers/{cid}/start",
		Security: []map[string][]string{
			{"BearerAuth": {}},
			{"ApiKeyAuth": {}},
		},
		Middlewares: middleware.RequirePermission(api, authz.PermContainersStart),
	}, func(ctx context.Context, _ *struct {
		ID  string `path:"id"`
		CID string `path:"cid"`
	},
	) (*secureOutput, error) {
		localUser, ok := userInternal.CurrentUserFromContext(ctx)
		require.True(t, ok)
		require.Equal(t, "u-loopback", localUser.ID)

		resp := &secureOutput{}
		resp.Body.UserID = localUser.ID
		return resp, nil
	})

	req := httptest.NewRequest(http.MethodPost, "/api/agents/0/containers/c/start", http.NoBody)
	req.Header.Set("Authorization", "Bearer "+bearerToken)
	req.Header.Set("X-API-Key", envToken)
	req.Header.Set("X-Arcane-Agent-Token", envToken)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "u-loopback")
}

func TestNewHumaMiddleware_RejectsApiKeyOnBearerOnlyOperation(t *testing.T) {
	router := echo.New()
	apiGroup := router.Group("/api")

	humaConfig := huma.DefaultConfig("test", "1.0.0")
	humaConfig.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"BearerAuth": {Type: "http", Scheme: "bearer"},
		"ApiKeyAuth": {Type: "apiKey", In: "header", Name: "X-API-Key"},
	}

	api := humaecho.NewWithGroup(router, apiGroup, humaConfig)
	api.UseMiddleware(NewHumaMiddleware(HumaMiddlewareParams{
		API:         api,
		AuthService: &AuthService{},
		Config:      &config.Config{},
	}))

	huma.Register(api, huma.Operation{
		OperationID: "bearer-only",
		Method:      http.MethodPost,
		Path:        "/bearer-only",
		Security:    []map[string][]string{{"BearerAuth": {}}},
	}, func(ctx context.Context, _ *secureInput) (*secureOutput, error) {
		require.FailNow(t, "handler must not be reached with API key auth")
		return &secureOutput{}, nil
	})

	req := httptest.NewRequest(http.MethodPost, "/api/bearer-only", http.NoBody)
	req.Header.Set("X-API-Key", "arc_whatever-valid-or-not-never-consulted")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestParseSecurityRequirements(t *testing.T) {
	router := echo.New()
	apiGroup := router.Group("/api")
	humaConfig := huma.DefaultConfig("test", "1.0.0")
	humaConfig.Security = []map[string][]string{
		{"BearerAuth": {}},
		{"ApiKeyAuth": {}},
	}
	api := humaecho.NewWithGroup(router, apiGroup, humaConfig)

	testCases := []struct {
		name     string
		security []map[string][]string
		expected securityRequirements
	}{
		{
			name:     "nil operation security inherits top-level auth",
			security: nil,
			expected: securityRequirements{
				isRequired: true,
				bearerAuth: true,
				apiKeyAuth: true,
			},
		},
		{
			name:     "explicit empty security stays public",
			security: []map[string][]string{},
			expected: securityRequirements{},
		},
		{
			name: "explicit dual auth stays protected",
			security: []map[string][]string{
				{"BearerAuth": {}},
				{"ApiKeyAuth": {}},
			},
			expected: securityRequirements{
				isRequired: true,
				bearerAuth: true,
				apiKeyAuth: true,
			},
		},
		{
			name: "explicit api key auth stays api-key-only",
			security: []map[string][]string{
				{"ApiKeyAuth": {}},
			},
			expected: securityRequirements{
				isRequired: true,
				apiKeyAuth: true,
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			require.Equal(t, testCase.expected, parseSecurityRequirements(api, testOperationProvider{
				operation: &huma.Operation{Security: testCase.security},
			}))
		})
	}
}

func TestNewHumaMiddleware_OpportunisticAuthOnPublicRoute(t *testing.T) {
	db := setupAuthMiddlewareTestDB(t)
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	sessionSvc := sessionInternal.NewSessionService(db)

	signingKey := newTestSigningKey()
	cfg := &config.Config{JWTRefreshExpiry: 24 * time.Hour}
	authSvc := NewAuthService(AuthServiceParams{
		TokenCache:     NewTokenCache(),
		UserService:    userSvc,
		SessionService: sessionSvc,
		Config:         cfg,
	}).WithSigningKey(signingKey)

	_, err := userSvc.CreateUser(t.Context(), &userInternal.User{
		ID:       "u-logout",
		Username: "logouttest",
	})
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	localSession, _, err := sessionSvc.CreateSession(t.Context(), "u-logout", exp, types.SessionMeta{})
	require.NoError(t, err)

	claims := map[string]any{
		"jti":      "u-logout",
		"sub":      "access",
		"iat":      time.Now().Unix(),
		"exp":      exp.Unix(),
		"sid":      localSession.ID,
		"user_id":  "u-logout",
		"username": "logouttest",
		"roles":    []string{"user"},
	}
	token := signJWXToken(t, signingKey, claims)

	router := echo.New()
	apiGroup := router.Group("/api")
	humaConfig := huma.DefaultConfig("test", "1.0.0")
	humaConfig.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"BearerAuth": {Type: "http", Scheme: "bearer"},
	}
	api := humaecho.NewWithGroup(router, apiGroup, humaConfig)
	api.UseMiddleware(NewHumaMiddleware(HumaMiddlewareParams{
		API:         api,
		AuthService: authSvc,
		Config:      &config.Config{},
	}))

	var sawSessionID string
	huma.Register(api, huma.Operation{
		OperationID: "public-with-session",
		Method:      http.MethodPost,
		Path:        "/public",
		Security:    []map[string][]string{},
	}, func(ctx context.Context, _ *secureInput) (*secureOutput, error) {
		if sid, ok := middleware.GetCurrentSessionIDFromContext(ctx); ok {
			sawSessionID = sid
		}
		return &secureOutput{}, nil
	})

	t.Run("populates session ID when valid token presented", func(t *testing.T) {
		sawSessionID = ""
		req := httptest.NewRequest(http.MethodPost, "/api/public", http.NoBody)
		req.AddCookie(&http.Cookie{Name: cookie.InsecureTokenCookieName, Value: token})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, localSession.ID, sawSessionID)
	})

	t.Run("succeeds with no token", func(t *testing.T) {
		sawSessionID = ""
		req := httptest.NewRequest(http.MethodPost, "/api/public", http.NoBody)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Empty(t, sawSessionID)
	})

	t.Run("succeeds with invalid token (does not block)", func(t *testing.T) {
		sawSessionID = ""
		req := httptest.NewRequest(http.MethodPost, "/api/public", http.NoBody)
		req.Header.Set("Authorization", "Bearer not-a-valid-token")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Empty(t, sawSessionID)
	})
}

func TestNewHumaMiddleware_VersionMismatchIsRecoverable(t *testing.T) {
	db := setupAuthMiddlewareTestDB(t)
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	sessionSvc := sessionInternal.NewSessionService(db)

	signingKey := newTestSigningKey()
	browserSigningKey := bytes.Repeat([]byte{0x24}, browserSessionSigningKeySize)
	cfg := &config.Config{JWTRefreshExpiry: 24 * time.Hour}
	authSvc := NewAuthService(AuthServiceParams{
		TokenCache:     NewTokenCache(),
		UserService:    userSvc,
		SessionService: sessionSvc,
		Config:         cfg,
	}).WithSigningKey(signingKey)
	authSvc.browserSigningKey = browserSigningKey

	_, err := userSvc.CreateUser(t.Context(), &userInternal.User{
		ID:       "u-ver",
		Username: "vertest",
	})
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	localSession, _, err := sessionSvc.CreateSession(t.Context(), "u-ver", exp, types.SessionMeta{})
	require.NoError(t, err)

	// An empty appVersion omits the claim, which passes the version check (no pin).
	mintToken := func(appVersion string) string {
		builder := jwt.NewBuilder().
			JwtID("browser-"+appVersion).
			Subject(browserTokenSubject).
			IssuedAt(time.Now()).
			Expiration(exp).
			Claim(claimSessionID, localSession.ID).
			Claim(claimUserID, "u-ver")
		if appVersion != "" {
			builder.Claim(claimAppVersion, appVersion)
		}
		token, buildErr := builder.Build()
		require.NoError(t, buildErr)
		signed, buildErr := jwt.Sign(token, jwt.WithKey(jwa.HS512(), browserSigningKey))
		require.NoError(t, buildErr)
		return string(signed)
	}

	router := echo.New()
	apiGroup := router.Group("/api")
	humaConfig := huma.DefaultConfig("test", "1.0.0")
	humaConfig.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"BearerAuth": {Type: "http", Scheme: "bearer"},
	}
	api := humaecho.NewWithGroup(router, apiGroup, humaConfig)
	api.UseMiddleware(NewHumaMiddleware(HumaMiddlewareParams{
		API:         api,
		AuthService: authSvc,
		Config:      &config.Config{},
	}))

	huma.Register(api, huma.Operation{
		OperationID: "protected",
		Method:      http.MethodGet,
		Path:        "/protected",
		Security:    []map[string][]string{{"BearerAuth": {}}},
	}, func(_ context.Context, _ *secureInput) (*secureOutput, error) {
		return &secureOutput{}, nil
	})

	t.Run("version mismatch returns a recoverable 401 without clearing cookies", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/protected", http.NoBody)
		req.AddCookie(&http.Cookie{Name: cookie.InsecureTokenCookieName, Value: mintToken("v0.0.0-stale")})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		require.Equal(t, http.StatusUnauthorized, rec.Code)
		require.Contains(t, rec.Body.String(), "Application has been updated")
		// The frontend recovers via refresh; clearing the cookies here would log the
		// user out on every self-update.
		require.Empty(t, rec.Header().Values("Set-Cookie"))
	})

	t.Run("token without a version pin still authenticates", func(t *testing.T) {
		token := mintToken("")
		req := httptest.NewRequest(http.MethodGet, "/api/protected", http.NoBody)
		req.AddCookie(&http.Cookie{Name: cookie.InsecureTokenCookieName, Value: token})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)

		req = httptest.NewRequest(http.MethodGet, "/api/protected", http.NoBody)
		req.Header.Set("Authorization", "Bearer "+token)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusUnauthorized, rec.Code)
	})
}

func TestNewHumaMiddleware_AgentAuthAppliesForwardedIconCatalog(t *testing.T) {
	const agentToken = "agent-token"
	router := echo.New()
	apiGroup := router.Group("/api")

	humaConfig := huma.DefaultConfig("test", "1.0.0")
	humaConfig.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"ApiKeyAuth": {Type: "apiKey", In: "header", Name: "X-API-Key"},
	}

	api := humaecho.NewWithGroup(router, apiGroup, humaConfig)
	api.UseMiddleware(NewHumaMiddleware(HumaMiddlewareParams{
		API:         api,
		AuthService: &AuthService{},
		Config: &config.Config{
			AgentEnabled: true,
			AgentToken:   agentToken,
		},
	}))

	huma.Register(api, huma.Operation{
		OperationID: "secure-agent-icon-catalog",
		Method:      http.MethodGet,
		Path:        "/secure-agent-icon-catalog",
		Security:    []map[string][]string{{"ApiKeyAuth": {}}},
	}, func(ctx context.Context, _ *secureInput) (*secureOutput, error) {
		localUser, ok := userInternal.CurrentUserFromContext(ctx)
		require.True(t, ok)
		require.NotNil(t, localUser.Preferences.IconCatalog)
		require.Equal(t, "dashboard-icons", *localUser.Preferences.IconCatalog)

		resp := &secureOutput{}
		resp.Body.UserID = localUser.ID
		return resp, nil
	})

	req := httptest.NewRequest(http.MethodGet, "/api/secure-agent-icon-catalog", http.NoBody)
	req.Header.Set(middleware.HeaderAgentToken, agentToken)
	req.Header.Set(middleware.HeaderIconCatalog, "dashboard-icons")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
}

func (r testEnvironmentAccessResolver) ResolveEnvironmentByAccessToken(_ context.Context, token string) (*environmentInternal.Environment, error) {
	if r.env != nil && r.env.AccessToken != nil && *r.env.AccessToken == token {
		return r.env, nil
	}
	return nil, context.Canceled
}

func setupAuthMiddlewareTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}, &userInternal.User{}, &sessionInternal.UserSession{}))
	testDB := &database.DB{DB: db}
	t.Cleanup(func() { require.NoError(t, testDB.Close()) })
	return testDB
}

func mintHumaMiddlewareTestToken(t *testing.T, userSvc *userInternal.UserService, sessionSvc *sessionInternal.SessionService, signingKey *mldsa.PrivateKey, userID string) string {
	t.Helper()

	_, err := userSvc.CreateUser(t.Context(), &userInternal.User{
		ID:       userID,
		Username: userID,
	})
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	localSession, _, err := sessionSvc.CreateSession(t.Context(), userID, exp, types.SessionMeta{})
	require.NoError(t, err)

	claims := map[string]any{
		"jti":      userID,
		"sub":      "access",
		"iat":      time.Now().Unix(),
		"exp":      exp.Unix(),
		"sid":      localSession.ID,
		"user_id":  userID,
		"username": userID,
	}
	return signJWXToken(t, signingKey, claims)
}

func (r staticPermissionResolver) ResolvePermissions(_ context.Context, _ string) (*authz.PermissionSet, error) {
	return r.ps, nil
}

func (r staticPermissionResolver) ResolveApiKeyPermissions(_ context.Context, _ string) (*authz.PermissionSet, error) {
	return r.ps, nil
}

func (p testOperationProvider) Operation() *huma.Operation {
	return p.operation
}

func (r testEnvironmentTokenResolver) ResolveEnvironmentByAccessToken(_ context.Context, token string) (*environmentInternal.Environment, error) {
	if r.env != nil && r.env.AccessToken != nil && *r.env.AccessToken == token {
		return r.env, nil
	}
	return nil, ErrInvalidEnvironmentAccessTokenForTest
}

func (v testApiKeyValidator) ValidateApiKeyWithID(_ context.Context, rawKey string) (*userInternal.User, *apikeyInternal.ApiKey, error) {
	if rawKey == "valid-key" {
		return v.user, v.key, nil
	}
	return nil, nil, context.Canceled
}

func (testPermissionResolver) ResolvePermissions(_ context.Context, _ string) (*authz.PermissionSet, error) {
	ps := authz.NewPermissionSet()
	ps.AddGlobal("containers:list")
	return ps, nil
}

func (testPermissionResolver) ResolveApiKeyPermissions(_ context.Context, _ string) (*authz.PermissionSet, error) {
	ps := authz.NewPermissionSet()
	ps.AddGlobal("images:list")
	return ps, nil
}

func TestAuthMiddleware_ManagerAuthResolvesPermissionsByKeyKind(t *testing.T) {
	userID := "key-owner"
	owner := &userInternal.User{ID: userID, Username: "owner"}

	cases := []struct {
		name        string
		kind        string
		wantAllowed string
		wantDenied  string
	}{
		{name: "personal key inherits owner role permissions", kind: apikeyInternal.ApiKeyKindPersonal, wantAllowed: "containers:list", wantDenied: "images:list"},
		{name: "scoped key limited to its own grants", kind: apikeyInternal.ApiKeyKindScoped, wantAllowed: "images:list", wantDenied: "containers:list"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router := echo.New()
			router.Use(
				NewAuthMiddleware(nil, &config.Config{}).
					WithApiKeyValidator(testApiKeyValidator{
						user: owner,
						key:  &apikeyInternal.ApiKey{ID: "key-1", Kind: tc.kind, UserID: &userID},
					}).
					WithPermissionResolver(testPermissionResolver{}).
					Add(),
			)
			router.GET("/secure", func(c *echo.Context) error {
				ps, ok := c.Get("userPermissions").(*authz.PermissionSet)
				require.True(t, ok)
				require.True(t, ps.Allows(tc.wantAllowed, ""))
				require.False(t, ps.Allows(tc.wantDenied, ""))
				return c.JSON(http.StatusOK, map[string]any{"ok": true})
			})

			req := httptest.NewRequest(http.MethodGet, "/secure", http.NoBody)
			req.Header.Set("X-API-Key", "valid-key")
			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code)
		})
	}

	t.Run("browser cookie uses owner role permissions", func(t *testing.T) {
		ctx := t.Context()
		db := setupAuthMiddlewareTestDB(t)
		userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
			DB:                   db,
			RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
		})
		sessionSvc := sessionInternal.NewSessionService(db)
		settingsSvc, err := newSettingsServiceForAuthTest(t, ctx, db)
		require.NoError(t, err)
		authSvc := newTestAuthService(t)
		authSvc.userService = userSvc
		authSvc.settingsService = settingsSvc
		authSvc.sessionService = sessionSvc

		browserUser := &userInternal.User{ID: "browser-owner", Username: "browser-owner"}
		_, err = userSvc.CreateUser(ctx, browserUser)
		require.NoError(t, err)
		expiresAt := time.Now().Add(time.Hour)
		browserSession, refreshJTI, err := sessionSvc.CreateSession(ctx, browserUser.ID, expiresAt, types.SessionMeta{})
		require.NoError(t, err)
		tokenPair, err := authSvc.buildTokenPair(ctx, browserUser, browserSession, refreshJTI)
		require.NoError(t, err)

		router := echo.New()
		router.Use(
			NewAuthMiddleware(authSvc, &config.Config{}).
				WithPermissionResolver(testPermissionResolver{}).
				Add(),
		)
		router.GET("/secure", func(c *echo.Context) error {
			ps, ok := c.Get("userPermissions").(*authz.PermissionSet)
			require.True(t, ok)
			require.True(t, ps.Allows("containers:list", ""))
			return c.NoContent(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/secure", http.NoBody)
		req.Header.Set("Authorization", "Bearer "+tokenPair.BrowserToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusUnauthorized, rec.Code)

		req = httptest.NewRequest(http.MethodGet, "/secure", http.NoBody)
		req.AddCookie(&http.Cookie{Name: cookie.InsecureTokenCookieName, Value: tokenPair.BrowserToken})
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
	})
}

func TestAuthMiddleware_ManagerAuthEnvironmentAccessToken(t *testing.T) {
	token := "env-access-token"
	cases := []struct {
		name          string
		header        string
		adminRequired bool
		wantStatus    int
	}{
		{name: "agent token ordinary route", header: "X-Arcane-Agent-Token", wantStatus: http.StatusOK},
		{name: "API key ordinary route", header: "X-API-Key", wantStatus: http.StatusOK},
		{name: "agent token admin route", header: "X-Arcane-Agent-Token", adminRequired: true, wantStatus: http.StatusForbidden},
		{name: "API key admin route", header: "X-API-Key", adminRequired: true, wantStatus: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router := echo.New()
			authMiddleware := NewAuthMiddleware(nil, &config.Config{}).
				WithApiKeyValidator(testApiKeyValidator{}).
				WithEnvironmentAccessTokenResolver(testEnvironmentTokenResolver{
					env: &environmentInternal.Environment{
						ID:          "env-self",
						Name:        "Self Target",
						AccessToken: &token,
					},
				})
			if tc.adminRequired {
				authMiddleware = authMiddleware.WithAdminRequired()
			}
			router.Use(authMiddleware.Add())
			called := false
			router.GET("/secure", func(c *echo.Context) error {
				called = true
				currentUser := c.Get("currentUser")
				require.NotNil(t, currentUser)

				authenticatedUser, ok := currentUser.(*userInternal.User)
				require.True(t, ok)
				require.Equal(t, "environment:env-self", authenticatedUser.ID)
				require.Equal(t, "Self Target", authenticatedUser.Username)
				require.Equal(t, "environment_access_token", c.Get("authMethod"))

				ps, ok := c.Get("userPermissions").(*authz.PermissionSet)
				require.True(t, ok)
				require.True(t, ps.Allows(authz.PermContainersStart, "env-self"))
				require.False(t, ps.Allows(authz.PermContainersStart, "env-other"))
				require.False(t, ps.Allows(authz.PermUsersList, ""))
				require.False(t, ps.IsGlobalAdmin())

				return c.JSON(http.StatusOK, map[string]any{"userId": authenticatedUser.ID})
			})

			req := httptest.NewRequest(http.MethodGet, "/secure", http.NoBody)
			req.Header.Set(tc.header, token)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, tc.wantStatus, rec.Code)
			require.Equal(t, !tc.adminRequired, called)
			if tc.adminRequired {
				require.JSONEq(t, `{"statusCode":0,"code":"FORBIDDEN","message":"You don't have permission to access this resource"}`, rec.Body.String())
			} else {
				require.Contains(t, rec.Body.String(), "environment:env-self")
			}
		})
	}
}

func TestNewHumaMiddleware_AgentAuthUsesForwardedPermissions(t *testing.T) {
	const agentToken = "agent-token"
	tests := []struct {
		name       string
		token      string
		forwarded  string
		wantAllow  []string
		wantDeny   []string
		wantStatus int
		wantSudo   bool
	}{
		{name: "no header stays sudo", token: agentToken, wantStatus: http.StatusOK, wantSudo: true},
		{
			name:       "forwarded permissions replace sudo",
			token:      agentToken,
			forwarded:  `{"global":["users:list","bogus:perm"],"environment":["containers:start","users:create"]}`,
			wantStatus: http.StatusOK,
			wantAllow:  []string{authz.PermUsersList, authz.PermContainersStart},
			wantDeny:   []string{authz.PermUsersCreate, authz.PermContainersDelete},
		},
		{
			name:       "malformed header denies everything",
			token:      agentToken,
			forwarded:  `not-json`,
			wantStatus: http.StatusOK,
			wantDeny:   []string{authz.PermUsersList, authz.PermContainersStart},
		},
		{name: "header without agent token is ignored", forwarded: `{"global":["users:list"],"environment":[]}`, wantStatus: http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := echo.New()
			apiGroup := router.Group("/api")
			humaConfig := huma.DefaultConfig("test", "1.0.0")
			humaConfig.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
				"ApiKeyAuth": {Type: "apiKey", In: "header", Name: "X-API-Key"},
			}
			api := humaecho.NewWithGroup(router, apiGroup, humaConfig)
			api.UseMiddleware(NewHumaMiddleware(HumaMiddlewareParams{
				API:         api,
				AuthService: &AuthService{},
				Config: &config.Config{
					AgentEnabled: true,
					AgentToken:   agentToken,
				},
			}))

			var ps *authz.PermissionSet
			huma.Register(api, huma.Operation{
				OperationID: "secure-agent-forwarded-permissions",
				Method:      http.MethodGet,
				Path:        "/agents/{id}/forwarded",
				Security:    []map[string][]string{{"ApiKeyAuth": {}}},
			}, func(ctx context.Context, _ *struct {
				ID string `path:"id"`
			},
			) (*secureOutput, error) {
				ps, _ = middleware.PermissionsFromContext(ctx)
				return &secureOutput{}, nil
			})

			req := httptest.NewRequest(http.MethodGet, "/api/agents/0/forwarded", http.NoBody)
			if tt.token != "" {
				req.Header.Set(middleware.HeaderAgentToken, tt.token)
			}
			req.Header.Set(middleware.HeaderForwardedPermissions, tt.forwarded)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, tt.wantStatus, rec.Code)
			if tt.wantStatus != http.StatusOK {
				require.Nil(t, ps)
				return
			}
			require.Equal(t, tt.wantSudo, ps.Sudo)
			for _, perm := range tt.wantAllow {
				require.True(t, ps.Allows(perm, kit.Ternary(authz.IsEnvScoped(perm), types.LocalDockerEnvironmentID, "")), perm)
			}
			for _, perm := range tt.wantDeny {
				require.False(t, ps.Allows(perm, kit.Ternary(authz.IsEnvScoped(perm), types.LocalDockerEnvironmentID, "")), perm)
			}
		})
	}
}

func TestAuthMiddleware_AgentAuthUsesForwardedPermissions(t *testing.T) {
	const agentToken = "agent-token"
	admin := authz.NewPermissionSet()
	admin.AddGlobal(authz.AllPermissions()...)
	adminHeader, err := json.Marshal(admin.ForwardedPermissions("env-remote"))
	require.NoError(t, err)

	tests := []struct {
		name          string
		token         string
		forwarded     string
		wantStatus    int
		adminRequired bool
		wantSudo      bool
	}{
		{name: "no header stays sudo on admin route", token: agentToken, adminRequired: true, wantStatus: http.StatusOK, wantSudo: true},
		{name: "forwarded global admin passes admin route", token: agentToken, forwarded: string(adminHeader), adminRequired: true, wantStatus: http.StatusOK},
		{name: "forwarded non-admin is rejected on admin route", token: agentToken, forwarded: `{"global":["users:list"],"environment":[]}`, adminRequired: true, wantStatus: http.StatusForbidden},
		{name: "forwarded non-admin reaches ordinary route", token: agentToken, forwarded: `{"global":[],"environment":["containers:start"]}`, wantStatus: http.StatusOK},
		{name: "header without agent token is ignored", forwarded: string(adminHeader), wantStatus: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			authMiddleware := NewAuthMiddleware(nil, &config.Config{
				AgentEnabled: true,
				AgentToken:   agentToken,
			})
			if tt.adminRequired {
				authMiddleware = authMiddleware.WithAdminRequired()
			}
			router := echo.New()
			router.Use(authMiddleware.Add())
			var ps *authz.PermissionSet
			router.GET("/api/agents/0/secure", func(c *echo.Context) error {
				ps, _ = c.Get(string(middleware.ContextKeyUserPermissions)).(*authz.PermissionSet)
				return c.NoContent(http.StatusOK)
			})

			req := httptest.NewRequest(http.MethodGet, "/api/agents/0/secure", http.NoBody)
			if tt.token != "" {
				req.Header.Set(middleware.HeaderApiKey, tt.token)
			}
			req.Header.Set(middleware.HeaderForwardedPermissions, tt.forwarded)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, tt.wantStatus, rec.Code)
			if tt.wantStatus != http.StatusOK {
				require.Nil(t, ps)
				return
			}
			require.Equal(t, tt.wantSudo, ps.Sudo)
			require.True(t, ps.IsGlobalAdmin() || !tt.adminRequired)
		})
	}
}
