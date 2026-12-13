package admin

import (
	"bytes"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	passkeyInternal "getarcane.dev/arcane/v3/internal/passkey"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/types/v3"
)

func newResetMFATestDB(t *testing.T) *database.DB {
	t.Helper()
	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(
		&userInternal.User{},
		&sessionInternal.UserSession{},
		&passkeyInternal.Passkey{},
		&passkeyInternal.PasskeyCeremony{},
		&passkeyInternal.AuthTransaction{},
		&passkeyInternal.PasskeyRecoveryCode{},
	))

	db := &database.DB{DB: gormDB}
	t.Cleanup(func() {
		require.NoError(t, db.Close())
	})
	return db
}

func TestEnsureMFAResetEnabled(t *testing.T) {
	require.ErrorContains(t, ensureMFAResetEnabled(&config.Config{}), "ARCANE_ALLOW_CLI_MFA_RESET=true")
	require.NoError(t, ensureMFAResetEnabled(&config.Config{AllowCLIMFAReset: true}))
}

func TestConfirmMFAReset(t *testing.T) {
	var output bytes.Buffer
	require.NoError(t, confirmMFAReset(bytes.NewBufferString("RESET\n"), &output, "alice"))
	require.Contains(t, output.String(), "alice")

	output.Reset()
	require.ErrorContains(t, confirmMFAReset(bytes.NewBufferString("cancel\n"), &output, "alice"), "cancelled")
}

func TestResetMFACommandServiceStatePreservesPasskey(t *testing.T) {
	db := newResetMFATestDB(t)
	ctx := t.Context()
	user := &userInternal.User{
		ID:                "mfa-reset-user",
		Username:          "alice",
		PasskeyMFAEnabled: true,
	}
	require.NoError(t, db.Create(user).Error)
	passkeyRecord := &passkeyInternal.Passkey{
		ID:           "mfa-reset-passkey",
		UserID:       user.ID,
		RPID:         "arcane.example.test",
		CredentialID: []byte("credential"),
		PublicKey:    []byte("public-key"),
		Name:         "Alice's key",
	}
	require.NoError(t, db.Create(passkeyRecord).Error)
	sessionService := sessionInternal.NewSessionService(db)
	firstSession, _, err := sessionService.CreateSession(ctx, user.ID, time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)
	secondSession, _, err := sessionService.CreateSession(ctx, user.ID, time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)
	require.NoError(t, db.Create(&passkeyInternal.PasskeyRecoveryCode{
		ID:       "mfa-reset-code",
		UserID:   user.ID,
		CodeHash: "stored-hash",
	}).Error)
	transaction := &passkeyInternal.AuthTransaction{
		ID:        "mfa-reset-transaction",
		Kind:      "mfa",
		UserID:    user.ID,
		Source:    sessionInternal.UserSessionSourceLocal,
		Status:    "pending",
		ExpiresAt: time.Now().Add(time.Minute),
	}
	require.NoError(t, db.Create(transaction).Error)
	require.NoError(t, db.Create(&passkeyInternal.PasskeyCeremony{
		ID:                "mfa-reset-ceremony",
		Purpose:           "mfa",
		UserID:            new(user.ID),
		AuthTransactionID: new(transaction.ID),
		RPID:              passkeyRecord.RPID,
		SessionData:       "{}",
		ExpiresAt:         time.Now().Add(time.Minute),
	}).Error)

	service := passkeyInternal.NewPasskeyService(db, &config.Config{AppUrl: "https://arcane.example.test"}, func(string) {})
	require.NoError(t, service.ResetMFAForUser(ctx, user.ID))

	var updatedUser userInternal.User
	require.NoError(t, db.Where("id = ?", user.ID).First(&updatedUser).Error)
	require.False(t, updatedUser.PasskeyMFAEnabled)
	var count int64
	require.NoError(t, db.Model(&passkeyInternal.PasskeyRecoveryCode{}).Where("user_id = ?", user.ID).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, db.Model(&passkeyInternal.PasskeyCeremony{}).Where("user_id = ?", user.ID).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, db.Model(&passkeyInternal.AuthTransaction{}).Where("user_id = ?", user.ID).Count(&count).Error)
	require.Zero(t, count)

	var preserved passkeyInternal.Passkey
	require.NoError(t, db.Where("id = ?", passkeyRecord.ID).First(&preserved).Error)
	require.Equal(t, passkeyRecord.ID, preserved.ID)
	first, err := sessionService.GetSessionByID(ctx, firstSession.ID)
	require.NoError(t, err)
	require.NotNil(t, first.RevokedAt)
	second, err := sessionService.GetSessionByID(ctx, secondSession.ID)
	require.NoError(t, err)
	require.NotNil(t, second.RevokedAt)
}
