package apns

import (
	"context"
	"crypto/ed25519"
	"crypto/mldsa"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
)

func TestLegacySigningKeyRotation(t *testing.T) {
	ctx := t.Context()
	crypto.InitEncryption(crypto.Config{Environment: "development"})
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}, &Device{}, &OutboxEntry{}))
	seed := make([]byte, ed25519.SeedSize)
	publicKey := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			body, readErr := io.ReadAll(r.Body)
			sig, decodeErr := base64.StdEncoding.DecodeString(r.Header.Get(signatureHeader))
			if readErr != nil || decodeErr != nil || !ed25519.Verify(publicKey, body, sig) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusCreated)
		if _, writeErr := w.Write([]byte(`{"channelId":"new"}`)); writeErr != nil {
			t.Errorf("write channel registration response: %v", writeErr)
		}
	}))
	t.Cleanup(relay.Close)
	cfg := &config.Config{ApnsRelayUrl: relay.URL}
	store, err := settingsInternal.NewSettingsService(settingsInternal.SettingsServiceParams{
		Ctx:    ctx,
		DB:     &database.DB{DB: db},
		Config: cfg,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Stop(context.WithoutCancel(ctx))) })
	svc := &ApnsService{
		db:         &database.DB{DB: db},
		settings:   store,
		config:     cfg,
		httpClient: relay.Client(),
	}
	legacy, err := crypto.Encrypt("ed25519:" + base64.StdEncoding.EncodeToString(seed))
	require.NoError(t, err)
	require.NoError(t, store.UpdateSetting(ctx, "apnsEnabled", "true"))
	require.NoError(t, store.UpdateSetting(ctx, "apnsSigningKey", legacy))
	require.NoError(t, store.UpdateSetting(ctx, "apnsChannelId", "old"))
	_, err = svc.IssuePairingToken(ctx)
	require.ErrorContains(t, err, "requires rotation")
	require.Equal(t, legacy, store.GetStringSetting(ctx, "apnsSigningKey"))

	require.NoError(t, svc.RevokeChannel(ctx))
	require.Empty(t, store.GetStringSetting(ctx, "apnsChannelId"))
	require.Empty(t, store.GetStringSetting(ctx, "apnsSigningKey"))

	// A previous revocation may have cleared only the channel ID.
	require.NoError(t, store.UpdateSetting(ctx, "apnsSigningKey", legacy))
	id, signer, err := svc.EnsureChannel(ctx)
	require.NoError(t, err)
	require.Equal(t, "new", id)
	require.Equal(t, "ml-dsa-87", signer.algorithm)
	key, err := mldsa.NewPublicKey(mldsa.MLDSA87(), signer.publicKey)
	require.NoError(t, err)
	_, reloaded, err := svc.EnsureChannel(ctx)
	require.NoError(t, err)
	msg := []byte("pair")
	sig, err := reloaded.sign(msg)
	require.NoError(t, err)
	require.NoError(t, mldsa.Verify(key, msg, sig, nil))
}
