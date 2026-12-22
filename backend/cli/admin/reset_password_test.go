package admin

import (
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	groupInternal "getarcane.dev/arcane/v3/internal/group"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/validation"
	"getarcane.dev/types/v3"
)

func newResetPasswordTestDB(t *testing.T) *database.DB {
	t.Helper()

	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gormDB.AutoMigrate(
		&userInternal.User{},
		&sessionInternal.UserSession{},
		&roleInternal.Role{},
		&roleInternal.UserRoleAssignment{},
		&groupInternal.GroupMember{},
		&groupInternal.GroupRoleAssignment{},
	))

	db := &database.DB{DB: gormDB}
	t.Cleanup(func() {
		require.NoError(t, db.Close())
	})
	return db
}

func createGlobalAdmin(t *testing.T, db *database.DB) (*userInternal.User, *userInternal.UserService) {
	t.Helper()
	ctx := t.Context()
	roleService := roleInternal.NewRoleService(db)
	require.NoError(t, roleService.EnsureBuiltInRoles(ctx))
	userService := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleService,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	passwordHash, err := userService.HashPassword(t.Context(), "old-password")
	require.NoError(t, err)
	adminUser, err := userService.CreateUser(ctx, &userInternal.User{
		ID:                     "admin-1",
		Username:               "arcane",
		PasswordHash:           passwordHash,
		RequiresPasswordChange: true,
	})
	require.NoError(t, err)
	require.NoError(t, roleService.ReplaceUserAssignments(ctx, adminUser.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleAdmin},
	}))

	return adminUser, userService
}

func TestResetPasswordInternalResetsPasswordAndRevokesSessions(t *testing.T) {
	db := newResetPasswordTestDB(t)
	ctx := t.Context()
	adminUser, userService := createGlobalAdmin(t, db)
	sessionService := sessionInternal.NewSessionService(db)
	firstSession, _, err := sessionService.CreateSession(ctx, adminUser.ID, time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)
	secondSession, _, err := sessionService.CreateSession(ctx, adminUser.ID, time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)

	require.NoError(t, resetPassword(ctx, db, "arcane", "new-password", validation.PasswordPolicy{MinLength: 8}))

	updatedUser, err := userService.GetUserByID(ctx, adminUser.ID)
	require.NoError(t, err)
	require.NoError(t, userService.ValidatePassword(t.Context(), updatedUser.PasswordHash, "new-password"))
	require.Error(t, userService.ValidatePassword(t.Context(), updatedUser.PasswordHash, "old-password"))
	require.False(t, updatedUser.RequiresPasswordChange)

	revokedFirst, err := sessionService.GetSessionByID(ctx, firstSession.ID)
	require.NoError(t, err)
	require.NotNil(t, revokedFirst.RevokedAt)
	revokedSecond, err := sessionService.GetSessionByID(ctx, secondSession.ID)
	require.NoError(t, err)
	require.NotNil(t, revokedSecond.RevokedAt)
}

func TestResetPasswordInternalRollsBackWhenSessionRevocationFails(t *testing.T) {
	db := newResetPasswordTestDB(t)
	ctx := t.Context()
	adminUser, userService := createGlobalAdmin(t, db)
	sessionService := sessionInternal.NewSessionService(db)
	localSession, _, err := sessionService.CreateSession(ctx, adminUser.ID, time.Now().Add(time.Hour), types.SessionMeta{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`
		CREATE TRIGGER fail_user_session_revocation
		BEFORE UPDATE OF revoked_at ON user_sessions
		WHEN NEW.revoked_at IS NOT NULL
		BEGIN
			SELECT RAISE(ABORT, 'forced session revocation failure');
		END;
	`).Error)

	err = resetPassword(ctx, db, adminUser.Username, "new-password", validation.PasswordPolicy{MinLength: 8})
	require.Error(t, err)
	require.ErrorContains(t, err, "forced session revocation failure")

	unchangedUser, err := userService.GetUserByID(ctx, adminUser.ID)
	require.NoError(t, err)
	require.NoError(t, userService.ValidatePassword(t.Context(), unchangedUser.PasswordHash, "old-password"))
	require.True(t, unchangedUser.RequiresPasswordChange)
	unchangedSession, err := sessionService.GetSessionByID(ctx, localSession.ID)
	require.NoError(t, err)
	require.Nil(t, unchangedSession.RevokedAt)
}

func TestResetPasswordInternalRejectsNonAdmin(t *testing.T) {
	db := newResetPasswordTestDB(t)
	ctx := t.Context()
	_, userService := createGlobalAdmin(t, db)
	passwordHash, err := userService.HashPassword(t.Context(), "old-password")
	require.NoError(t, err)
	nonAdmin, err := userService.CreateUser(ctx, &userInternal.User{
		ID:                     "user-1",
		Username:               "operator",
		PasswordHash:           passwordHash,
		RequiresPasswordChange: true,
	})
	require.NoError(t, err)

	err = resetPassword(ctx, db, nonAdmin.Username, "new-password", validation.PasswordPolicy{MinLength: 8})
	require.Error(t, err)
	require.ErrorContains(t, err, "effective global administrator")

	unchangedUser, err := userService.GetUserByID(ctx, nonAdmin.ID)
	require.NoError(t, err)
	require.NoError(t, userService.ValidatePassword(t.Context(), unchangedUser.PasswordHash, "old-password"))
	require.True(t, unchangedUser.RequiresPasswordChange)
}

func TestEnsurePasswordResetEnabled(t *testing.T) {
	require.ErrorContains(t, ensurePasswordResetEnabled(&config.Config{}), "ARCANE_ALLOW_CLI_PASSWORD_RESET=true")
	require.NoError(t, ensurePasswordResetEnabled(&config.Config{AllowCLIPasswordReset: true}))
}

func TestValidatePasswordPair(t *testing.T) {
	require.ErrorContains(t, validatePasswordPair("short", "short", validation.PasswordPolicy{MinLength: 8}), "at least 8")
	require.ErrorContains(t, validatePasswordPair("new-password", "different", validation.PasswordPolicy{MinLength: 8}), "do not match")
	require.NoError(t, validatePasswordPair("new-password", "new-password", validation.PasswordPolicy{MinLength: 8}))
}

func TestPasswordPolicyFromDB(t *testing.T) {
	db := newResetPasswordTestDB(t)
	ctx := t.Context()
	require.NoError(t, db.AutoMigrate(&settingsInternal.SettingVariable{}))

	require.Equal(t, validation.PasswordPolicy{
		MinLength:        12,
		RequireUppercase: true,
		RequireLowercase: true,
		RequireNumber:    true,
		RequireSymbol:    true,
	}, passwordPolicyFromDB(ctx, db))

	require.NoError(t, db.Create(&[]settingsInternal.SettingVariable{
		{Key: "authPasswordMinLength", Value: "16"},
		{Key: "authPasswordRequireUppercase", Value: "false"},
		{Key: "authPasswordRequireSymbol", Value: "false"},
	}).Error)

	require.Equal(t, validation.PasswordPolicy{
		MinLength:        16,
		RequireLowercase: true,
		RequireNumber:    true,
	}, passwordPolicyFromDB(ctx, db))
}
