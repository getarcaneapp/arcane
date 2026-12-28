package auth

import (
	"bytes"
	"context"
	"crypto/mldsa"
	"encoding/base64"
	"encoding/json/v2"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwt"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	kit "kit.getarcane.app"

	apikeyInternal "getarcane.dev/arcane/v3/internal/apikey"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	groupInternal "getarcane.dev/arcane/v3/internal/group"
	ldapInternal "getarcane.dev/arcane/v3/internal/ldap"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/types/v3"
)

func setupAuthServiceTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	// Each pooled connection to a ":memory:" DSN gets its own empty database;
	// keep a single connection so every query sees the migrated schema.
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(
		&settingsInternal.SettingVariable{},
		&userInternal.User{},
		&userInternal.UserAvatar{},
		&sessionInternal.UserSession{},
		&environmentInternal.Environment{},
		&roleInternal.Role{},
		&roleInternal.UserRoleAssignment{},
		&groupInternal.GroupMember{},
		&groupInternal.GroupRoleAssignment{},
		&apikeyInternal.ApiKey{},
		&roleInternal.ApiKeyPermission{},
		&roleInternal.OidcRoleMapping{},
	))
	return &database.DB{DB: db}
}

func newAuthTestUserService(t *testing.T, db *database.DB) *userInternal.UserService {
	t.Helper()
	roles := roleInternal.NewRoleService(db)
	t.Cleanup(roles.Stop)
	users := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roles,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	t.Cleanup(users.Stop)
	return users
}

func newSettingsServiceForAuthTest(t testing.TB, ctx context.Context, db *database.DB) (*settingsInternal.SettingsService, error) {
	t.Helper()
	settingsEnv, err := settingsInternal.LoadEnv()
	require.NoError(t, err)
	svc, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     db,
		Config: &config.Config{},
		Env:    settingsEnv,
	})
	if err == nil {
		t.Cleanup(func() { require.NoError(t, svc.Stop(context.WithoutCancel(t.Context()))) })
	}
	return svc, err
}

func newTestSigningKey() *mldsa.PrivateKey {
	key, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		panic(err)
	}
	return key
}

func newTestAuthService(t *testing.T) *AuthService {
	t.Helper()
	tokens := NewTokenCache()
	t.Cleanup(tokens.Stop)
	return &AuthService{
		signingKey:        newTestSigningKey(),
		browserSigningKey: bytes.Repeat([]byte{0x42}, browserSessionSigningKeySize),
		refreshExpiry:     24 * time.Hour,
		config:            &config.Config{},
		tokens:            tokens,
	}
}

func signLegacyToken(t testing.TB, key *mldsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	header, err := json.Marshal(map[string]string{"alg": jwa.MLDSA87().String(), "typ": "JWT"})
	require.NoError(t, err)
	payload, err := json.Marshal(claims)
	require.NoError(t, err)
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	signature, err := key.Sign(nil, []byte(signingInput), nil)
	require.NoError(t, err)
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func signJWXToken(t testing.TB, key *mldsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	require.NoError(t, err)
	token, err := jwt.ParseInsecure(payload)
	require.NoError(t, err)
	signed, err := jwt.Sign(token, jwt.WithKey(jwa.MLDSA87(), key))
	require.NoError(t, err)
	return string(signed)
}

func signUnsignedToken(t testing.TB, claims map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	require.NoError(t, err)
	token, err := jwt.ParseInsecure(payload)
	require.NoError(t, err)
	signed, err := jwt.Sign(token, jwt.WithInsecureNoSignature())
	require.NoError(t, err)
	return string(signed)
}

func makeAccessToken(t *testing.T, key *mldsa.PrivateKey, subject, id, username string, exp time.Time, sessionIDs ...string) string {
	t.Helper()
	sessionID := ""
	if len(sessionIDs) > 0 {
		sessionID = sessionIDs[0]
	}
	claims := map[string]any{
		"jti":         id,
		"sub":         subject,
		"iat":         time.Now().Unix(),
		"exp":         exp.Unix(),
		"sid":         sessionID,
		"user_id":     id,
		"username":    username,
		"app_version": config.Version,
	}
	return signLegacyToken(t, key, claims)
}

func makeRefreshToken(t *testing.T, key *mldsa.PrivateKey, id string, exp time.Time, userIDAndSessionID ...string) string {
	t.Helper()
	userID := id
	sessionID := ""
	if len(userIDAndSessionID) > 0 {
		userID = userIDAndSessionID[0]
	}
	if len(userIDAndSessionID) > 1 {
		sessionID = userIDAndSessionID[1]
	}
	claims := map[string]any{
		"jti":         id,
		"sub":         "refresh",
		"iat":         time.Now().Unix(),
		"exp":         exp.Unix(),
		"user_id":     userID,
		"sid":         sessionID,
		"app_version": config.Version,
	}
	return signLegacyToken(t, key, claims)
}

func createTestSession(t *testing.T, db *database.DB, userID string, expiresAt time.Time) (*sessionInternal.UserSession, string) {
	t.Helper()
	sessionSvc := sessionInternal.NewSessionService(db)
	localSession, refreshJTI, err := sessionSvc.CreateSession(t.Context(), userID, expiresAt, types.SessionMeta{
		UserAgent: "test-agent",
		IPAddress: "127.0.0.1",
	})
	require.NoError(t, err)
	return localSession, refreshJTI
}

func TestVerifyToken_RejectsNonMLDSAAlg(t *testing.T) {
	s := newTestAuthService(t)
	exp := time.Now().Add(5 * time.Minute)
	payload, err := json.Marshal(map[string]any{
		"jti":         "u1",
		"sub":         "access",
		"iat":         time.Now().Unix(),
		"exp":         exp.Unix(),
		"user_id":     "u1",
		"username":    "bob",
		"app_version": config.Version,
	})
	require.NoError(t, err)
	parsed, err := jwt.ParseInsecure(payload)
	require.NoError(t, err)
	token, err := jwt.Sign(parsed, jwt.WithKey(jwa.HS512(), s.browserSigningKey))
	require.NoError(t, err)

	_, _, _, err = s.VerifyToken(t.Context(), string(token))

	assert.ErrorIs(t, err, common.ErrInvalidToken,
		"want common.ErrInvalidToken, got %v", err)
}

func TestVerifyToken_Expired(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := newAuthTestUserService(t, db)

	s := newTestAuthService(t)
	s.userService = userSvc
	s.sessionService = sessionInternal.NewSessionService(db)

	localUser := &userInternal.User{
		ID:       "u1",
		Username: "bob",
	}
	_, err := userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	exp := time.Now().Add(-1 * time.Minute)
	token := makeAccessToken(t, s.signingKey, "access", "u1", "bob", exp)

	_, _, _, err = s.VerifyToken(t.Context(), token)

	assert.ErrorIs(t, err, common.ErrExpiredToken,
		"want ErrExpiredToken, got %v", err)
}

func TestVerifyToken_InvalidSubject(t *testing.T) {
	s := newTestAuthService(t)
	exp := time.Now().Add(5 * time.Minute)
	token := makeAccessToken(t, s.signingKey, "refresh", "u1", "bob", exp)

	_, _, _, err := s.VerifyToken(t.Context(), token)
	require.ErrorIs(t, err, common.ErrTokenValidation)
}

func TestVerifyToken_InvalidSignature(t *testing.T) {
	s := newTestAuthService(t)
	exp := time.Now().Add(5 * time.Minute)
	otherKey := newTestSigningKey()

	token := makeAccessToken(t, otherKey, "access", "u1", "bob", exp)

	_, _, _, err := s.VerifyToken(t.Context(), token)

	assert.ErrorIs(t, err, common.ErrInvalidToken,
		"want common.ErrInvalidToken, got %v", err)
}

func TestRefreshToken_VersionMismatchRotates(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := newAuthTestUserService(t, db)

	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s := newTestAuthService(t)
	s.userService = userSvc
	s.settingsService = settingsSvc
	s.sessionService = sessionInternal.NewSessionService(db)

	localUser := &userInternal.User{
		ID:       "u-versionmismatch",
		Username: "versionmismatch-user",
	}
	_, err = userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	localSession, refreshJTI := createTestSession(t, db, localUser.ID, exp)

	oldVersion := config.Version
	t.Cleanup(func() { config.Version = oldVersion })
	config.Version = "1.0.0"
	token := makeRefreshToken(t, s.signingKey, refreshJTI, exp, localUser.ID, localSession.ID)
	config.Version = "2.0.0"

	tokenPair, err := s.RefreshToken(t.Context(), token, types.SessionMeta{})
	require.NoError(t, err)
	require.NotNil(t, tokenPair)
	require.NotEmpty(t, tokenPair.AccessToken)
	require.NotEmpty(t, tokenPair.RefreshToken)

	parsedAccess, err := jwt.ParseString(tokenPair.AccessToken, jwt.WithKey(jwa.MLDSA87(), s.signingKey.PublicKey()))
	require.NoError(t, err)
	accessVersion, err := jwt.Get[string](parsedAccess, claimAppVersion)
	require.NoError(t, err)
	require.Equal(t, "2.0.0", accessVersion)

	parsedBrowser, err := jwt.ParseString(tokenPair.BrowserToken, jwt.WithKey(jwa.HS512(), s.browserSigningKey))
	require.NoError(t, err)
	browserSubject, ok := parsedBrowser.Subject()
	require.True(t, ok)
	require.Equal(t, browserTokenSubject, browserSubject)
	browserSessionID, err := jwt.Get[string](parsedBrowser, claimSessionID)
	require.NoError(t, err)
	require.Equal(t, localSession.ID, browserSessionID)
	browserUserID, err := jwt.Get[string](parsedBrowser, claimUserID)
	require.NoError(t, err)
	require.Equal(t, localUser.ID, browserUserID)
	browserVersion, err := jwt.Get[string](parsedBrowser, claimAppVersion)
	require.NoError(t, err)
	require.Equal(t, "2.0.0", browserVersion)

	parsedRefresh, err := jwt.ParseString(tokenPair.RefreshToken, jwt.WithKey(jwa.MLDSA87(), s.signingKey.PublicKey()))
	require.NoError(t, err)
	refreshVersion, err := jwt.Get[string](parsedRefresh, claimAppVersion)
	require.NoError(t, err)
	require.Equal(t, "2.0.0", refreshVersion)
}

func TestVerifyToken_RejectsRevokedSession(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := newAuthTestUserService(t, db)

	s := newTestAuthService(t)
	s.userService = userSvc
	s.sessionService = sessionInternal.NewSessionService(db)

	localUser := &userInternal.User{
		ID:       "u-revoked",
		Username: "revoked-user",
	}
	_, err := userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	localSession, _ := createTestSession(t, db, localUser.ID, exp)
	token := makeAccessToken(t, s.signingKey, "access", localUser.ID, localUser.Username, exp, localSession.ID)
	browser, err := jwt.NewBuilder().
		JwtID("revoked-browser-token").
		Subject(browserTokenSubject).
		IssuedAt(time.Now()).
		Expiration(exp).
		Claim(claimSessionID, localSession.ID).
		Claim(claimUserID, localUser.ID).
		Build()
	require.NoError(t, err)
	browserToken, err := jwt.Sign(browser, jwt.WithKey(jwa.HS512(), s.browserSigningKey))
	require.NoError(t, err)
	require.NoError(t, s.RevokeSession(t.Context(), localSession.ID))

	_, _, _, err = s.VerifyToken(t.Context(), token)
	require.ErrorIs(t, err, common.ErrSessionRevoked)
	_, _, _, err = s.VerifyBrowserToken(t.Context(), string(browserToken))
	require.ErrorIs(t, err, common.ErrSessionRevoked)
}

func TestVerifyToken_RejectsMissingSessionID(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := newAuthTestUserService(t, db)

	s := newTestAuthService(t)
	s.userService = userSvc
	s.sessionService = sessionInternal.NewSessionService(db)

	localUser := &userInternal.User{
		ID:       "u-no-sid",
		Username: "no-sid-user",
	}
	_, err := userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	token := makeAccessToken(t, s.signingKey, "access", localUser.ID, localUser.Username, time.Now().Add(5*time.Minute))

	_, _, _, err = s.VerifyToken(t.Context(), token)
	require.ErrorIs(t, err, common.ErrTokenValidation)
}

func TestVerifyToken_RejectsRevokedCachedSession(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := newAuthTestUserService(t, db)

	s := newTestAuthService(t)
	s.userService = userSvc
	s.sessionService = sessionInternal.NewSessionService(db)

	localUser := &userInternal.User{
		ID:       "u-cached-revoked",
		Username: "cached-revoked-user",
	}
	_, err := userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	sessionRecord, _ := createTestSession(t, db, localUser.ID, exp)
	token := makeAccessToken(t, s.signingKey, "access", localUser.ID, localUser.Username, exp, sessionRecord.ID)

	_, _, _, err = s.VerifyToken(t.Context(), token)
	require.NoError(t, err)
	require.NoError(t, s.RevokeSession(t.Context(), sessionRecord.ID))

	_, _, _, err = s.VerifyToken(t.Context(), token)
	require.ErrorIs(t, err, common.ErrSessionRevoked, "expected cached access token to be rejected after revocation, got %v", err)
}

func TestRefreshToken_AcceptsBrowserRefreshToken(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := newAuthTestUserService(t, db)

	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s := newTestAuthService(t)
	s.userService = userSvc
	s.settingsService = settingsSvc
	s.sessionService = sessionInternal.NewSessionService(db)

	localUser := &userInternal.User{
		ID:       "u-browser-refresh",
		Username: "browser-refresh-user",
	}
	_, err = userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	localSession, refreshJTI := createTestSession(t, db, localUser.ID, exp)
	first, err := s.RefreshToken(t.Context(), makeRefreshToken(t, s.signingKey, refreshJTI, exp, localUser.ID, localSession.ID), types.SessionMeta{})
	require.NoError(t, err)
	require.NotEmpty(t, first.BrowserRefresh)
	require.Less(t, len(first.BrowserRefresh), 4096)
	require.WithinDuration(t, exp, first.RefreshExpiresAt, time.Second)

	second, err := s.RefreshToken(t.Context(), first.BrowserRefresh, types.SessionMeta{})
	require.NoError(t, err)

	_, err = s.RefreshToken(t.Context(), first.RefreshToken, types.SessionMeta{})
	require.ErrorIs(t, err, common.ErrInvalidToken)
	_, err = s.RefreshToken(t.Context(), first.BrowserRefresh, types.SessionMeta{})
	require.ErrorIs(t, err, common.ErrInvalidToken)

	require.NoError(t, s.RevokeSessionByRefreshToken(t.Context(), second.BrowserRefresh))
	_, err = s.RefreshToken(t.Context(), second.BrowserRefresh, types.SessionMeta{})
	require.ErrorIs(t, err, common.ErrSessionRevoked)
}

func TestChangePassword_KeepsCurrentSessionAlive(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := newAuthTestUserService(t, db)

	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s := newTestAuthService(t)
	s.userService = userSvc
	s.settingsService = settingsSvc
	s.sessionService = sessionInternal.NewSessionService(db)

	passwordHash, err := userSvc.HashPassword(t.Context(), "old-password")
	require.NoError(t, err)
	localUser := &userInternal.User{
		ID:                     "u-keep",
		Username:               "keep-user",
		PasswordHash:           passwordHash,
		RequiresPasswordChange: true,
	}
	_, err = userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	current, _ := createTestSession(t, db, localUser.ID, time.Now().Add(time.Hour))
	other, _ := createTestSession(t, db, localUser.ID, time.Now().Add(time.Hour))

	require.NoError(t, s.ChangePassword(t.Context(), ChangePasswordRequest{
		UserID:           localUser.ID,
		CurrentPassword:  "old-password",
		NewPassword:      "New-password1!",
		CurrentSessionID: current.ID,
	}))

	current, err = s.sessionService.GetSessionByID(t.Context(), current.ID)
	require.NoError(t, err)
	other, err = s.sessionService.GetSessionByID(t.Context(), other.ID)
	require.NoError(t, err)
	require.Nil(t, current.RevokedAt, "current session should remain active")
	require.NotNil(t, other.RevokedAt, "other sessions should be revoked")

	reloaded, err := userSvc.GetUserByID(t.Context(), localUser.ID)
	require.NoError(t, err)
	require.False(t, reloaded.RequiresPasswordChange)
	require.NoError(t, s.RequirePasswordChanged(reloaded, "create-user"))
}

func TestRequirePasswordChanged(t *testing.T) {
	s := newTestAuthService(t)
	tests := []struct {
		wantErr     error
		user        *userInternal.User
		name        string
		operationID string
	}{
		{name: "flagged user reads own identity", user: &userInternal.User{RequiresPasswordChange: true}, operationID: "get-current-user"},
		{name: "flagged user loads bootstrap", user: &userInternal.User{RequiresPasswordChange: true}, operationID: "get-session-bootstrap"},
		{name: "flagged user changes password", user: &userInternal.User{RequiresPasswordChange: true}, operationID: "change-password"},
		{name: "flagged user logs out", user: &userInternal.User{RequiresPasswordChange: true}, operationID: "logout"},
		{name: "flagged user creates user", user: &userInternal.User{RequiresPasswordChange: true}, operationID: "create-user", wantErr: common.ErrForbidden},
		{name: "flagged user on echo route", user: &userInternal.User{RequiresPasswordChange: true}, wantErr: common.ErrForbidden},
		{name: "unflagged user creates user", user: &userInternal.User{}, operationID: "create-user"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := s.RequirePasswordChanged(tt.user, tt.operationID)
			if tt.wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.wantErr)
			require.ErrorIs(t, err, ErrPasswordChangeRequired)
		})
	}
}

func TestRefreshToken_RejectsNonHMACAlg(t *testing.T) {
	s := newTestAuthService(t)
	exp := time.Now().Add(5 * time.Minute)
	token := signUnsignedToken(t, map[string]any{
		"jti": "u1",
		"sub": "refresh",
		"iat": time.Now().Unix(),
		"exp": exp.Unix(),
	})

	_, err := s.RefreshToken(t.Context(), token, types.SessionMeta{})

	assert.ErrorIs(t, err, common.ErrInvalidToken,
		"want common.ErrInvalidToken, got %v", err)
}

func TestFindOrCreateOidcUser_MergeEnabled_EmailNotVerified_NoExistingUser_CreatesNewUser(t *testing.T) {
	ctx := t.Context()
	db := setupAuthServiceTestDB(t)

	settingsSvc, err := newSettingsServiceForAuthTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsSvc.SetBoolSetting(ctx, "oidcMergeAccounts", true))

	userSvc := newAuthTestUserService(t, db)

	authSvc := newTestAuthService(t)
	authSvc.userService = userSvc
	authSvc.settingsService = settingsSvc
	authSvc.db = db
	authSvc.roleService = roleInternal.NewRoleService(db)

	existing := &userInternal.User{ID: "existing-canonical-identity", Username: "José", Email: new("néw@example.com")}
	require.NoError(t, db.Create(existing).Error)

	userInfo := types.OidcUserInfo{
		Subject:           "sub-123",
		Email:             " ne\u0301w@example.com ",
		PreferredUsername: " Jose\u0301 ",
		Name:              " Jose\u0301 ",
		EmailVerified:     false,
	}

	created, isNew, err := authSvc.findOrCreateOidcUser(ctx, userInfo, &types.OidcTokenResponse{AccessToken: "at"})
	require.NoError(t, err)
	require.True(t, isNew)
	require.NotEqual(t, existing.ID, created.ID)
	require.NotNil(t, created)
	require.NotNil(t, created.OidcSubjectId)
	require.Equal(t, userInfo.Subject, *created.OidcSubjectId)
	require.NotNil(t, created.Email)
	require.Equal(t, userInfo.Email, *created.Email)
	require.Equal(t, "Jose\u0301", created.Username)
	require.Equal(t, "José", *created.DisplayName)
	require.NotEmpty(t, created.Username)

	fetched, err := userSvc.GetUserByOidcSubjectId(ctx, userInfo.Subject)
	require.NoError(t, err)
	require.Equal(t, created.ID, fetched.ID)
	otherInfo := types.OidcUserInfo{
		Subject:           "another-subject",
		PreferredUsername: "JOSE\u0301",
		Email:             "other@example.com",
		Name:              userInfo.Name,
	}
	other, isNew, err := authSvc.findOrCreateOidcUser(ctx, otherInfo, &types.OidcTokenResponse{AccessToken: "other-token"})
	require.NoError(t, err)
	require.True(t, isNew)
	require.NotEqual(t, created.ID, other.ID)
	require.Equal(t, uniqueOidcUsername(otherInfo.PreferredUsername, otherInfo.Subject), other.Username)
}

func TestFindOrCreateOidcUser_MergeEnabled_WithExistingUser(t *testing.T) {
	tests := []struct {
		extra         map[string]any
		name          string
		emailVerified bool
		wantMerge     bool
	}{
		{name: "verified email merges", emailVerified: true, extra: map[string]any{"email_verified": true}, wantMerge: true},
		{name: "explicit false rejected", extra: map[string]any{"email_verified": false}},
		{name: "missing claim with nil extra rejected"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db := setupAuthServiceTestDB(t)

			settingsSvc, err := newSettingsServiceForAuthTest(t, ctx, db)
			require.NoError(t, err)
			require.NoError(t, settingsSvc.SetBoolSetting(ctx, "oidcMergeAccounts", true))

			userSvc := newAuthTestUserService(t, db)

			email := "existing@example.com"
			existing := &userInternal.User{ID: "u1", Username: "existing", Email: &email}
			_, err = userSvc.CreateUser(ctx, existing)
			require.NoError(t, err)

			authSvc := newTestAuthService(t)
			authSvc.userService = userSvc
			authSvc.settingsService = settingsSvc
			authSvc.db = db
			authSvc.roleService = roleInternal.NewRoleService(db)

			userInfo := types.OidcUserInfo{
				Subject:       "sub-merge",
				Email:         email,
				Name:          "OIDC Name",
				EmailVerified: tc.emailVerified,
				Extra:         tc.extra,
			}

			got, isNew, err := authSvc.findOrCreateOidcUser(ctx, userInfo, &types.OidcTokenResponse{AccessToken: "at", RefreshToken: "rt", ExpiresIn: 60})
			fetched, fetchErr := userSvc.GetUserByID(ctx, existing.ID)
			require.NoError(t, fetchErr)

			if tc.wantMerge {
				require.NoError(t, err)
				require.False(t, isNew)
				require.Equal(t, existing.ID, got.ID)
				require.NotNil(t, fetched.OidcSubjectId)
				require.Equal(t, userInfo.Subject, *fetched.OidcSubjectId)
				require.NotNil(t, fetched.OidcAccessToken)
				require.Equal(t, "at", *fetched.OidcAccessToken)
				return
			}

			require.EqualError(t, err, "email not verified by OIDC provider; cannot merge accounts")
			require.Nil(t, got)
			require.False(t, isNew)

			var userCount int64
			require.NoError(t, db.Model(&userInternal.User{}).Count(&userCount).Error)
			require.Equal(t, int64(1), userCount, "no separate account should be created")
			var roleAssignments int64
			require.NoError(t, db.Model(&roleInternal.UserRoleAssignment{}).Where("user_id = ?", existing.ID).Count(&roleAssignments).Error)
			require.Zero(t, roleAssignments)

			require.True(t, fetched.OidcSubjectId == nil || *fetched.OidcSubjectId == "")
			require.Nil(t, fetched.OidcAccessToken)
			require.Nil(t, fetched.OidcRefreshToken)
			require.Nil(t, fetched.OidcAccessTokenExpiresAt)
			require.Nil(t, fetched.DisplayName)
			require.Nil(t, fetched.LastLogin)
		})
	}
}

func TestPrepareOidcLogin_SyncsProfileOnSubsequentLogin(t *testing.T) {
	tests := []struct {
		name            string
		otherUserEmail  string
		wantEmail       string
		wantDisplayName string
		userInfo        types.OidcUserInfo
		mergeAccounts   bool
	}{
		{
			name: "empty claims never wipe stored email or display name",
			userInfo: types.OidcUserInfo{
				Subject: "sub-sync",
				Email:   "   ",
			},
			wantEmail:       "old@example.com",
			wantDisplayName: "Old Name",
		},
		{
			name:           "conflicting email keeps old email and still updates display name",
			otherUserEmail: "Taken@Example.com",
			userInfo: types.OidcUserInfo{
				Subject:       "sub-sync",
				Email:         "taken@example.com",
				EmailVerified: true,
				Name:          "Updated Name",
				Extra:         map[string]any{"email_verified": true},
			},
			wantEmail:       "old@example.com",
			wantDisplayName: "Updated Name",
		},
		{
			name: "syncs email when merge disabled and email_verified claim is omitted",
			userInfo: types.OidcUserInfo{
				Subject: "sub-sync",
				Email:   "omitted@example.com",
				Name:    "Omitted Claim",
			},
			wantEmail:       "omitted@example.com",
			wantDisplayName: "Omitted Claim",
		},
		{
			name: "skips email update when provider explicitly sets email_verified false",
			userInfo: types.OidcUserInfo{
				Subject:       "sub-sync",
				Email:         "unverified@example.com",
				EmailVerified: false,
				Name:          "Explicit False",
				Extra:         map[string]any{"email_verified": false},
			},
			wantEmail:       "old@example.com",
			wantDisplayName: "Explicit False",
		},
		{
			name:          "skips unverified email update when account merging is enabled",
			mergeAccounts: true,
			userInfo: types.OidcUserInfo{
				Subject: "sub-sync",
				Email:   "unverified-merge@example.com",
				Name:    "Merge Unverified",
			},
			wantEmail:       "old@example.com",
			wantDisplayName: "Merge Unverified",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db := setupAuthServiceTestDB(t)

			settingsSvc, err := newSettingsServiceForAuthTest(t, ctx, db)
			require.NoError(t, err)
			require.NoError(t, settingsSvc.SetBoolSetting(ctx, "oidcMergeAccounts", tc.mergeAccounts))

			userSvc := newAuthTestUserService(t, db)

			authSvc := newTestAuthService(t)
			authSvc.userService = userSvc
			authSvc.settingsService = settingsSvc
			authSvc.db = db
			authSvc.roleService = roleInternal.NewRoleService(db)

			linked := &userInternal.User{
				ID:            "u-linked",
				Username:      "alice",
				Email:         new("old@example.com"),
				DisplayName:   new("Old Name"),
				OidcSubjectId: new("sub-sync"),
			}
			_, err = userSvc.CreateUser(ctx, linked)
			require.NoError(t, err)

			if tc.otherUserEmail != "" {
				other := &userInternal.User{
					ID:       "u-other",
					Username: "bob",
					Email:    new(tc.otherUserEmail),
				}
				_, err = userSvc.CreateUser(ctx, other)
				require.NoError(t, err)
			}

			got, isNew, err := authSvc.PrepareOidcLogin(ctx, tc.userInfo, &types.OidcTokenResponse{AccessToken: "at"})
			require.NoError(t, err)
			require.False(t, isNew)
			require.Equal(t, linked.ID, got.ID)
			require.NotNil(t, got.Email)
			require.Equal(t, tc.wantEmail, *got.Email)
			require.NotNil(t, got.DisplayName)
			require.Equal(t, tc.wantDisplayName, *got.DisplayName)

			fetched, err := userSvc.GetUserByID(ctx, linked.ID)
			require.NoError(t, err)
			require.NotNil(t, fetched.Email)
			require.Equal(t, tc.wantEmail, *fetched.Email)
			require.NotNil(t, fetched.DisplayName)
			require.Equal(t, tc.wantDisplayName, *fetched.DisplayName)

			if tc.otherUserEmail != "" {
				otherFetched, otherErr := userSvc.GetUserByID(ctx, "u-other")
				require.NoError(t, otherErr)
				require.NotNil(t, otherFetched.Email)
				require.Equal(t, tc.otherUserEmail, *otherFetched.Email)
			}
		})
	}
}

func encodeTestPNG(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestPrepareOidcLogin_SyncsAvatar(t *testing.T) {
	pngA := encodeTestPNG(t, color.NRGBA{R: 32, G: 96, B: 200, A: 255})
	pngB := encodeTestPNG(t, color.NRGBA{R: 200, G: 64, B: 48, A: 255})
	wantA, wantMimeA := normalizeAvatarImage(pngA, "image/png")
	wantB, wantMimeB := normalizeAvatarImage(pngB, "image/png")
	oversized := append(slices.Clone(pngA), make([]byte, (1<<20)+1)...)

	externalServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngB)
	}))
	t.Cleanup(externalServer.Close)

	issuerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/avatar-a.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngA)
		case "/avatar-b.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngB)
		case "/redirect-same":
			http.Redirect(w, r, "/avatar-a.png", http.StatusFound)
		case "/redirect-cross":
			http.Redirect(w, r, externalServer.URL+"/avatar.png", http.StatusFound)
		case "/not-found":
			w.WriteHeader(http.StatusNotFound)
		case "/not-image":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("not an image"))
		case "/oversized":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(oversized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(issuerServer.Close)

	newFixture := func(t *testing.T, mergeAccounts bool) (*AuthService, *userInternal.UserService, *int) {
		t.Helper()
		ctx := t.Context()
		db := setupAuthServiceTestDB(t)
		avatarWrites := new(int)
		require.NoError(t, db.Callback().Create().After("gorm:create").Register("count_avatar_create", func(tx *gorm.DB) {
			if tx.Statement.Table == "user_avatars" && tx.RowsAffected > 0 {
				*avatarWrites++
			}
		}))
		require.NoError(t, db.Callback().Update().After("gorm:update").Register("count_avatar_update", func(tx *gorm.DB) {
			if tx.Statement.Table == "user_avatars" && tx.RowsAffected > 0 {
				*avatarWrites++
			}
		}))

		settingsSvc, err := newSettingsServiceForAuthTest(t, ctx, db)
		require.NoError(t, err)
		require.NoError(t, settingsSvc.UpdateSettingValues(ctx, []types.SettingUpdate{
			{Key: "oidcIssuerUrl", Value: issuerServer.URL},
			{Key: "oidcMergeAccounts", Value: kit.Ternary(mergeAccounts, "true", "false")},
			{Key: "avatarMaxUploadSizeMb", Value: "1"},
		}))

		userSvc := newAuthTestUserService(t, db)
		authSvc := newTestAuthService(t)
		authSvc.userService = userSvc
		authSvc.settingsService = settingsSvc
		authSvc.db = db
		authSvc.roleService = roleInternal.NewRoleService(db)
		authSvc.httpClient = issuerServer.Client()
		return authSvc, userSvc, avatarWrites
	}

	t.Run("creates avatar, skips identical rewrite, and overwrites on change", func(t *testing.T) {
		ctx := t.Context()
		authSvc, userSvc, avatarWrites := newFixture(t, false)
		tokenResp := &types.OidcTokenResponse{AccessToken: "at"}

		created, isNew, err := authSvc.PrepareOidcLogin(ctx, types.OidcUserInfo{
			Subject: "sub-avatar",
			Email:   "avatar@example.com",
			Picture: issuerServer.URL + "/avatar-a.png",
		}, tokenResp)
		require.NoError(t, err)
		require.True(t, isNew)
		require.True(t, created.HasAvatar)
		require.Equal(t, 1, *avatarWrites)

		stored, storedMime, err := userSvc.GetAvatar(ctx, created.ID)
		require.NoError(t, err)
		require.Equal(t, wantMimeA, storedMime)
		require.Equal(t, wantA, stored)

		// Unchanged image bytes must skip rewriting user_avatars.
		again, isNew, err := authSvc.PrepareOidcLogin(ctx, types.OidcUserInfo{
			Subject: "sub-avatar",
			Email:   "avatar@example.com",
			Picture: issuerServer.URL + "/avatar-a.png",
		}, tokenResp)
		require.NoError(t, err)
		require.False(t, isNew)
		require.True(t, again.HasAvatar)
		require.Equal(t, 1, *avatarWrites)

		// Updated picture overwrites the previously stored avatar.
		updated, isNew, err := authSvc.PrepareOidcLogin(ctx, types.OidcUserInfo{
			Subject: "sub-avatar",
			Email:   "avatar@example.com",
			Picture: issuerServer.URL + "/avatar-b.png",
		}, tokenResp)
		require.NoError(t, err)
		require.False(t, isNew)
		require.True(t, updated.HasAvatar)
		require.Equal(t, 2, *avatarWrites)

		stored, storedMime, err = userSvc.GetAvatar(ctx, created.ID)
		require.NoError(t, err)
		require.Equal(t, wantMimeB, storedMime)
		require.Equal(t, wantB, stored)
	})

	t.Run("syncs avatar only when account merge succeeds", func(t *testing.T) {
		ctx := t.Context()
		authSvc, userSvc, avatarWrites := newFixture(t, true)
		existing := &userInternal.User{
			ID:       "u-merge-avatar",
			Username: "mergeuser",
			Email:    new("merge@example.com"),
		}
		_, err := userSvc.CreateUser(ctx, existing)
		require.NoError(t, err)

		_, _, err = authSvc.PrepareOidcLogin(ctx, types.OidcUserInfo{
			Subject:       "sub-merge-avatar",
			Email:         "merge@example.com",
			EmailVerified: false,
			Picture:       issuerServer.URL + "/avatar-a.png",
		}, &types.OidcTokenResponse{AccessToken: "at"})
		require.Error(t, err)
		require.Zero(t, *avatarWrites)

		merged, isNew, err := authSvc.PrepareOidcLogin(ctx, types.OidcUserInfo{
			Subject:       "sub-merge-avatar",
			Email:         "merge@example.com",
			EmailVerified: true,
			Picture:       issuerServer.URL + "/avatar-a.png",
			Extra:         map[string]any{"email_verified": true},
		}, &types.OidcTokenResponse{AccessToken: "at"})
		require.NoError(t, err)
		require.False(t, isNew)
		require.Equal(t, existing.ID, merged.ID)
		require.True(t, merged.HasAvatar)
		require.Equal(t, 1, *avatarWrites)
	})

	t.Run("allows same-origin redirect and blocks cross-origin redirect and private external host", func(t *testing.T) {
		ctx := t.Context()
		authSvc, userSvc, _ := newFixture(t, false)
		tokenResp := &types.OidcTokenResponse{AccessToken: "at"}

		// Different-origin loopback host must be blocked by safe outbound SSRF policy.
		user, _, err := authSvc.PrepareOidcLogin(ctx, types.OidcUserInfo{
			Subject: "sub-redirect",
			Email:   "redirect@example.com",
			Picture: externalServer.URL + "/avatar.png",
		}, tokenResp)
		require.NoError(t, err)
		require.False(t, user.HasAvatar)

		// Same-origin redirect from issuer succeeds.
		user, _, err = authSvc.PrepareOidcLogin(ctx, types.OidcUserInfo{
			Subject: "sub-redirect",
			Email:   "redirect@example.com",
			Picture: issuerServer.URL + "/redirect-same",
		}, tokenResp)
		require.NoError(t, err)
		require.True(t, user.HasAvatar)

		// Cross-origin redirect fails gracefully and keeps the existing avatar.
		user, _, err = authSvc.PrepareOidcLogin(ctx, types.OidcUserInfo{
			Subject: "sub-redirect",
			Email:   "redirect@example.com",
			Picture: issuerServer.URL + "/redirect-cross",
		}, tokenResp)
		require.NoError(t, err)
		require.True(t, user.HasAvatar)
		stored, storedMime, err := userSvc.GetAvatar(ctx, user.ID)
		require.NoError(t, err)
		require.Equal(t, wantMimeA, storedMime)
		require.Equal(t, wantA, stored)
	})

	t.Run("ignores failed, non-image, oversized, and invalid-scheme pictures without failing login", func(t *testing.T) {
		invalidURLs := []struct {
			name string
			url  string
		}{
			{name: "not found", url: issuerServer.URL + "/not-found"},
			{name: "non image", url: issuerServer.URL + "/not-image"},
			{name: "oversized", url: issuerServer.URL + "/oversized"},
			{name: "invalid scheme", url: "file:///etc/passwd"},
		}
		for _, tc := range invalidURLs {
			t.Run(tc.name, func(t *testing.T) {
				ctx := t.Context()
				authSvc, _, avatarWrites := newFixture(t, false)
				user, _, err := authSvc.PrepareOidcLogin(ctx, types.OidcUserInfo{
					Subject: "sub-invalid",
					Email:   "invalid@example.com",
					Picture: tc.url,
				}, &types.OidcTokenResponse{AccessToken: "at"})
				require.NoError(t, err)
				require.False(t, user.HasAvatar)
				require.Zero(t, *avatarWrites)
			})
		}
	})
}

func TestPrepareOidcLogin_SyncsAvatar_SkipTLSVerify(t *testing.T) {
	pngData := encodeTestPNG(t, color.NRGBA{R: 16, G: 180, B: 96, A: 255})
	wantData, wantMime := normalizeAvatarImage(pngData, "image/png")

	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngData)
	}))
	t.Cleanup(tlsServer.Close)

	for _, skipTLS := range []bool{false, true} {
		t.Run(kit.Ternary(skipTLS, "skip tls enabled", "skip tls disabled"), func(t *testing.T) {
			ctx := t.Context()
			db := setupAuthServiceTestDB(t)
			settingsSvc, err := newSettingsServiceForAuthTest(t, ctx, db)
			require.NoError(t, err)
			require.NoError(t, settingsSvc.UpdateSettingValues(ctx, []types.SettingUpdate{
				{Key: "oidcIssuerUrl", Value: tlsServer.URL},
				{Key: "oidcSkipTlsVerify", Value: kit.Ternary(skipTLS, "true", "false")},
			}))

			userSvc := newAuthTestUserService(t, db)
			authSvc := newTestAuthService(t)
			authSvc.userService = userSvc
			authSvc.settingsService = settingsSvc
			authSvc.db = db
			authSvc.roleService = roleInternal.NewRoleService(db)
			authSvc.httpClient = &http.Client{}

			user, _, err := authSvc.PrepareOidcLogin(ctx, types.OidcUserInfo{
				Subject: "sub-tls",
				Email:   "tls@example.com",
				Picture: tlsServer.URL + "/avatar.png",
			}, &types.OidcTokenResponse{AccessToken: "at"})
			require.NoError(t, err)
			require.Equal(t, skipTLS, user.HasAvatar)
			if skipTLS {
				stored, storedMime, getErr := userSvc.GetAvatar(ctx, user.ID)
				require.NoError(t, getErr)
				require.Equal(t, wantMime, storedMime)
				require.Equal(t, wantData, stored)
			}
		})
	}
}

func TestAuthenticateLocalPrimary_EmailFallback(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := newAuthTestUserService(t, db)

	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s := newTestAuthService(t)
	s.userService = userSvc
	s.settingsService = settingsSvc

	hash, err := userSvc.HashPassword(t.Context(), "hunter22!")
	require.NoError(t, err)
	dupHash, err := userSvc.HashPassword(t.Context(), "dup-two-pass!")
	require.NoError(t, err)
	for _, u := range []*userInternal.User{
		{ID: "u-email-login", Username: "bob", Email: new("bob@example.com"), PasswordHash: hash},
		{ID: "u-dup-1", Username: "dup1", Email: new("dup@example.com"), PasswordHash: hash},
		{ID: "u-col-a", Username: "owner@example.com", PasswordHash: hash},
		{ID: "u-col-b", Username: "colb", Email: new("owner@example.com"), PasswordHash: dupHash},
	} {
		_, err = userSvc.CreateUser(t.Context(), u)
		require.NoError(t, err)
	}

	require.NoError(t, db.Create(&userInternal.User{ID: "u-unicode", Username: "José", Email: new("josé@example.com"), PasswordHash: hash}).Error)
	require.NoError(t, db.Create(&userInternal.User{ID: "u-decomposed", Username: "Jose\u0301", Email: new("jose\u0301@example.com"), PasswordHash: hash}).Error)
	require.NoError(t, db.Create(&userInternal.User{ID: "u-dup-2", Username: "dup2", Email: new("dup@example.com"), PasswordHash: dupHash}).Error)
	require.NoError(t, db.Create(&userInternal.User{
		ID: "u-legacy-spaces", Username: " Jose\u0301 ", Email: new(" spaced@example.com "), PasswordHash: hash,
	}).Error)

	tests := []struct {
		wantErr  error
		name     string
		login    string
		password string
		wantID   string
	}{
		{name: "composed username", login: "José", password: "hunter22!", wantID: "u-unicode"},
		{name: "decomposed username stays distinct", login: "Jose\u0301", password: "hunter22!", wantID: "u-decomposed"},
		{name: "username whitespace is not a new alias", login: " José ", password: "hunter22!", wantErr: ErrInvalidCredentials},
		{name: "password not trimmed", login: "José", password: " hunter22! ", wantErr: ErrInvalidCredentials},
		{name: "email resolves user", login: "bob@example.com", password: "hunter22!", wantID: "u-email-login"},
		{name: "unknown email", login: "nobody@example.com", password: "hunter22!", wantErr: ErrInvalidCredentials},
		{name: "duplicate email rejected", login: "dup@example.com", password: "dup-two-pass!", wantErr: ErrInvalidCredentials},
		{name: "username-email collision rejected", login: "owner@example.com", password: "dup-two-pass!", wantErr: ErrInvalidCredentials},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, authenticateLocalPrimaryErr := s.AuthenticateLocalPrimary(t.Context(), tc.login, tc.password)
			if tc.wantErr != nil {
				require.ErrorIs(t, authenticateLocalPrimaryErr, tc.wantErr)
				return
			}
			require.NoError(t, authenticateLocalPrimaryErr)
			require.Equal(t, tc.wantID, got.ID)
		})
	}
}

func TestAuthenticateLocalPrimary_LdapUsers(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	roles := roleInternal.NewRoleService(db)
	t.Cleanup(roles.Stop)
	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roles,
		SettingsService:      settingsSvc,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	t.Cleanup(userSvc.Stop)
	s := newTestAuthService(t)
	s.userService = userSvc
	s.settingsService = settingsSvc
	s.ldapService, err = ldapInternal.NewLdapService(ldapInternal.LdapServiceParams{
		DB:              db,
		SettingsService: settingsSvc,
		UserService:     userSvc,
		RoleService:     roles,
		HTTPClient:      &http.Client{},
		InvalidateUser:  s.tokens.InvalidateUser,
	})
	require.NoError(t, err)

	hash, err := userSvc.HashPassword(t.Context(), "hunter22!")
	require.NoError(t, err)
	for _, u := range []*userInternal.User{
		{ID: "u-ldap", Username: "ldapuser", LdapID: new("uuid-ldap")},
		{ID: "u-local", Username: "local", PasswordHash: hash},
		{ID: "u-disabled", Username: "disabled", PasswordHash: hash, Disabled: true},
	} {
		require.NoError(t, db.Create(u).Error)
	}

	tests := []struct {
		wantErr  error
		settings map[string]string
		name     string
		login    string
		password string
		wantID   string
	}{
		{
			name:     "ldap user with empty password is rejected before binding",
			settings: map[string]string{"authLocalEnabled": "false", "ldapEnabled": "true", "ldapUrl": "ldap://127.0.0.1:1"},
			login:    "ldapuser",
			wantErr:  ErrInvalidCredentials,
		},
		{
			name:     "local user is rejected while local auth is disabled",
			settings: map[string]string{"authLocalEnabled": "false", "ldapEnabled": "true"},
			login:    "local",
			password: "hunter22!",
			wantErr:  ErrInvalidCredentials,
		},
		{
			name:     "local and ldap disabled",
			settings: map[string]string{"authLocalEnabled": "false", "ldapEnabled": "false"},
			login:    "local",
			password: "hunter22!",
			wantErr:  ErrLocalAuthDisabled,
		},
		{
			name:     "ldap user cannot use a local password while ldap is disabled",
			settings: map[string]string{"authLocalEnabled": "true", "ldapEnabled": "false"},
			login:    "ldapuser",
			password: "secret",
			wantErr:  ErrInvalidCredentials,
		},
		{
			name:     "local user still logs in",
			settings: map[string]string{"authLocalEnabled": "true", "ldapEnabled": "true"},
			login:    "local",
			password: "hunter22!",
			wantID:   "u-local",
		},
		{
			name:     "disabled user is rejected after valid credentials",
			settings: map[string]string{"authLocalEnabled": "true", "ldapEnabled": "false"},
			login:    "disabled",
			password: "hunter22!",
			wantErr:  common.ErrUserDisabled,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			updates := make([]types.SettingUpdate, 0, len(tc.settings))
			for key, value := range tc.settings {
				updates = append(updates, types.SettingUpdate{Key: key, Value: value})
			}
			require.NoError(t, settingsSvc.UpdateSettingValues(t.Context(), updates))

			got, authErr := s.AuthenticateLocalPrimary(t.Context(), tc.login, tc.password)
			if tc.wantErr != nil {
				require.ErrorIs(t, authErr, tc.wantErr)
				return
			}
			require.NoError(t, authErr)
			require.Equal(t, tc.wantID, got.ID)
		})
	}
}

func TestCheckSessionActive(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	s := &AuthService{
		userService:    newAuthTestUserService(t, db),
		sessionService: sessionInternal.NewSessionService(db),
		tokens:         NewTokenCache(),
	}
	t.Cleanup(s.tokens.Stop)
	require.NoError(t, db.Create(&userInternal.User{ID: "u-live", Username: "live"}).Error)
	exp := time.Now().Add(5 * time.Minute)
	revoked, _ := createTestSession(t, db, "u-live", exp)
	kept, _ := createTestSession(t, db, "u-live", exp)

	require.NoError(t, s.CheckSessionActive(t.Context(), "u-live", revoked.ID))
	require.NoError(t, s.RevokeSession(t.Context(), revoked.ID))
	require.ErrorIs(t, s.CheckSessionActive(t.Context(), "u-live", revoked.ID), common.ErrSessionRevoked)

	require.NoError(t, s.CheckSessionActive(t.Context(), "u-live", kept.ID))
	require.NoError(t, db.Model(&userInternal.User{}).Where("id = ?", "u-live").Update("disabled", true).Error)
	require.ErrorIs(t, s.CheckSessionActive(t.Context(), "u-live", kept.ID), common.ErrUserDisabled)
}

func TestVerifyToken_RejectsDisabledUser(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := newAuthTestUserService(t, db)

	s := newTestAuthService(t)
	s.userService = userSvc
	s.sessionService = sessionInternal.NewSessionService(db)
	require.NoError(t, db.Create(&userInternal.User{ID: "u-off", Username: "off", Disabled: true}).Error)

	exp := time.Now().Add(5 * time.Minute)
	localSession, refreshJTI := createTestSession(t, db, "u-off", exp)
	token := makeAccessToken(t, s.signingKey, "access", "u-off", "off", exp, localSession.ID)

	_, _, _, err := s.VerifyToken(t.Context(), token)
	require.ErrorIs(t, err, common.ErrInvalidToken)

	_, err = s.RefreshToken(t.Context(), makeRefreshToken(t, s.signingKey, refreshJTI, exp, "u-off", localSession.ID), types.SessionMeta{})
	require.ErrorIs(t, err, common.ErrInvalidToken)
}
