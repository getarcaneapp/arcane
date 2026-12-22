package federated

import (
	"context"
	"crypto/mldsa"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jws"
	"github.com/lestrrat-go/jwx/v4/jwt"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	authInternal "getarcane.dev/arcane/v3/internal/auth"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	groupInternal "getarcane.dev/arcane/v3/internal/group"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/oidc"
	"getarcane.dev/types/v3"
)

type (
	federatedTestIssuer struct {
		private   *mldsa.PrivateKey
		server    *httptest.Server
		IssuerURL string
		keyID     string
	}
)

func newFederatedTestIssuer(t *testing.T) *federatedTestIssuer {
	t.Helper()

	privateKey, err := mldsa.GenerateKey(mldsa.MLDSA87())
	require.NoError(t, err)

	issuer := &federatedTestIssuer{
		private: privateKey,
		keyID:   "federated-test-key",
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		if !assert.NoError(t, json.MarshalWrite(w, map[string]any{
			"issuer":                                issuer.IssuerURL,
			"jwks_uri":                              issuer.IssuerURL + "/jwks",
			"authorization_endpoint":                issuer.IssuerURL + "/authorize",
			"token_endpoint":                        issuer.IssuerURL + "/token",
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{jwa.MLDSA87().String()},
		})) {
			return
		}
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		pub := privateKey.PublicKey()
		if !assert.NoError(t, json.MarshalWrite(w, map[string]any{
			"keys": []map[string]any{
				{
					"kty": "AKP",
					"use": "sig",
					"kid": issuer.keyID,
					"alg": jwa.MLDSA87().String(),
					"pub": base64.RawURLEncoding.EncodeToString(pub.Bytes()),
				},
			},
		})) {
			return
		}
	})

	issuer.server = httptest.NewTLSServer(mux)
	issuer.IssuerURL = issuer.server.URL
	t.Cleanup(issuer.server.Close)

	return issuer
}

func (i *federatedTestIssuer) token(t *testing.T, subject string, audience []string) string {
	t.Helper()

	now := time.Now()
	token, err := jwt.NewBuilder().
		Issuer(i.IssuerURL).
		Subject(subject).
		Audience(audience).
		IssuedAt(now).
		NotBefore(now.Add(-time.Minute)).
		Expiration(now.Add(5 * time.Minute)).
		Build()
	require.NoError(t, err)
	headers := jws.NewHeaders()
	require.NoError(t, headers.Set(jws.KeyIDKey, i.keyID))
	signed, err := jwt.Sign(token, jwt.WithKey(jwa.MLDSA87(), i.private, jws.WithProtectedHeaders(headers)))
	require.NoError(t, err)
	return string(signed)
}

func setupFederatedCredentialServiceTestDB(t *testing.T) *database.DB {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&settingsInternal.SettingVariable{},
		&userInternal.User{},
		&sessionInternal.UserSession{},
		&roleInternal.Role{},
		&roleInternal.UserRoleAssignment{},
		&groupInternal.GroupMember{},
		&groupInternal.GroupRoleAssignment{},
		&FederatedCredential{},
		&FederatedTokenReplay{},
		&eventInternal.Event{},
	))

	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)

	return &database.DB{DB: db}
}

func setupFederatedCredentialService(t *testing.T, issuer *federatedTestIssuer) (*FederatedCredentialService, *authInternal.AuthService, *database.DB) {
	t.Helper()

	ctx := t.Context()
	db := setupFederatedCredentialServiceTestDB(t)
	roleSvc := roleInternal.NewRoleService(db)
	t.Cleanup(roleSvc.Stop)
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleSvc,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	t.Cleanup(userSvc.Stop)
	sessionSvc := sessionInternal.NewSessionService(db)
	settingsSvc, err := newSettingsServiceForTest(t, ctx, db)
	require.NoError(t, err)
	eventSvc := eventInternal.NewEventService(db, &config.Config{}, nil)
	signingKey, err := mldsa.GenerateKey(mldsa.MLDSA87())
	require.NoError(t, err)
	tokens := authInternal.NewTokenCache()
	t.Cleanup(tokens.Stop)
	authSvc := authInternal.NewAuthService(authInternal.AuthServiceParams{
		UserService:     userSvc,
		SettingsService: settingsSvc,
		EventService:    eventSvc,
		SessionService:  sessionSvc,
		RoleService:     roleSvc,
		TokenCache:      tokens,
		Config: &config.Config{
			JWTRefreshExpiry: 24 * time.Hour,
		},
	}).WithSigningKey(signingKey)

	keySetManager := oidc.NewKeySetManager(t.Context())
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), time.Second)
		defer cancel()
		require.NoError(t, keySetManager.Shutdown(shutdownCtx))
	})
	service := NewFederatedCredentialService(FederatedCredentialServiceParams{
		DB:              db,
		AuthService:     authSvc,
		TokenCache:      tokens,
		UserService:     userSvc,
		SettingsService: settingsSvc,
		EventService:    eventSvc,
		HTTPClient:      issuer.server.Client(),
		KeySetManager:   keySetManager,
		RoleService:     roleSvc,
	})

	viewerRole := roleInternal.Role{
		ID:          "role-federated-viewer",
		Name:        "Federated Viewer",
		Permissions: database.StringSlice{authz.PermProjectsList},
	}
	require.NoError(t, db.WithContext(ctx).Create(&viewerRole).Error)

	serviceUser := userInternal.User{
		ID:               "user-federated-service",
		Username:         "svc-federated-demo",
		IsServiceAccount: true,
	}
	require.NoError(t, db.WithContext(ctx).Create(&serviceUser).Error)
	require.NoError(t, db.WithContext(ctx).Create(&roleInternal.UserRoleAssignment{
		UserID: serviceUser.ID,
		RoleID: viewerRole.ID,
	}).Error)

	credential := FederatedCredential{
		ID:              "cred-github-actions",
		Name:            "GitHub Actions",
		Enabled:         true,
		IssuerURL:       issuer.IssuerURL,
		Audiences:       database.StringSlice{"arcane-ci"},
		SubjectClaim:    "sub",
		SubjectMatch:    "repo:getarcaneapp/arcane:*",
		MatchType:       types.FederatedMatchTypeGlob,
		RoleID:          viewerRole.ID,
		IdentityUserID:  serviceUser.ID,
		TokenTTLSeconds: 900,
	}
	require.NoError(t, db.WithContext(ctx).Create(&credential).Error)

	return service, authSvc, db
}

func TestFederatedCredentialServiceExchangeToken(t *testing.T) {
	issuer := newFederatedTestIssuer(t)
	service, authSvc, db := setupFederatedCredentialService(t, issuer)
	ctx := t.Context()

	tests := []struct {
		wantError func(error) bool
		name      string
		token     string
	}{
		{
			name:  "issues an Arcane bearer token for a matching issuer audience and subject",
			token: issuer.token(t, "repo:getarcaneapp/arcane:ref:refs/heads/main", []string{"arcane-ci"}),
		},
		{
			name:  "rejects audience mismatch",
			token: issuer.token(t, "repo:getarcaneapp/arcane:ref:refs/heads/main", []string{"other-audience"}),
			wantError: func(err error) bool {
				return errors.Is(err, common.ErrFederatedCredentialInvalidGrant)
			},
		},
		{
			name:  "rejects subject mismatch",
			token: issuer.token(t, "repo:other/repo:ref:refs/heads/main", []string{"arcane-ci"}),
			wantError: func(err error) bool {
				return errors.Is(err, common.ErrFederatedCredentialInvalidGrant)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := service.ExchangeToken(ctx, types.TokenExchangeRequest{
				GrantType:        types.TokenExchangeGrantType,
				SubjectToken:     tt.token,
				SubjectTokenType: types.SubjectTokenTypeJWT,
				Audience:         "https://arcane.example.com",
			})
			if tt.wantError != nil {
				require.Error(t, err)
				require.True(t, tt.wantError(err), "unexpected error: %v", err)
				require.Nil(t, resp)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, resp)
			require.Equal(t, "Bearer", resp.TokenType)
			require.Equal(t, types.IssuedTokenTypeAccessToken, resp.IssuedTokenType)
			require.Positive(t, resp.ExpiresIn)
			require.NotEmpty(t, resp.AccessToken)

			localUser, sessionID, sessionSource, err := authSvc.VerifyToken(ctx, resp.AccessToken)
			require.NoError(t, err)
			require.Equal(t, "user-federated-service", localUser.ID)
			require.Equal(t, sessionInternal.UserSessionSourceFederated, sessionSource)

			var userSession sessionInternal.UserSession
			require.NoError(t, db.WithContext(ctx).Where("id = ?", sessionID).First(&userSession).Error)
			require.Equal(t, sessionInternal.UserSessionSourceFederated, userSession.Source)
			require.NotNil(t, userSession.FederatedCredentialID)
			require.Equal(t, "cred-github-actions", *userSession.FederatedCredentialID)
		})
	}
}

func TestFederatedCredentialServiceExchangeTokenRejectsIssuerWithoutCredential(t *testing.T) {
	issuer := newFederatedTestIssuer(t)
	otherIssuer := newFederatedTestIssuer(t)
	service, _, _ := setupFederatedCredentialService(t, issuer)

	resp, err := service.ExchangeToken(t.Context(), types.TokenExchangeRequest{
		GrantType:        types.TokenExchangeGrantType,
		SubjectToken:     otherIssuer.token(t, "repo:getarcaneapp/arcane:ref:refs/heads/main", []string{"arcane-ci"}),
		SubjectTokenType: types.SubjectTokenTypeJWT,
		Audience:         "https://arcane.example.com",
	})

	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrFederatedCredentialInvalidGrant, "unexpected error: %v", err)
	require.Nil(t, resp)
}

func TestFederatedCredentialServiceExchangeTokenDoesNotRequireGlobalFeatureFlag(t *testing.T) {
	issuer := newFederatedTestIssuer(t)
	service, _, _ := setupFederatedCredentialService(t, issuer)
	service.settingsService = nil

	resp, err := service.ExchangeToken(t.Context(), types.TokenExchangeRequest{
		GrantType:        types.TokenExchangeGrantType,
		SubjectToken:     issuer.token(t, "repo:getarcaneapp/arcane:ref:refs/heads/main", []string{"arcane-ci"}),
		SubjectTokenType: types.SubjectTokenTypeJWT,
		Audience:         "https://arcane.example.com",
	})

	require.NoError(t, err)
	require.NotNil(t, resp)
	require.NotEmpty(t, resp.AccessToken)
}

func TestFederatedCredentialServiceExchangeTokenRejectsExpiredCredential(t *testing.T) {
	issuer := newFederatedTestIssuer(t)
	service, _, db := setupFederatedCredentialService(t, issuer)
	expiredAt := time.Now().Add(-time.Minute)
	require.NoError(t, db.WithContext(t.Context()).
		Model(&FederatedCredential{}).
		Where("id = ?", "cred-github-actions").
		Update("expires_at", expiredAt).Error)

	resp, err := service.ExchangeToken(t.Context(), types.TokenExchangeRequest{
		GrantType:        types.TokenExchangeGrantType,
		SubjectToken:     issuer.token(t, "repo:getarcaneapp/arcane:ref:refs/heads/main", []string{"arcane-ci"}),
		SubjectTokenType: types.SubjectTokenTypeJWT,
		Audience:         "https://arcane.example.com",
	})

	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrFederatedCredentialInvalidGrant, "unexpected error: %v", err)
	require.Nil(t, resp)
}

func TestFederatedCredentialServiceUpdateDisableRevokesIssuedSessions(t *testing.T) {
	issuer := newFederatedTestIssuer(t)
	service, authSvc, db := setupFederatedCredentialService(t, issuer)
	ctx := t.Context()

	resp, err := service.ExchangeToken(ctx, types.TokenExchangeRequest{
		GrantType:        types.TokenExchangeGrantType,
		SubjectToken:     issuer.token(t, "repo:getarcaneapp/arcane:ref:refs/heads/main", []string{"arcane-ci"}),
		SubjectTokenType: types.SubjectTokenTypeJWT,
		Audience:         "https://arcane.example.com",
	})
	require.NoError(t, err)
	require.NotNil(t, resp)

	// Service accounts cannot mint a local password or log in even with a pre-existing hash.
	err = authSvc.ChangePassword(ctx, authInternal.ChangePasswordRequest{
		UserID:          "user-federated-service",
		CurrentPassword: "x",
		NewPassword:     "Sup3r-secret-password!",
	})
	require.ErrorIs(t, err, userInternal.ErrServiceAccountPassword)

	seededHash, err := service.userService.HashPassword(ctx, "Sup3r-secret-password!")
	require.NoError(t, err)
	require.NoError(t, db.WithContext(ctx).Model(&userInternal.User{}).
		Where("id = ?", "user-federated-service").
		Update("password_hash", seededHash).Error)
	service.userService.InvalidateUser("user-federated-service")

	_, err = authSvc.AuthenticateLocalPrimary(ctx, "svc-federated-demo", "Sup3r-secret-password!")
	require.ErrorIs(t, err, authInternal.ErrInvalidCredentials)

	// Disabling must revoke all sessions for the identity user, even those without federated_credential_id.
	extraSession := sessionInternal.UserSession{
		ID:               "sess-non-federated",
		UserID:           "user-federated-service",
		RefreshTokenHash: "non-federated-refresh-hash",
		Source:           sessionInternal.UserSessionSourceLocal,
		LastUsedAt:       time.Now(),
		ExpiresAt:        time.Now().Add(time.Hour),
	}
	require.NoError(t, db.WithContext(ctx).Create(&extraSession).Error)

	_, err = service.Update(ctx, &authz.PermissionSet{Sudo: true}, "cred-github-actions", CredentialUpdate{
		Request:   types.FederatedCredential{},
		Submitted: map[string]bool{"enabled": true},
	})
	require.NoError(t, err)

	_, _, _, err = authSvc.VerifyToken(ctx, resp.AccessToken)
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrSessionRevoked, "unexpected error: %v", err)

	var reloaded sessionInternal.UserSession
	require.NoError(t, db.WithContext(ctx).First(&reloaded, "id = ?", extraSession.ID).Error)
	require.NotNil(t, reloaded.RevokedAt)
}

func TestFederatedCredentialServiceRejectsReplayedSubjectToken(t *testing.T) {
	issuer := newFederatedTestIssuer(t)
	service, _, _ := setupFederatedCredentialService(t, issuer)
	ctx := t.Context()
	subjectToken := issuer.token(t, "repo:getarcaneapp/arcane:ref:refs/heads/main", []string{"arcane-ci"})
	req := types.TokenExchangeRequest{
		GrantType:        types.TokenExchangeGrantType,
		SubjectToken:     subjectToken,
		SubjectTokenType: types.SubjectTokenTypeJWT,
		Audience:         "https://arcane.example.com",
	}

	first, err := service.ExchangeToken(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, first)

	second, err := service.ExchangeToken(ctx, req)
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrFederatedCredentialInvalidGrant, "unexpected error: %v", err)
	require.Nil(t, second)
}

func TestFederatedCredentialServiceCreateRejectsBareWildcardGlob(t *testing.T) {
	issuer := newFederatedTestIssuer(t)
	service, _, _ := setupFederatedCredentialService(t, issuer)

	_, err := service.Create(t.Context(), &authz.PermissionSet{Sudo: true}, types.FederatedCredential{
		Name:            "Unsafe wildcard",
		IssuerURL:       "https://token.actions.githubusercontent.com",
		Audiences:       []string{"arcane-ci"},
		SubjectMatch:    "*",
		MatchType:       types.FederatedMatchTypeGlob,
		RoleID:          "role-federated-viewer",
		TokenTTLSeconds: 900,
	})

	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrFederatedCredentialInvalid, "unexpected error: %v", err)
}

func TestFederatedCredentialServiceValidatesRoleGrantAgainstCaller(t *testing.T) {
	issuer := newFederatedTestIssuer(t)
	service, _, _ := setupFederatedCredentialService(t, issuer)
	ctx := t.Context()

	tests := []struct {
		callerPerms *authz.PermissionSet
		name        string
		wantErr     bool
	}{
		{
			name:        "rejects a caller that cannot grant the mapped role",
			callerPerms: &authz.PermissionSet{Global: map[string]struct{}{authz.PermFederatedUpdate: {}}},
			wantErr:     true,
		},
		{
			name:    "rejects a caller without a permission set",
			wantErr: true,
		},
		{
			name: "accepts a caller holding the mapped role permissions",
			callerPerms: &authz.PermissionSet{Global: map[string]struct{}{
				authz.PermFederatedUpdate: {},
				authz.PermProjectsList:    {},
			}},
		},
	}

	for _, tt := range tests {
		t.Run("update "+tt.name, func(t *testing.T) {
			_, err := service.Update(ctx, tt.callerPerms, "cred-github-actions", CredentialUpdate{
				Request: types.FederatedCredential{
					IssuerURL: "https://attacker.example.com",
				},
				Submitted: map[string]bool{"issuerUrl": true},
			})
			if tt.wantErr {
				require.ErrorIs(t, err, common.ErrFederatedCredentialPermissionEscalation, "unexpected error: %v", err)
				return
			}
			require.NoError(t, err)
		})
		t.Run("create "+tt.name, func(t *testing.T) {
			_, err := service.Create(ctx, tt.callerPerms, types.FederatedCredential{
				Name:            "Scoped " + tt.name,
				IssuerURL:       "https://token.actions.githubusercontent.com",
				Audiences:       []string{"arcane-ci"},
				SubjectMatch:    "repo:getarcaneapp/arcane:*",
				MatchType:       types.FederatedMatchTypeGlob,
				RoleID:          "role-federated-viewer",
				TokenTTLSeconds: 900,
			})
			if tt.wantErr {
				require.ErrorIs(t, err, common.ErrFederatedCredentialPermissionEscalation, "unexpected error: %v", err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func newSettingsServiceForTest(t testing.TB, ctx context.Context, db *database.DB) (*settingsInternal.SettingsService, error) {
	t.Helper()
	svc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsInternal.Env{},
	})
	if err == nil {
		t.Cleanup(func() { require.NoError(t, svc.Stop(context.WithoutCancel(t.Context()))) })
	}
	return svc, err
}
