package session

import (
	"database/sql"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	"getarcane.dev/types/v3"
)

func TestSessionService_RotateRefreshTokenRequiresCurrentHash(t *testing.T) {
	ctx := t.Context()
	db := setupAuthServiceTestDB(t)
	require.NoError(t, db.CreateUser(ctx, database.CreateUserParams{
		ID:         "u-session",
		Username:   "session-user",
		TimeFormat: types.TimeFormatAuto,
	}))

	sessionSvc := NewSessionService(db)
	session, refreshJTI, err := sessionSvc.CreateSession(ctx, db.Queries, "u-session", time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)

	rotated, newJTI, err := sessionSvc.RotateRefreshToken(ctx, session.ID, refreshJTI, types.SessionMeta{})
	require.NoError(t, err)
	require.NotEmpty(t, newJTI)
	require.NotEqual(t, refreshJTI, newJTI)
	require.Equal(t, kit.SHA256Hex(newJTI), rotated.RefreshTokenHash)

	_, _, err = sessionSvc.RotateRefreshToken(ctx, session.ID, refreshJTI, types.SessionMeta{})
	require.ErrorIs(t, err, common.ErrInvalidToken)
}

func TestSessionService_DeleteExpiredSessions(t *testing.T) {
	ctx := t.Context()
	db := setupAuthServiceTestDB(t)
	require.NoError(t, db.CreateUser(ctx, database.CreateUserParams{
		ID:         "u-cleanup",
		Username:   "cleanup-user",
		TimeFormat: types.TimeFormatAuto,
	}))

	sessionSvc := NewSessionService(db)
	expired, _, err := sessionSvc.CreateSession(ctx, db.Queries, "u-cleanup", time.Now().Add(-time.Hour), types.SessionMeta{})
	require.NoError(t, err)
	oldRevoked, _, err := sessionSvc.CreateSession(ctx, db.Queries, "u-cleanup", time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)
	active, _, err := sessionSvc.CreateSession(ctx, db.Queries, "u-cleanup", time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)

	oldRevokedAt := time.Now().Add(-8 * 24 * time.Hour)
	require.NoError(t, db.RevokeSession(ctx, database.RevokeSessionParams{Now: &oldRevokedAt, ID: oldRevoked.ID}))

	deleted, err := sessionSvc.DeleteExpiredSessions(ctx, 7*24*time.Hour)
	require.NoError(t, err)
	require.EqualValues(t, 2, deleted)

	_, err = db.GetSession(ctx, active.ID)
	require.NoError(t, err)
	_, err = db.GetSession(ctx, expired.ID)
	require.ErrorIs(t, err, sql.ErrNoRows)
	_, err = db.GetSession(ctx, oldRevoked.ID)
	require.ErrorIs(t, err, sql.ErrNoRows)
}

func setupAuthServiceTestDB(t *testing.T) *database.DB {
	t.Helper()
	return databaseTesting.New(t)
}
