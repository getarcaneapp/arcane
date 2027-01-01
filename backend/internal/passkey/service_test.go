package passkey

import (
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	"getarcane.dev/types/v3"
)

func newPasskeyServiceTestDB(t *testing.T) *database.DB {
	t.Helper()
	return databaseTesting.New(t)
}

func newPasskeyServiceForTest(t *testing.T, db *database.DB) *PasskeyService {
	t.Helper()
	return NewPasskeyService(db, &config.Config{AppUrl: "https://arcane.example.test"}, func(string) {})
}

func createPasskeyTestUser(t *testing.T, db *database.DB, id string) *database.User {
	t.Helper()
	user := &database.User{
		ID:           id,
		Username:     id,
		PasswordHash: "stored-password-hash",
		TimeFormat:   types.TimeFormatAuto,
	}
	require.NoError(t, db.CreateUser(t.Context(), database.CreateUserParams(*user)))
	return user
}

func createPasskeyTestCredential(t *testing.T, db *database.DB, service *PasskeyService, userID, id string) *database.Passkey {
	t.Helper()
	credential := &database.Passkey{
		ID:           id,
		UserID:       userID,
		RpID:         service.rpID,
		CredentialID: []byte("credential-" + id),
		PublicKey:    []byte("public-key-" + id),
		Transports:   database.StringSlice{"internal"},
		Name:         "Test passkey",
		CreatedAt:    time.Now(),
	}
	require.NoError(t, db.CreatePasskey(t.Context(), database.CreatePasskeyParams(*credential)))
	return credential
}

func TestPasskeyService_BeginPasskeyLoginStoresAndConsumesCeremony(t *testing.T) {
	db := newPasskeyServiceTestDB(t)
	service := newPasskeyServiceForTest(t, db)
	ctx := t.Context()

	challenge, err := service.BeginPasskeyLogin(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, challenge.CeremonyID)
	require.NotNil(t, challenge.Options)

	var ceremony database.PasskeyCeremony
	require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT purpose, rp_id, user_id, session_data, expires_at FROM passkey_ceremonies WHERE id = ?", challenge.CeremonyID).
		Scan(&ceremony.Purpose, &ceremony.RpID, &ceremony.UserID, &ceremony.SessionData, &ceremony.ExpiresAt))
	require.Equal(t, passkeyCeremonyPurposeLogin, ceremony.Purpose)
	require.Equal(t, service.rpID, ceremony.RpID)
	require.Empty(t, ceremony.UserID)
	require.NotEmpty(t, ceremony.SessionData)
	require.WithinDuration(t, challenge.ExpiresAt, ceremony.ExpiresAt, time.Second)

	_, err = service.FinishPasskeyLogin(ctx, challenge.CeremonyID, []byte(`{}`))
	require.ErrorIs(t, err, ErrPasskeyResponse)

	var consumedAt *time.Time
	require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT consumed_at FROM passkey_ceremonies WHERE id = ?", challenge.CeremonyID).Scan(&consumedAt))
	require.NotNil(t, consumedAt)

	_, err = service.FinishPasskeyLogin(ctx, challenge.CeremonyID, []byte(`{}`))
	require.ErrorIs(t, err, ErrPasskeyCeremony)
}

func TestPasskeyService_FirstEnrollmentUsesActiveSession(t *testing.T) {
	db := newPasskeyServiceTestDB(t)
	service := newPasskeyServiceForTest(t, db)
	ctx := t.Context()
	user := createPasskeyTestUser(t, db, "first-enrollment-user")
	sessionService := sessionInternal.NewSessionService(db)
	localSession, _, err := sessionService.CreateSession(ctx, db.Queries, user.ID, time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)

	capabilities, err := service.GetCapabilities(ctx, user.ID, false)
	require.NoError(t, err)
	require.Zero(t, capabilities.PasskeyCount)
	require.True(t, capabilities.CanEnrollWithActiveSession)
	require.False(t, capabilities.RequiresStepUp)

	challenge, err := service.BeginRegistration(ctx, user.ID, localSession.ID, "")
	require.NoError(t, err)
	require.NotEmpty(t, challenge.CeremonyID)
	require.NotNil(t, challenge.Options)

	createPasskeyTestCredential(t, db, service, user.ID, "existing-passkey")
	capabilities, err = service.GetCapabilities(ctx, user.ID, false)
	require.NoError(t, err)
	require.Equal(t, 1, capabilities.PasskeyCount)
	require.False(t, capabilities.CanEnrollWithActiveSession)
	require.True(t, capabilities.RequiresStepUp)

	_, err = service.BeginRegistration(ctx, user.ID, localSession.ID, "")
	require.ErrorIs(t, err, ErrPasskeyStepUpRequired)
}

func TestPasskeyService_PasswordStepUpGrantIsBoundToActiveSessionAndReusableUntilExpiry(t *testing.T) {
	db := newPasskeyServiceTestDB(t)
	service := newPasskeyServiceForTest(t, db)
	ctx := t.Context()
	user := createPasskeyTestUser(t, db, "step-up-user")
	sessionService := sessionInternal.NewSessionService(db)
	localSession, _, err := sessionService.CreateSession(ctx, db.Queries, user.ID, time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)

	_, err = service.CreatePasswordStepUpGrant(ctx, user.ID, "missing-session")
	require.ErrorIs(t, err, ErrPasskeyStepUpRequired)

	grant, err := service.CreatePasswordStepUpGrant(ctx, user.ID, localSession.ID)
	require.NoError(t, err)
	require.NotEmpty(t, grant.Token)
	require.True(t, grant.ExpiresAt.After(time.Now()))

	require.NoError(t, verifyStepUpToken(ctx, db.Queries, user.ID, localSession.ID, grant.Token))
	require.NoError(t, verifyStepUpToken(ctx, db.Queries, user.ID, localSession.ID, grant.Token))
	require.ErrorIs(t, verifyStepUpToken(ctx, db.Queries, user.ID, "other-session", grant.Token), ErrPasskeyStepUpRequired)

	require.NoError(t, sessionService.RevokeSession(ctx, localSession.ID))
	_, err = service.CreatePasswordStepUpGrant(ctx, user.ID, localSession.ID)
	require.ErrorIs(t, err, ErrPasskeyStepUpRequired)
}

func TestPasskeyService_RecoveryCodeConsumptionIsAtomicAndSingleUse(t *testing.T) {
	db := newPasskeyServiceTestDB(t)
	service := newPasskeyServiceForTest(t, db)
	ctx := t.Context()
	user := createPasskeyTestUser(t, db, "recovery-user")

	codes, rows, err := generateRecoveryCodeRows(user.ID)
	require.NoError(t, err)
	require.Len(t, codes, recoveryCodeCount)
	require.NoError(t, db.InsertRows(ctx, (*database.Queries).CreateRecoveryCode, rows))

	transaction := newAuthTransaction(user.ID, authTransactionKindMFA, sessionInternal.UserSessionSourceLocal, types.SessionMeta{
		UserAgent: "test-agent",
		IPAddress: "127.0.0.1",
	}, nil, nil)
	require.NoError(t, db.CreateAuthTransaction(ctx, database.CreateAuthTransactionParams(*transaction)))

	_, err = service.FinishRecoveryCode(ctx, transaction.ID, "not-a-recovery-code")
	require.ErrorIs(t, err, ErrPasskeyRecoveryCode)

	_, err = db.GetAuthTransaction(ctx, database.GetAuthTransactionParams{ID: transaction.ID, Kind: authTransactionKindMFA, Status: authTransactionPending})
	require.NoError(t, err)

	completion, err := service.FinishRecoveryCode(ctx, transaction.ID, codes[0])
	require.NoError(t, err)
	require.Equal(t, user.ID, completion.User.ID)
	require.Equal(t, sessionInternal.UserSessionSourceLocal, completion.Source)
	require.Equal(t, sessionInternal.RecoveryCodeMFAMethod, completion.Meta.MFAMethod)
	require.Equal(t, "test-agent", completion.Meta.UserAgent)
	require.Equal(t, "127.0.0.1", completion.Meta.IPAddress)
	require.NotNil(t, completion.Meta.MFAVerifiedAt)

	completed, err := db.GetAuthTransaction(ctx, database.GetAuthTransactionParams{ID: transaction.ID, Kind: authTransactionKindMFA, Status: authTransactionCompleted})
	require.NoError(t, err)
	require.NotNil(t, completed.CompletedAt)

	var usedAt *time.Time
	require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT used_at FROM passkey_recovery_codes WHERE user_id = ? AND code_hash = ?", user.ID, rows[0].CodeHash).Scan(&usedAt))
	require.NotNil(t, usedAt)

	_, err = service.FinishRecoveryCode(ctx, transaction.ID, codes[0])
	require.ErrorIs(t, err, ErrPasskeyTransaction)
}

func TestPasskeyService_EnableAndDisableMFAManagesCodesAndSessions(t *testing.T) {
	db := newPasskeyServiceTestDB(t)
	service := newPasskeyServiceForTest(t, db)
	ctx := t.Context()
	user := createPasskeyTestUser(t, db, "mfa-user")
	createPasskeyTestCredential(t, db, service, user.ID, "mfa-passkey")
	sessionService := sessionInternal.NewSessionService(db)
	currentSession, _, err := sessionService.CreateSession(ctx, db.Queries, user.ID, time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)
	otherSession, _, err := sessionService.CreateSession(ctx, db.Queries, user.ID, time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)

	grant, err := service.CreatePasswordStepUpGrant(ctx, user.ID, currentSession.ID)
	require.NoError(t, err)
	codes, err := service.EnableMFA(ctx, user.ID, currentSession.ID, grant.Token)
	require.NoError(t, err)
	require.Len(t, codes, recoveryCodeCount)

	enabledUser, err := db.GetUser(ctx, user.ID)
	require.NoError(t, err)
	require.True(t, enabledUser.PasskeyMfaEnabled)
	var recoveryCodeCountInDB int64
	require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT COUNT(*) FROM passkey_recovery_codes WHERE user_id = ? AND used_at IS NULL", user.ID).Scan(&recoveryCodeCountInDB))
	require.Equal(t, int64(recoveryCodeCount), recoveryCodeCountInDB)

	disableGrant, err := service.CreatePasswordStepUpGrant(ctx, user.ID, currentSession.ID)
	require.NoError(t, err)
	require.NoError(t, service.DisableMFA(ctx, user.ID, currentSession.ID, disableGrant.Token))

	disabledUser, err := db.GetUser(ctx, user.ID)
	require.NoError(t, err)
	require.False(t, disabledUser.PasskeyMfaEnabled)
	require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT COUNT(*) FROM passkey_recovery_codes WHERE user_id = ?", user.ID).Scan(&recoveryCodeCountInDB))
	require.Zero(t, recoveryCodeCountInDB)

	current, err := sessionService.GetSessionByID(ctx, currentSession.ID)
	require.NoError(t, err)
	require.Nil(t, current.RevokedAt)
	other, err := sessionService.GetSessionByID(ctx, otherSession.ID)
	require.NoError(t, err)
	require.NotNil(t, other.RevokedAt)
}

func TestPasskeyService_ResetMFARevokesSessionsAndPreservesPasskeys(t *testing.T) {
	db := newPasskeyServiceTestDB(t)
	service := newPasskeyServiceForTest(t, db)
	ctx := t.Context()
	user := createPasskeyTestUser(t, db, "reset-user")
	require.NoError(t, db.SetUserMFA(ctx, database.SetUserMFAParams{PasskeyMfaEnabled: true, ID: user.ID}))
	passkey := createPasskeyTestCredential(t, db, service, user.ID, "reset-passkey")
	sessionService := sessionInternal.NewSessionService(db)
	firstSession, _, err := sessionService.CreateSession(ctx, db.Queries, user.ID, time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)
	secondSession, _, err := sessionService.CreateSession(ctx, db.Queries, user.ID, time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)

	_, rows, err := generateRecoveryCodeRows(user.ID)
	require.NoError(t, err)
	require.NoError(t, db.InsertRows(ctx, (*database.Queries).CreateRecoveryCode, rows))
	transaction := newAuthTransaction(user.ID, authTransactionKindMFA, sessionInternal.UserSessionSourceLocal, types.SessionMeta{}, nil, nil)
	require.NoError(t, db.CreateAuthTransaction(ctx, database.CreateAuthTransactionParams(*transaction)))
	ceremony := &database.PasskeyCeremony{
		ID:                "reset-ceremony",
		Purpose:           passkeyCeremonyPurposeMFA,
		UserID:            new(user.ID),
		AuthTransactionID: new(transaction.ID),
		RpID:              service.rpID,
		SessionData:       "{}",
		ExpiresAt:         time.Now().Add(time.Minute),
		CreatedAt:         time.Now(),
	}
	require.NoError(t, db.CreatePasskeyCeremony(ctx, database.CreatePasskeyCeremonyParams(*ceremony)))

	require.NoError(t, service.ResetMFAForUser(ctx, user.ID))

	resetUser, err := db.GetUser(ctx, user.ID)
	require.NoError(t, err)
	require.False(t, resetUser.PasskeyMfaEnabled)
	var remaining int64
	require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT COUNT(*) FROM passkey_recovery_codes WHERE user_id = ?", user.ID).Scan(&remaining))
	require.Zero(t, remaining)
	require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT COUNT(*) FROM passkey_ceremonies WHERE user_id = ?", user.ID).Scan(&remaining))
	require.Zero(t, remaining)
	require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT COUNT(*) FROM auth_transactions WHERE user_id = ?", user.ID).Scan(&remaining))
	require.Zero(t, remaining)

	preserved, err := db.ListPasskeys(ctx, database.ListPasskeysParams{UserID: user.ID, RpID: service.rpID})
	require.NoError(t, err)
	require.Len(t, preserved, 1)
	require.Equal(t, passkey.ID, preserved[0].ID)

	first, err := sessionService.GetSessionByID(ctx, firstSession.ID)
	require.NoError(t, err)
	require.NotNil(t, first.RevokedAt)
	second, err := sessionService.GetSessionByID(ctx, secondSession.ID)
	require.NoError(t, err)
	require.NotNil(t, second.RevokedAt)
}

func TestPasskeyService_MFAMutationsInvalidateUserCache(t *testing.T) {
	db := newPasskeyServiceTestDB(t)
	var invalidated []string
	service := NewPasskeyService(db, &config.Config{AppUrl: "https://arcane.example.test"}, func(userID string) {
		invalidated = append(invalidated, userID)
	})
	ctx := t.Context()
	user := createPasskeyTestUser(t, db, "cache-mfa-user")
	createPasskeyTestCredential(t, db, service, user.ID, "cache-mfa-passkey")
	sessionService := sessionInternal.NewSessionService(db)
	currentSession, _, err := sessionService.CreateSession(ctx, db.Queries, user.ID, time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)
	grant, err := service.CreatePasswordStepUpGrant(ctx, user.ID, currentSession.ID)
	require.NoError(t, err)

	_, err = service.EnableMFA(ctx, user.ID, currentSession.ID, grant.Token)
	require.NoError(t, err)
	require.Equal(t, []string{user.ID}, invalidated)

	_, err = service.EnableMFA(ctx, user.ID, currentSession.ID, grant.Token)
	require.ErrorIs(t, err, ErrPasskeyMFAAlreadyEnabled)
	require.Equal(t, []string{user.ID}, invalidated)

	require.NoError(t, service.DisableMFA(ctx, user.ID, currentSession.ID, grant.Token))
	require.Equal(t, []string{user.ID, user.ID}, invalidated)

	require.ErrorIs(t, service.DisableMFA(ctx, user.ID, currentSession.ID, grant.Token), ErrPasskeyMFANotEnabled)
	require.Equal(t, []string{user.ID, user.ID}, invalidated)

	require.NoError(t, service.ResetMFAForUser(ctx, user.ID))
	require.Equal(t, []string{user.ID, user.ID, user.ID}, invalidated)

	require.ErrorIs(t, service.ResetMFAForUser(ctx, "missing-user"), ErrPasskeyTransaction)
	require.Equal(t, []string{user.ID, user.ID, user.ID}, invalidated)
}
