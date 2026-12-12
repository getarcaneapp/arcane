package auth

import (
	"bytes"
	"context"
	"crypto/mldsa"
	"encoding/base64"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwt"
	"github.com/libtnb/sqlite"
	mobyClient "github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"getarcane.dev/arcane/v3/buildables"
	"getarcane.dev/arcane/v3/internal/apikey"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/group"
	"getarcane.dev/arcane/v3/internal/ldap"
	"getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/internal/session"
	"getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/internal/version"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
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
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(
		&settings.SettingVariable{},
		&user.User{},
		&session.UserSession{},
		&environment.Environment{},
		&role.Role{},
		&role.UserRoleAssignment{},
		&group.GroupMember{},
		&group.GroupRoleAssignment{},
		&apikey.ApiKey{},
		&role.ApiKeyPermission{},
		&role.OidcRoleMapping{},
	))
	return &database.DB{DB: db}
}

func newSettingsServiceForAuthTest(t testing.TB, ctx context.Context, db *database.DB) (*settings.SettingsService, error) {
	t.Helper()
	settingsEnv, err := settings.LoadEnv()
	require.NoError(t, err)
	svc, err := settings.NewSettingsService(settings.SettingsServiceParams{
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

func newBootstrapTestVersionService(t *testing.T, db *database.DB) *version.VersionService {
	t.Helper()
	versionSettings, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	require.NoError(t, versionSettings.SetBoolSetting(t.Context(), "updateCheckEnabled", false))
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	dockerClient, err := mobyClient.New(
		mobyClient.WithHost(server.URL),
		mobyClient.WithAPIVersion("1.41"),
	)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = dockerClient.Close()
	})
	return version.NewVersionService(version.VersionServiceParams{
		AppVersion:      "1.2.3",
		Revision:        "revision",
		DockerService:   dockerInternal.NewDockerClientService(t.Context(), nil, versionSettings, dockerInternal.ClientServiceOptions{}).WithClient(dockerClient),
		SettingsService: versionSettings,
	})
}

func newTestSigningKey() *mldsa.PrivateKey {
	key, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		panic(err)
	}
	return key
}

func newTestAuthService() *AuthService {
	return &AuthService{
		signingKey:        newTestSigningKey(),
		browserSigningKey: bytes.Repeat([]byte{0x42}, browserSessionSigningKeySize),
		refreshExpiry:     24 * time.Hour,
		config:            &config.Config{},
		tokens:            NewTokenCache(),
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

func makeAccessToken(t *testing.T, key *mldsa.PrivateKey, subject, id, username string, _ []string, email, displayName string, exp time.Time, sessionIDs ...string) string {
	t.Helper()
	sessionID := ""
	if len(sessionIDs) > 0 {
		sessionID = sessionIDs[0]
	}
	claims := map[string]any{
		"jti":          id,
		"sub":          subject,
		"iat":          time.Now().Unix(),
		"exp":          exp.Unix(),
		"sid":          sessionID,
		"user_id":      id,
		"username":     username,
		"email":        email,
		"display_name": displayName,
		"app_version":  config.Version,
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

func createTestSession(t *testing.T, db *database.DB, userID string, expiresAt time.Time) (*session.UserSession, string) {
	t.Helper()
	sessionSvc := session.NewSessionService(db)
	localSession, refreshJTI, err := sessionSvc.CreateSession(t.Context(), userID, expiresAt, types.SessionMeta{
		UserAgent: "test-agent",
		IPAddress: "127.0.0.1",
	})
	require.NoError(t, err)
	return localSession, refreshJTI
}

func TestVerifyToken_ValidClaims(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	s := newTestAuthService()
	s.userService = userSvc
	s.sessionService = session.NewSessionService(db)

	localUser := &user.User{
		ID:          "u123",
		Username:    "alice",
		Email:       new("a@example.com"),
		DisplayName: new("Alice"),
	}
	_, err := userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	localSession, _ := createTestSession(t, db, "u123", exp)
	token := makeAccessToken(t, s.signingKey, "access", "u123", "alice", []string{"user", "admin"}, "a@example.com", "Alice", exp, localSession.ID)

	verifiedUser, _, _, err := s.VerifyToken(t.Context(), token)

	require.NoError(t, err,
		"VerifyToken error: %v", err)

	assert.Equal(t, "u123", verifiedUser.ID,
		"id %q", verifiedUser.ID)

	assert.Equal(t, "alice", verifiedUser.Username,
		"username %q", verifiedUser.Username)

	assert.False(t, verifiedUser.Email == nil || *verifiedUser.Email != "a@example.com",
		"email %v", verifiedUser.Email)

	assert.False(t, verifiedUser.DisplayName == nil || *verifiedUser.DisplayName != "Alice",
		"displayName %v", verifiedUser.DisplayName)
}

func TestVerifyToken_RejectsNonMLDSAAlg(t *testing.T) {
	s := newTestAuthService()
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
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	s := newTestAuthService()
	s.userService = userSvc
	s.sessionService = session.NewSessionService(db)

	localUser := &user.User{
		ID:       "u1",
		Username: "bob",
	}
	_, err := userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	exp := time.Now().Add(-1 * time.Minute)
	token := makeAccessToken(t, s.signingKey, "access", "u1", "bob", []string{"user"}, "", "", exp)

	_, _, _, err = s.VerifyToken(t.Context(), token)

	assert.ErrorIs(t, err, common.ErrExpiredToken,
		"want ErrExpiredToken, got %v", err)
}

func TestVerifyToken_InvalidSubject(t *testing.T) {
	s := newTestAuthService()
	exp := time.Now().Add(5 * time.Minute)
	token := makeAccessToken(t, s.signingKey, "refresh", "u1", "bob", []string{"user"}, "", "", exp)

	_, _, _, err := s.VerifyToken(t.Context(), token)
	require.ErrorIs(t, err, common.ErrTokenValidation)
}

func TestVerifyToken_InvalidSignature(t *testing.T) {
	s := newTestAuthService()
	exp := time.Now().Add(5 * time.Minute)
	otherKey := newTestSigningKey()

	token := makeAccessToken(t, otherKey, "access", "u1", "bob", []string{"user"}, "", "", exp)

	_, _, _, err := s.VerifyToken(t.Context(), token)

	assert.ErrorIs(t, err, common.ErrInvalidToken,
		"want common.ErrInvalidToken, got %v", err)
}

func TestVerifyToken_MissingUserID(t *testing.T) {
	s := newTestAuthService()
	exp := time.Now().Add(5 * time.Minute)
	token := makeAccessToken(t, s.signingKey, "access", "", "bob", []string{"user"}, "", "", exp)

	_, _, _, err := s.VerifyToken(t.Context(), token)
	require.ErrorIs(t, err, common.ErrTokenValidation)
}

func TestGenerateUsernameFromEmail(t *testing.T) {
	u := generateUsernameFromEmail("john.doe@example.com", "sub-abcdef01")

	assert.Equal(t, "john.doe", u,
		"username %q", u)

	u2 := generateUsernameFromEmail("", "1234567890abcdef")

	assert.Equal(t, "user_90abcdef", u2,
		"fallback username %q", u2)

	u3 := generateUsernameFromEmail("", "short")

	assert.Equal(t, "user_short", u3,
		"short subject username %q", u3)
}

func TestUniqueOidcUsername(t *testing.T) {
	u := uniqueOidcUsername("alice", "1234567890abcdef")

	assert.Equal(t, "alice_90abcdef", u,
		"suffixed username %q", u)

	u2 := uniqueOidcUsername("alice", "short")

	assert.Equal(t, "alice_short", u2,
		"short subject username %q", u2)
}

func TestVerifyToken_VersionMismatch(t *testing.T) {
	s := newTestAuthService()
	exp := time.Now().Add(5 * time.Minute)

	oldVersion := config.Version
	config.Version = "1.0.0"
	token := makeAccessToken(t, s.signingKey, "access", "u1", "bob", []string{"user"}, "", "", exp, "session-version-mismatch")
	config.Version = "2.0.0"

	_, _, _, err := s.VerifyToken(t.Context(), token)

	assert.ErrorIs(t, err, common.ErrTokenVersionMismatch,
		"want ErrTokenVersionMismatch, got %v", err)

	config.Version = oldVersion
}

func TestRefreshToken_Valid(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s := newTestAuthService()
	s.userService = userSvc
	s.settingsService = settingsSvc
	s.sessionService = session.NewSessionService(db)

	localUser := &user.User{
		ID:       "u-refresh",
		Username: "refresh-user",
	}
	_, err = userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	localSession, refreshJTI := createTestSession(t, db, "u-refresh", exp)
	token := makeRefreshToken(t, s.signingKey, refreshJTI, exp, "u-refresh", localSession.ID)

	tokenPair, err := s.RefreshToken(t.Context(), token, types.SessionMeta{})
	require.NoError(t, err)
	require.NotNil(t, tokenPair)
	require.NotEmpty(t, tokenPair.AccessToken)
	require.NotEmpty(t, tokenPair.BrowserToken)
	require.NotEmpty(t, tokenPair.RefreshToken)
	require.Less(t, len(tokenPair.BrowserToken), 1024)

	accessAlgorithm, ok := signedTokenAlgorithm(tokenPair.AccessToken)
	require.True(t, ok)
	require.Equal(t, jwa.MLDSA87().String(), accessAlgorithm)
	browserAlgorithm, ok := signedTokenAlgorithm(tokenPair.BrowserToken)
	require.True(t, ok)
	require.Equal(t, jwa.HS512().String(), browserAlgorithm)
	refreshAlgorithm, ok := signedTokenAlgorithm(tokenPair.RefreshToken)
	require.True(t, ok)
	require.Equal(t, jwa.MLDSA87().String(), refreshAlgorithm)
}

func TestRefreshToken_VersionMismatchRotates(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s := newTestAuthService()
	s.userService = userSvc
	s.settingsService = settingsSvc
	s.sessionService = session.NewSessionService(db)

	localUser := &user.User{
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
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	s := newTestAuthService()
	s.userService = userSvc
	s.sessionService = session.NewSessionService(db)

	localUser := &user.User{
		ID:       "u-revoked",
		Username: "revoked-user",
	}
	_, err := userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	localSession, _ := createTestSession(t, db, localUser.ID, exp)
	token := makeAccessToken(t, s.signingKey, "access", localUser.ID, localUser.Username, []string{"user"}, "", "", exp, localSession.ID)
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
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	s := newTestAuthService()
	s.userService = userSvc
	s.sessionService = session.NewSessionService(db)

	localUser := &user.User{
		ID:       "u-no-sid",
		Username: "no-sid-user",
	}
	_, err := userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	token := makeAccessToken(t, s.signingKey, "access", localUser.ID, localUser.Username, []string{"user"}, "", "", time.Now().Add(5*time.Minute))

	_, _, _, err = s.VerifyToken(t.Context(), token)
	require.ErrorIs(t, err, common.ErrTokenValidation)
}

func TestRevokeSessionThenVerifyTokenFails(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	s := newTestAuthService()
	s.userService = userSvc
	s.sessionService = session.NewSessionService(db)

	localUser := &user.User{
		ID:       "u-logout",
		Username: "logout-user",
	}
	_, err := userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	localSession, _ := createTestSession(t, db, localUser.ID, exp)
	token := makeAccessToken(t, s.signingKey, "access", localUser.ID, localUser.Username, []string{"user"}, "", "", exp, localSession.ID)
	require.NoError(t, s.RevokeSession(t.Context(), localSession.ID))

	_, _, _, err = s.VerifyToken(t.Context(), token)
	require.ErrorIs(t, err, common.ErrSessionRevoked)
}

func TestVerifyToken_RejectsRevokedCachedSession(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	s := newTestAuthService()
	s.userService = userSvc
	s.sessionService = session.NewSessionService(db)

	localUser := &user.User{
		ID:       "u-cached-revoked",
		Username: "cached-revoked-user",
	}
	_, err := userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	sessionRecord, _ := createTestSession(t, db, localUser.ID, exp)
	token := makeAccessToken(t, s.signingKey, "access", localUser.ID, localUser.Username, []string{"user"}, "", "", exp, sessionRecord.ID)

	_, _, _, err = s.VerifyToken(t.Context(), token)
	require.NoError(t, err)
	require.NoError(t, s.RevokeSession(t.Context(), sessionRecord.ID))

	_, _, _, err = s.VerifyToken(t.Context(), token)
	require.ErrorIs(t, err, common.ErrSessionRevoked, "expected cached access token to be rejected after revocation, got %v", err)
}

func TestRefreshToken_RotatesJTI(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s := newTestAuthService()
	s.userService = userSvc
	s.settingsService = settingsSvc
	s.sessionService = session.NewSessionService(db)

	localUser := &user.User{
		ID:       "u-rotate",
		Username: "rotate-user",
	}
	_, err = userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	localSession, refreshJTI := createTestSession(t, db, localUser.ID, exp)
	token := makeRefreshToken(t, s.signingKey, refreshJTI, exp, localUser.ID, localSession.ID)

	tokenPair, err := s.RefreshToken(t.Context(), token, types.SessionMeta{})
	require.NoError(t, err)
	require.NotEmpty(t, tokenPair.RefreshToken)

	_, err = s.RefreshToken(t.Context(), token, types.SessionMeta{})
	require.ErrorIs(t, err, common.ErrInvalidToken)
}

func TestRefreshToken_AcceptsBrowserRefreshToken(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s := newTestAuthService()
	s.userService = userSvc
	s.settingsService = settingsSvc
	s.sessionService = session.NewSessionService(db)

	localUser := &user.User{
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

func TestRefreshToken_RejectsRevokedSession(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s := newTestAuthService()
	s.userService = userSvc
	s.settingsService = settingsSvc
	s.sessionService = session.NewSessionService(db)

	localUser := &user.User{
		ID:       "u-refresh-revoked",
		Username: "refresh-revoked-user",
	}
	_, err = userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	exp := time.Now().Add(5 * time.Minute)
	localSession, refreshJTI := createTestSession(t, db, localUser.ID, exp)
	require.NoError(t, s.RevokeSession(t.Context(), localSession.ID))
	token := makeRefreshToken(t, s.signingKey, refreshJTI, exp, localUser.ID, localSession.ID)

	_, err = s.RefreshToken(t.Context(), token, types.SessionMeta{})
	require.ErrorIs(t, err, common.ErrSessionRevoked)
}

func TestChangePassword_RevokesAllSessions(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s := newTestAuthService()
	s.userService = userSvc
	s.settingsService = settingsSvc
	s.sessionService = session.NewSessionService(db)

	passwordHash, err := userSvc.HashPassword(t.Context(), "old-password")
	require.NoError(t, err)
	localUser := &user.User{
		ID:           "u-password",
		Username:     "password-user",
		PasswordHash: passwordHash,
	}
	_, err = userSvc.CreateUser(t.Context(), localUser)
	require.NoError(t, err)

	sessionA, _ := createTestSession(t, db, localUser.ID, time.Now().Add(time.Hour))
	sessionB, _ := createTestSession(t, db, localUser.ID, time.Now().Add(time.Hour))

	require.NoError(t, s.ChangePassword(t.Context(), ChangePasswordRequest{
		UserID:          localUser.ID,
		CurrentPassword: "old-password",
		NewPassword:     "New-password1!",
	}))

	sessionA, err = s.sessionService.GetSessionByID(t.Context(), sessionA.ID)
	require.NoError(t, err)
	sessionB, err = s.sessionService.GetSessionByID(t.Context(), sessionB.ID)
	require.NoError(t, err)
	require.NotNil(t, sessionA.RevokedAt)
	require.NotNil(t, sessionB.RevokedAt)
}

func TestChangePassword_KeepsCurrentSessionAlive(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s := newTestAuthService()
	s.userService = userSvc
	s.settingsService = settingsSvc
	s.sessionService = session.NewSessionService(db)

	passwordHash, err := userSvc.HashPassword(t.Context(), "old-password")
	require.NoError(t, err)
	localUser := &user.User{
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
	s := newTestAuthService()
	tests := []struct {
		wantErr     error
		user        *user.User
		name        string
		operationID string
	}{
		{name: "flagged user reads own identity", user: &user.User{RequiresPasswordChange: true}, operationID: "get-current-user"},
		{name: "flagged user loads bootstrap", user: &user.User{RequiresPasswordChange: true}, operationID: "get-session-bootstrap"},
		{name: "flagged user changes password", user: &user.User{RequiresPasswordChange: true}, operationID: "change-password"},
		{name: "flagged user logs out", user: &user.User{RequiresPasswordChange: true}, operationID: "logout"},
		{name: "flagged user creates user", user: &user.User{RequiresPasswordChange: true}, operationID: "create-user", wantErr: common.ErrForbidden},
		{name: "flagged user on echo route", user: &user.User{RequiresPasswordChange: true}, wantErr: common.ErrForbidden},
		{name: "unflagged user creates user", user: &user.User{}, operationID: "create-user"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := s.RequirePasswordChanged(tt.user, tt.operationID)
			if tt.wantErr == nil || buildables.HasBuildFeature("autologin") {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.wantErr)
			require.ErrorIs(t, err, ErrPasswordChangeRequired)
		})
	}
}

func TestRefreshToken_RejectsNonHMACAlg(t *testing.T) {
	s := newTestAuthService()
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

func TestGetOidcConfigurationStatus(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	s := newTestAuthService()
	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s.settingsService = settingsSvc

	status, err := s.GetOidcConfigurationStatus(t.Context())
	require.NoError(t, err)
	assert.False(t, status.MergeAccounts)
	assert.Empty(t, status.ProviderName)
	assert.Empty(t, status.ProviderLogoUrl)

	t.Setenv("ARCANE_OIDC_PROVIDER_NAME", "Env Provider")
	t.Setenv("ARCANE_OIDC_PROVIDER_LOGO_URL", "https://example.com/logo.png")
	settingsSvc, err = newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s.settingsService = settingsSvc

	status, err = s.GetOidcConfigurationStatus(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "Env Provider", status.ProviderName)
	assert.Equal(t, "https://example.com/logo.png", status.ProviderLogoUrl)
}

func TestFindOrCreateOidcUser_MergeEnabled_EmailNotVerified_NoExistingUser_CreatesNewUser(t *testing.T) {
	ctx := t.Context()
	db := setupAuthServiceTestDB(t)

	settingsSvc, err := newSettingsServiceForAuthTest(t, ctx, db)
	require.NoError(t, err)
	require.NoError(t, settingsSvc.SetBoolSetting(ctx, "oidcMergeAccounts", true))

	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	authSvc := newTestAuthService()
	authSvc.userService = userSvc
	authSvc.settingsService = settingsSvc
	authSvc.db = db
	authSvc.roleService = role.NewRoleService(db)

	existing := &user.User{ID: "existing-canonical-identity", Username: "José", Email: new("néw@example.com")}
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
	otherInfo := userInfo
	otherInfo.Subject = "another-subject"
	otherInfo.Email = "other@example.com"
	other, isNew, err := authSvc.findOrCreateOidcUser(ctx, otherInfo, &types.OidcTokenResponse{AccessToken: "other-token"})
	require.NoError(t, err)
	require.True(t, isNew)
	require.NotEqual(t, created.ID, other.ID)
	require.NotEqual(t, created.Username, other.Username)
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
		{name: "missing claim with empty extra rejected", extra: map[string]any{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db := setupAuthServiceTestDB(t)

			settingsSvc, err := newSettingsServiceForAuthTest(t, ctx, db)
			require.NoError(t, err)
			require.NoError(t, settingsSvc.SetBoolSetting(ctx, "oidcMergeAccounts", true))

			userSvc := user.NewUserService(user.UserServiceParams{
				DB:                   db,
				RoleService:          role.NewRoleService(db),
				RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
			})
			email := "existing@example.com"
			existing := &user.User{ID: "u1", Username: "existing", Email: &email}
			_, err = userSvc.CreateUser(ctx, existing)
			require.NoError(t, err)

			authSvc := newTestAuthService()
			authSvc.userService = userSvc
			authSvc.settingsService = settingsSvc
			authSvc.db = db
			authSvc.roleService = role.NewRoleService(db)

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
			require.NoError(t, db.Model(&user.User{}).Count(&userCount).Error)
			require.Equal(t, int64(1), userCount, "no separate account should be created")
			var roleAssignments int64
			require.NoError(t, db.Model(&role.UserRoleAssignment{}).Where("user_id = ?", existing.ID).Count(&roleAssignments).Error)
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
			name: "updates verified email and name",
			userInfo: types.OidcUserInfo{
				Subject:       "sub-sync",
				Email:         "new@example.com",
				EmailVerified: true,
				Name:          "New Name",
				Extra:         map[string]any{"email_verified": true},
			},
			wantEmail:       "new@example.com",
			wantDisplayName: "New Name",
		},
		{
			name: "updates display name from given and family name and preserves stored email on empty claim",
			userInfo: types.OidcUserInfo{
				Subject:    "sub-sync",
				GivenName:  "Jane",
				FamilyName: "Doe",
			},
			wantEmail:       "old@example.com",
			wantDisplayName: "Jane Doe",
		},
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
		{
			name:          "updates verified email when account merging is enabled",
			mergeAccounts: true,
			userInfo: types.OidcUserInfo{
				Subject:       "sub-sync",
				Email:         "verified-merge@example.com",
				EmailVerified: true,
				Name:          "Merge Verified",
				Extra:         map[string]any{"email_verified": true},
			},
			wantEmail:       "verified-merge@example.com",
			wantDisplayName: "Merge Verified",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db := setupAuthServiceTestDB(t)

			settingsSvc, err := newSettingsServiceForAuthTest(t, ctx, db)
			require.NoError(t, err)
			require.NoError(t, settingsSvc.SetBoolSetting(ctx, "oidcMergeAccounts", tc.mergeAccounts))

			userSvc := user.NewUserService(user.UserServiceParams{
				DB:                   db,
				RoleService:          role.NewRoleService(db),
				RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
			})
			authSvc := newTestAuthService()
			authSvc.userService = userSvc
			authSvc.settingsService = settingsSvc
			authSvc.db = db
			authSvc.roleService = role.NewRoleService(db)

			linked := &user.User{
				ID:            "u-linked",
				Username:      "alice",
				Email:         new("old@example.com"),
				DisplayName:   new("Old Name"),
				OidcSubjectId: new("sub-sync"),
			}
			_, err = userSvc.CreateUser(ctx, linked)
			require.NoError(t, err)

			if tc.otherUserEmail != "" {
				other := &user.User{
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

func TestAuthenticateLocalPrimary_EmailFallback(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	s := newTestAuthService()
	s.userService = userSvc
	s.settingsService = settingsSvc

	hash, err := userSvc.HashPassword(t.Context(), "hunter22!")
	require.NoError(t, err)
	dupHash, err := userSvc.HashPassword(t.Context(), "dup-two-pass!")
	require.NoError(t, err)
	for _, u := range []*user.User{
		{ID: "u-email-login", Username: "bob", Email: new("bob@example.com"), PasswordHash: hash},
		{ID: "u-dup-1", Username: "dup1", Email: new("dup@example.com"), PasswordHash: hash},
		{ID: "u-carol", Username: "carol@example.com", Email: new("carol@example.com"), PasswordHash: hash},
		{ID: "u-col-a", Username: "owner@example.com", PasswordHash: hash},
		{ID: "u-col-b", Username: "colb", Email: new("owner@example.com"), PasswordHash: dupHash},
	} {
		_, err = userSvc.CreateUser(t.Context(), u)
		require.NoError(t, err)
	}

	require.NoError(t, db.Create(&user.User{ID: "u-unicode", Username: "José", Email: new("josé@example.com"), PasswordHash: hash}).Error)
	require.NoError(t, db.Create(&user.User{ID: "u-decomposed", Username: "Jose\u0301", Email: new("jose\u0301@example.com"), PasswordHash: hash}).Error)
	require.NoError(t, db.Create(&user.User{ID: "u-dup-2", Username: "dup2", Email: new("dup@example.com"), PasswordHash: dupHash}).Error)
	require.NoError(t, db.Create(&user.User{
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
		{name: "composed email", login: "josé@example.com", password: "hunter22!", wantID: "u-unicode"},
		{name: "decomposed email stays distinct", login: "jose\u0301@example.com", password: "hunter22!", wantID: "u-decomposed"},
		{name: "legacy username whitespace", login: " Jose\u0301 ", password: "hunter22!", wantID: "u-legacy-spaces"},
		{name: "legacy email whitespace", login: " spaced@example.com ", password: "hunter22!", wantID: "u-legacy-spaces"},
		{name: "username whitespace is not a new alias", login: " José ", password: "hunter22!", wantErr: ErrInvalidCredentials},
		{name: "email whitespace is not a new alias", login: " josé@example.com ", password: "hunter22!", wantErr: ErrInvalidCredentials},
		{name: "password not trimmed", login: "José", password: " hunter22! ", wantErr: ErrInvalidCredentials},
		{name: "email resolves user", login: "bob@example.com", password: "hunter22!", wantID: "u-email-login"},
		{name: "unknown email", login: "nobody@example.com", password: "hunter22!", wantErr: ErrInvalidCredentials},
		{name: "duplicate email rejected", login: "dup@example.com", password: "dup-two-pass!", wantErr: ErrInvalidCredentials},
		{name: "username equal to own email", login: "carol@example.com", password: "hunter22!", wantID: "u-carol"},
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

func TestGetSessionBootstrap(t *testing.T) {
	tests := []struct {
		name    string
		ps      *authz.PermissionSet
		wantEnv []string
	}{
		{
			name:    "global list permission returns every environment",
			ps:      &authz.PermissionSet{Global: map[string]struct{}{authz.PermEnvironmentsList: {}}},
			wantEnv: []string{"env-a", "env-b"},
		},
		{
			name:    "environment grants restrict the list",
			ps:      &authz.PermissionSet{PerEnv: map[string]map[string]struct{}{"env-b": {authz.PermEnvironmentsList: {}}}},
			wantEnv: []string{"env-b"},
		},
		{
			name:    "missing permissions return no environments",
			wantEnv: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupAuthServiceTestDB(t)
			userSvc := user.NewUserService(user.UserServiceParams{
				DB:                   db,
				RoleService:          role.NewRoleService(db),
				RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
			})
			_, err := userSvc.CreateUser(t.Context(), &user.User{
				ID:       "u-bootstrap",
				Username: "bootstrap",
			})
			require.NoError(t, err)
			require.NoError(t, db.Create(&[]environment.Environment{
				{ID: "env-a", Name: "A", Enabled: true},
				{ID: "env-b", Name: "B", Enabled: true},
			}).Error)
			s := &AuthService{
				userService: userSvc,
				environmentLister: environment.NewLister(environment.ListerParams{
					DB:             db,
					Tunnels:        agent.NewTunnelRegistry(),
					Config:         &config.Config{LocalDockerEnabled: true},
					LocalHostStats: environment.NewLocalHostStats(),
				}),
				versionService: newBootstrapTestVersionService(t, db),
			}

			bootstrap, err := s.GetSessionBootstrap(t.Context(), "u-bootstrap", tt.ps)

			require.NoError(t, err)
			assert.Equal(t, "u-bootstrap", bootstrap.User.ID)
			assert.Equal(t, "v1.2.3", bootstrap.Version.CurrentVersion)
			assert.True(t, bootstrap.Environments.Success)
			envIDs := make([]string, 0, len(bootstrap.Environments.Data))
			for _, env := range bootstrap.Environments.Data {
				envIDs = append(envIDs, env.ID)
			}
			assert.ElementsMatch(t, tt.wantEnv, envIDs)
		})
	}

	t.Run("unknown user fails", func(t *testing.T) {
		db := setupAuthServiceTestDB(t)
		s := &AuthService{
			userService: user.NewUserService(user.UserServiceParams{
				DB:                   db,
				RoleService:          role.NewRoleService(db),
				RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
			}),
			environmentLister: environment.NewLister(environment.ListerParams{
				DB:             db,
				Tunnels:        agent.NewTunnelRegistry(),
				Config:         &config.Config{LocalDockerEnabled: true},
				LocalHostStats: environment.NewLocalHostStats(),
			}),
			versionService: newBootstrapTestVersionService(t, db),
		}

		_, err := s.GetSessionBootstrap(t.Context(), "missing", nil)

		require.Error(t, err)
	})
}

func TestAuthenticateLocalPrimary_LdapUsers(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	roles := role.NewRoleService(db)
	settingsSvc, err := newSettingsServiceForAuthTest(t, t.Context(), db)
	require.NoError(t, err)
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          roles,
		SettingsService:      settingsSvc,
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	s := newTestAuthService()
	s.userService = userSvc
	s.settingsService = settingsSvc
	s.ldapService, err = ldap.NewLdapService(ldap.LdapServiceParams{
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
	for _, u := range []*user.User{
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
			name:     "unreachable directory looks like a wrong password",
			settings: map[string]string{"authLocalEnabled": "false", "ldapEnabled": "true", "ldapUrl": "ldap://127.0.0.1:1"},
			login:    "ldapuser",
			password: "secret",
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
		userService: user.NewUserService(user.UserServiceParams{
			DB:                   db,
			RoleService:          role.NewRoleService(db),
			RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
		}),
		sessionService: session.NewSessionService(db),
		tokens:         NewTokenCache(),
	}
	require.NoError(t, db.Create(&user.User{ID: "u-live", Username: "live"}).Error)
	exp := time.Now().Add(5 * time.Minute)
	revoked, _ := createTestSession(t, db, "u-live", exp)
	kept, _ := createTestSession(t, db, "u-live", exp)

	require.NoError(t, s.CheckSessionActive(t.Context(), "u-live", revoked.ID))
	require.NoError(t, s.RevokeSession(t.Context(), revoked.ID))
	require.ErrorIs(t, s.CheckSessionActive(t.Context(), "u-live", revoked.ID), common.ErrSessionRevoked)

	require.NoError(t, s.CheckSessionActive(t.Context(), "u-live", kept.ID))
	require.NoError(t, db.Model(&user.User{}).Where("id = ?", "u-live").Update("disabled", true).Error)
	require.ErrorIs(t, s.CheckSessionActive(t.Context(), "u-live", kept.ID), common.ErrUserDisabled)
}

func TestVerifyToken_RejectsDisabledUser(t *testing.T) {
	db := setupAuthServiceTestDB(t)
	userSvc := user.NewUserService(user.UserServiceParams{
		DB:                   db,
		RoleService:          role.NewRoleService(db),
		RevokeSessionsExcept: session.RevokeAllUserSessionsExceptInDB,
	})
	s := newTestAuthService()
	s.userService = userSvc
	s.sessionService = session.NewSessionService(db)
	require.NoError(t, db.Create(&user.User{ID: "u-off", Username: "off", Disabled: true}).Error)

	exp := time.Now().Add(5 * time.Minute)
	localSession, refreshJTI := createTestSession(t, db, "u-off", exp)
	token := makeAccessToken(t, s.signingKey, "access", "u-off", "off", nil, "", "", exp, localSession.ID)

	_, _, _, err := s.VerifyToken(t.Context(), token)
	require.ErrorIs(t, err, common.ErrInvalidToken)

	_, err = s.RefreshToken(t.Context(), makeRefreshToken(t, s.signingKey, refreshJTI, exp, "u-off", localSession.ID), types.SessionMeta{})
	require.ErrorIs(t, err, common.ErrInvalidToken)
}
