package oidc

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"golang.org/x/oauth2"
	"gorm.io/gorm"

	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
)

func TestValidateMobileRedirectURI(t *testing.T) {
	ctx := t.Context()
	settingsService, err := newSettingsServiceForTest(t, ctx, setupSettingsTestDB(t))
	require.NoError(t, err)
	require.NoError(t, settingsService.UpdateSetting(ctx, "oidcMobileRedirectUris", "arcane-mobile://oidc-callback, arcane-mobile://oauth"))
	s := &OidcService{settingsService: settingsService}

	cases := []struct {
		name    string
		uri     string
		wantErr bool
	}{
		{"exact match first", "arcane-mobile://oidc-callback", false},
		{"exact match second", "arcane-mobile://oauth", false},
		{"empty rejected", "", true},
		{"scheme-only attack", "arcane-mobile://attacker", true},
		{"different scheme", "https://oidc-callback", true},
		{"trailing-slash mismatch", "arcane-mobile://oidc-callback/", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			validateErr := s.ValidateMobileRedirectURI(ctx, tc.uri)

			require.Equal(t, tc.wantErr, validateErr != nil,
				"ValidateMobileRedirectURI(%q): wantErr=%v got err=%v", tc.uri, tc.wantErr, validateErr)
		})
	}
}

func TestDecodeOidcStateRejectsUnsignedAndEmptyNonce(t *testing.T) {
	ctx := t.Context()
	crypto.InitEncryption(crypto.Config{Environment: "development"})
	settingsService, err := newSettingsServiceForTest(t, ctx, setupSettingsTestDB(t))
	require.NoError(t, err)
	s := &OidcService{settingsService: settingsService}
	key, err := settingsService.EnsureBrowserSessionSigningKey(ctx)
	require.NoError(t, err)

	encode := func(nonce string) (string, string) {
		stateJSON, marshalErr := json.Marshal(OidcState{CreatedAt: time.Now(), State: "s", Nonce: nonce, CodeVerifier: "v"})
		require.NoError(t, marshalErr)
		payload := base64.RawURLEncoding.EncodeToString(stateJSON)
		return payload, payload + "." + base64.RawURLEncoding.EncodeToString(oidcStateMAC(key, payload))
	}

	payload, signed := encode("n")
	state, err := s.decodeOidcState(ctx, signed)
	require.NoError(t, err)
	require.Equal(t, "n", state.Nonce)

	_, err = s.decodeOidcState(ctx, payload)
	require.Error(t, err, "unsigned state must be rejected")

	forged, _ := encode("other")
	_, err = s.decodeOidcState(ctx, forged+signed[len(payload):])
	require.Error(t, err, "tampered state must be rejected")

	_, signedEmpty := encode("")
	_, err = s.decodeOidcState(ctx, signedEmpty)
	require.Error(t, err, "empty nonce must be rejected")
}

func TestBuildUserInfo_PictureClaim(t *testing.T) {
	cases := []struct {
		claims      map[string]any
		name        string
		wantPicture string
	}{
		{
			name: "extracts picture claim from userinfo",
			claims: map[string]any{
				"sub":     "user-1",
				"picture": "https://id.example.com/api/users/user-1/profile-picture.png",
			},
			wantPicture: "https://id.example.com/api/users/user-1/profile-picture.png",
		},
		{
			name: "leaves picture empty when claim omitted",
			claims: map[string]any{
				"sub": "user-2",
			},
			wantPicture: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				require.NoError(t, json.MarshalWrite(w, tc.claims))
			}))
			t.Cleanup(server.Close)

			s := &OidcService{httpClient: server.Client()}
			cfg := &settingsInternal.OidcConfig{UserinfoEndpoint: server.URL}
			token := &oauth2.Token{AccessToken: "at", TokenType: "Bearer"}

			userInfo, _, err := s.buildUserInfo(t.Context(), nil, cfg, token, nil, "")
			require.NoError(t, err)
			require.Equal(t, tc.wantPicture, userInfo.Picture)
		})
	}
}

func setupSettingsTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}))
	return &database.DB{DB: db}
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
