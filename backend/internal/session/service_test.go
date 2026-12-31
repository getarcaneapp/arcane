package session

import (
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/types/v3"
)

func TestSessionService_RotateRefreshTokenRequiresCurrentHash(t *testing.T) {
	ctx := t.Context()
	db := setupAuthServiceTestDB(t)
	require.NoError(t, db.Create(&userInternal.User{
		ID:       "u-session",
		Username: "session-user",
	}).Error)

	sessionSvc := NewSessionService(db)
	session, refreshJTI, err := sessionSvc.CreateSession(ctx, "u-session", time.Now().Add(time.Hour), types.SessionMeta{})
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
	require.NoError(t, db.Create(&userInternal.User{
		ID:       "u-cleanup",
		Username: "cleanup-user",
	}).Error)

	sessionSvc := NewSessionService(db)
	expired, _, err := sessionSvc.CreateSession(ctx, "u-cleanup", time.Now().Add(-time.Hour), types.SessionMeta{})
	require.NoError(t, err)
	oldRevoked, _, err := sessionSvc.CreateSession(ctx, "u-cleanup", time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)
	active, _, err := sessionSvc.CreateSession(ctx, "u-cleanup", time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)

	oldRevokedAt := time.Now().Add(-8 * 24 * time.Hour)
	require.NoError(t, db.WithContext(ctx).Model(&UserSession{}).
		Where("id = ?", oldRevoked.ID).
		Update("revoked_at", oldRevokedAt).Error)

	deleted, err := sessionSvc.DeleteExpiredSessions(ctx, 7*24*time.Hour)
	require.NoError(t, err)
	require.EqualValues(t, 2, deleted)

	var remaining []UserSession
	require.NoError(t, db.WithContext(ctx).Order("id").Find(&remaining).Error)
	require.Len(t, remaining, 1)
	require.Equal(t, active.ID, remaining[0].ID)

	var deletedCount int64
	require.NoError(t, db.WithContext(ctx).Model(&UserSession{}).
		Where("id IN ?", []string{expired.ID, oldRevoked.ID}).
		Count(&deletedCount).Error)
	require.Zero(t, deletedCount)
}

func setupAuthServiceTestDB(t *testing.T) *database.DB {
	t.Helper()
	return databaseTesting.New(t)
}
