package role_test

import (
	"encoding/hex"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	groupInternal "getarcane.dev/arcane/v3/internal/group"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/authz"
)

type (
	testEnvironmentRow struct {
		database.BaseModel
		AccessToken *string `gorm:"column:access_token"`
		Name        string
		ApiUrl      string `gorm:"column:api_url"`
		Status      string
		Enabled     bool
	}

	testApiKeyRow struct {
		database.BaseModel
		UserID        *string `gorm:"column:user_id"`
		EnvironmentID *string `gorm:"column:environment_id"`
		ManagedBy     *string `gorm:"column:managed_by"`
		ExpiresAt     *time.Time
		Name          string
		KeyHash       string `gorm:"column:key_hash"`
		KeyPrefix     string `gorm:"column:key_prefix"`
		Kind          string
	}
)

func TestValidatePermissionsAgainstCallerRejectsEscalation(t *testing.T) {
	_, roleSvc := setupUserAndRoleServices(t)

	caller := authz.NewPermissionSet()
	caller.AddGlobal(authz.PermRolesRead, authz.PermRolesList)

	err := roleSvc.ValidatePermissionsAgainstCaller(caller, []string{
		authz.PermRolesRead,
		authz.PermUsersDelete,
	})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrRolePermissionEscalation)

	require.NoError(t, roleSvc.ValidatePermissionsAgainstCaller(caller, []string{authz.PermRolesRead}))
	require.NoError(t, roleSvc.ValidatePermissionsAgainstCaller(authz.SudoPermissionSet(), []string{authz.PermUsersDelete}))
}

func TestValidatePermissionsAgainstCallerRejectsEnvOnlyGrantForGlobalRole(t *testing.T) {
	_, roleSvc := setupUserAndRoleServices(t)

	caller := authz.NewPermissionSet()
	caller.AddEnv("env-1", authz.PermContainersStart)

	err := roleSvc.ValidatePermissionsAgainstCaller(caller, []string{authz.PermContainersStart})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrRolePermissionEscalation)
}

func TestValidatePermissionsAgainstCallerRejectsUnknownPermissionBeforeEscalation(t *testing.T) {
	_, roleSvc := setupUserAndRoleServices(t)

	err := roleSvc.ValidatePermissionsAgainstCaller(authz.SudoPermissionSet(), []string{"containrs:start"})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrUnknownPermission)
	require.NotErrorIs(t, err, common.ErrRolePermissionEscalation)
}

func TestBackfillLegacyRoleAssignments(t *testing.T) {
	ctx := t.Context()

	t.Run("no-op without legacy column", func(t *testing.T) {
		db, roleSvc := setupUserAndRoleServices(t)
		require.False(t, db.Migrator().HasColumn("users", "roles"))
		require.NoError(t, roleSvc.BackfillLegacyRoleAssignments(ctx))
		require.NoError(t, roleSvc.BackfillLegacyRoleAssignments(ctx))
	})

	t.Run("converts legacy roles once", func(t *testing.T) {
		db, err := database.Initialize(ctx, "file:"+filepath.Join(t.TempDir(), "arcane.db"), database.MigrationOptions{})
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, db.Close()) })
		require.True(t, db.Migrator().HasColumn("users", "roles"))
		roleSvc := roleInternal.NewRoleService(db)
		require.NoError(t, roleSvc.EnsureBuiltInRoles(ctx))
		require.NoError(t, db.Exec("INSERT INTO environments (id, name, api_url) VALUES (?, ?, ?)", "env-1", "env-1", "http://env-1").Error)

		for id, roles := range map[string]string{
			"seed-admin":    `[]`,
			"legacy-admin":  `["user", " ADMIN "]`,
			"legacy-user":   `["user"]`,
			"legacy-empty":  `[]`,
			"legacy-null":   `null`,
			"legacy-blank":  `[" "]`,
			"legacy-broken": `not json`,
			"scoped-manual": `["admin"]`,
			"global-oidc":   `["admin"]`,
		} {
			require.NoError(t, db.Exec("INSERT INTO users (id, username, password_hash, roles) VALUES (?, ?, ?, ?)", id, id, "unused", roles).Error)
		}
		require.NoError(t, db.Create(&roleInternal.UserRoleAssignment{UserID: "seed-admin", RoleID: authz.BuiltInRoleAdmin, Source: roleInternal.RoleAssignmentSourceManual}).Error)
		envID := "env-1"
		require.NoError(t, roleSvc.ReplaceUserAssignments(
			ctx,
			"scoped-manual",
			roleInternal.RoleAssignmentSourceManual,
			[]roleInternal.UserRoleAssignment{{RoleID: authz.BuiltInRoleViewer, EnvironmentID: &envID}},
		))
		require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, "global-oidc", roleInternal.RoleAssignmentSourceOidc, []roleInternal.UserRoleAssignment{{RoleID: authz.BuiltInRoleViewer}}))

		require.NoError(t, roleSvc.BackfillLegacyRoleAssignments(ctx))
		require.Equal(t, []string{authz.BuiltInRoleAdmin}, assignedRoleIDs(t, roleSvc, "legacy-admin"))
		for _, id := range []string{"legacy-user", "legacy-empty", "legacy-null", "legacy-blank", "legacy-broken"} {
			require.Equal(t, []string{authz.BuiltInRoleViewer}, assignedRoleIDs(t, roleSvc, id), id)
		}
		scoped, err := roleSvc.ListUserAssignments(ctx, "scoped-manual")
		require.NoError(t, err)
		require.Len(t, scoped, 1)
		require.Equal(t, &envID, scoped[0].EnvironmentID)
		oidc, err := roleSvc.ListUserAssignments(ctx, "global-oidc")
		require.NoError(t, err)
		require.Len(t, oidc, 1)
		require.Equal(t, roleInternal.RoleAssignmentSourceOidc, oidc[0].Source)
		ps, err := roleSvc.ResolveUserPermissionsInDB(ctx, db.DB, "scoped-manual")
		require.NoError(t, err)
		require.True(t, ps.Allows(authz.PermContainersList, "env-1"))
		require.False(t, ps.Allows(authz.PermContainersList, ""))

		require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, "legacy-user", roleInternal.RoleAssignmentSourceManual, nil))
		require.NoError(t, db.Exec("INSERT INTO users (id, username, password_hash, roles) VALUES (?, ?, ?, ?)", "later-admin", "later-admin", "unused", `["admin"]`).Error)
		require.NoError(t, roleInternal.NewRoleService(db).BackfillLegacyRoleAssignments(ctx))
		require.Empty(t, assignedRoleIDs(t, roleSvc, "legacy-user"))
		require.Empty(t, assignedRoleIDs(t, roleSvc, "later-admin"))
	})
}

func assignedRoleIDs(t *testing.T, roleSvc *roleInternal.RoleService, userID string) []string {
	t.Helper()
	assignments, err := roleSvc.ListUserAssignments(t.Context(), userID)
	require.NoError(t, err)
	ids := make([]string, 0, len(assignments))
	for _, a := range assignments {
		ids = append(ids, a.RoleID)
	}
	return ids
}

func TestEnsureBuiltInRolesMigratesVariablePermissionsWithoutBackfillingCustomGrants(t *testing.T) {
	ctx := t.Context()
	userSvc, roleSvc := setupUserAndRoleServices(t)

	customRole, err := roleSvc.CreateRole(ctx, "Template Reader", nil, []string{authz.PermTemplatesRead})
	require.NoError(t, err)
	owner := createTestUser(t, userSvc, "variable-migration-owner", "variable-migration-owner")
	scopedKey := testApiKeyRow{
		Name:      "Custom scoped key",
		KeyHash:   "variable-migration-hash",
		KeyPrefix: "arc_vars",
		Kind:      "scoped",
		UserID:    &owner.ID,
	}
	require.NoError(t, userSvc.WithContext(ctx).Create(&scopedKey).Error)
	require.NoError(t, userSvc.WithContext(ctx).Create(&roleInternal.ApiKeyPermission{
		ApiKeyID:   scopedKey.ID,
		Permission: authz.PermTemplatesRead,
	}).Error)

	oldEditorPermissions := slices.DeleteFunc(authz.BuiltInEditorPermissions(), func(permission string) bool {
		return slices.Contains([]string{
			authz.PermVariablesList,
			authz.PermVariablesRead,
			authz.PermVariablesCreate,
			authz.PermVariablesUpdate,
			authz.PermVariablesDelete,
			authz.PermVariablesSync,
		}, permission)
	})
	require.NoError(t, userSvc.WithContext(ctx).Model(&roleInternal.Role{}).
		Where("id = ?", authz.BuiltInRoleEditor).
		Update("permissions", database.StringSlice(oldEditorPermissions)).Error)

	require.NoError(t, roleSvc.EnsureBuiltInRoles(ctx))

	allVariablePermissions := []string{
		authz.PermVariablesList,
		authz.PermVariablesRead,
		authz.PermVariablesCreate,
		authz.PermVariablesUpdate,
		authz.PermVariablesDelete,
		authz.PermVariablesSync,
	}
	for _, roleID := range []string{authz.BuiltInRoleAdmin, authz.BuiltInRoleEditor, authz.BuiltInRoleNoShellEditor} {
		builtIn, getErr := roleSvc.GetRole(ctx, roleID)
		require.NoError(t, getErr)
		for _, permission := range allVariablePermissions {
			require.Contains(t, []string(builtIn.Permissions), permission, "role %s", roleID)
		}
	}
	for _, roleID := range []string{authz.BuiltInRoleViewer, authz.BuiltInRoleDeployer} {
		builtIn, getErr := roleSvc.GetRole(ctx, roleID)
		require.NoError(t, getErr)
		require.Contains(t, []string(builtIn.Permissions), authz.PermVariablesList)
		require.Contains(t, []string(builtIn.Permissions), authz.PermVariablesRead)
		for _, permission := range allVariablePermissions[2:] {
			require.NotContains(t, []string(builtIn.Permissions), permission, "role %s", roleID)
		}
	}
	monitor, err := roleSvc.GetRole(ctx, authz.BuiltInRoleMonitor)
	require.NoError(t, err)
	for _, permission := range allVariablePermissions {
		require.NotContains(t, []string(monitor.Permissions), permission)
	}

	preservedCustomRole, err := roleSvc.GetRole(ctx, customRole.ID)
	require.NoError(t, err)
	require.Equal(t, []string{authz.PermTemplatesList, authz.PermTemplatesRead}, []string(preservedCustomRole.Permissions))

	var keyPermissions []roleInternal.ApiKeyPermission
	require.NoError(t, userSvc.WithContext(ctx).Where("api_key_id = ?", scopedKey.ID).Find(&keyPermissions).Error)
	require.Len(t, keyPermissions, 1)
	require.Equal(t, authz.PermTemplatesRead, keyPermissions[0].Permission)
}

func TestSetUserAssignmentsRejectsUnknownRole(t *testing.T) {
	ctx := t.Context()
	userSvc, roleSvc := setupUserAndRoleServices(t)
	victim := createTestUser(t, userSvc, "victim", "victim")

	err := roleSvc.ReplaceUserAssignments(ctx, victim.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: "role_does_not_exist"},
	})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrInvalidRoleAssignment)
}

func TestReplaceUserAssignmentsOidcRejectsUnknownRole(t *testing.T) {
	ctx := t.Context()
	userSvc, roleSvc := setupUserAndRoleServices(t)
	oidcUser := createTestUser(t, userSvc, "oidc-user", "oidc-user")

	err := roleSvc.ReplaceUserAssignments(ctx, oidcUser.ID, roleInternal.RoleAssignmentSourceOidc, []roleInternal.UserRoleAssignment{
		{RoleID: "role_does_not_exist"},
	})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrInvalidRoleAssignment)
}

func TestReplaceUserAssignmentsOidcRejectsUnknownEnvironment(t *testing.T) {
	ctx := t.Context()
	userSvc, roleSvc := setupUserAndRoleServices(t)
	oidcUser := createTestUser(t, userSvc, "oidc-user-env", "oidc-user-env")
	missingEnv := "env_does_not_exist"

	// A valid role scoped to a non-existent environment must fail existence
	// validation (same as manual assignments) rather than attempting an insert.
	err := roleSvc.ReplaceUserAssignments(ctx, oidcUser.ID, roleInternal.RoleAssignmentSourceOidc, []roleInternal.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleViewer, EnvironmentID: &missingEnv},
	})
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrInvalidRoleAssignment)
}

func TestRoleAndGroupCountsBatchAssignments(t *testing.T) {
	ctx := t.Context()
	db, roles := setupUserAndRoleServices(t)
	t.Cleanup(roles.Stop)
	groups := groupInternal.NewGroupService(db, roles)
	require.NoError(t, db.Create(&[]roleInternal.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleViewer, UserID: "alice"},
		{RoleID: authz.BuiltInRoleEditor, UserID: "alice"},
	}).Error)
	require.NoError(t, db.Create(&[]groupInternal.GroupMember{
		{GroupID: "team", UserID: "alice"},
		{GroupID: "team", UserID: "alice", Source: groupInternal.SourceOidc},
		{GroupID: "team", UserID: "bob"},
		{GroupID: "other", UserID: "bob"},
	}).Error)
	require.NoError(t, db.Create(&[]groupInternal.GroupRoleAssignment{
		{GroupID: "team", RoleID: authz.BuiltInRoleViewer},
		{GroupID: "team", RoleID: authz.BuiltInRoleViewer, EnvironmentID: new("env")},
		{GroupID: "other", RoleID: authz.BuiltInRoleViewer},
	}).Error)

	queries := 0
	count := func(*gorm.DB) { queries++ }
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("count_queries", count))
	require.NoError(t, db.Callback().Row().Before("gorm:row").Register("count_rows", count))
	users := roles.AssignedUserCounts(ctx, authz.BuiltInRoleViewer, authz.BuiltInRoleEditor, authz.BuiltInRoleAdmin)
	require.Equal(t, 2, users[authz.BuiltInRoleViewer])
	require.Equal(t, 1, users[authz.BuiltInRoleEditor])
	require.Zero(t, users[authz.BuiltInRoleAdmin])
	require.Equal(t, 1, queries)

	counts, err := groups.Counts(ctx, "team", "other", "empty")
	require.NoError(t, err)
	require.Equal(t, 2, counts["team"].MemberCount)
	require.Equal(t, 2, counts["team"].RoleAssignmentCount)
	require.Equal(t, 1, counts["other"].MemberCount)
	require.Equal(t, 1, counts["other"].RoleAssignmentCount)
	require.Zero(t, counts["empty"])
	require.Equal(t, 2, queries)
}

func TestEffectiveGlobalAdminCountIncludesCustomAllPermissionsRole(t *testing.T) {
	ctx := t.Context()
	userSvc, roleSvc := setupUserAndRoleServices(t)
	customAdmin := createTestUser(t, userSvc, "custom-admin", "custom-admin")
	customRole, err := roleSvc.CreateRole(ctx, "Custom Admin", nil, authz.AllPermissions())
	require.NoError(t, err)

	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, customAdmin.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: customRole.ID, EnvironmentID: nil},
	}))

	count, err := roleSvc.CountGlobalAdmins(ctx, userSvc.DB, "")
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.NoError(t, roleSvc.AssertGlobalAdminExists(ctx, userSvc.DB))

	err = roleSvc.ReplaceUserAssignments(ctx, customAdmin.ID, roleInternal.RoleAssignmentSourceManual, nil)
	require.Error(t, err)
	require.ErrorIs(t, err, common.ErrNoGlobalAdminRemains)
}

func TestEffectiveGlobalAdminCountIgnoresEnvScopedAndServiceAccounts(t *testing.T) {
	ctx := t.Context()
	userSvc, roleSvc := setupUserAndRoleServices(t)
	customRole, err := roleSvc.CreateRole(ctx, "Custom Admin", nil, authz.AllPermissions())
	require.NoError(t, err)
	envID := "env-1"
	createTestEnvironment(t, userSvc, envID, "http://localhost:3552", nil)

	globalAdmin := createTestUser(t, userSvc, "global-admin", "global-admin")
	envScopedAdmin := createTestUser(t, userSvc, "env-scoped-admin", "env-scoped-admin")
	serviceAdmin := &userInternal.User{
		ID:               "service-admin",
		Username:         "service-admin",
		IsServiceAccount: true,
	}
	require.NoError(t, userSvc.WithContext(ctx).Create(serviceAdmin).Error)

	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, globalAdmin.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: customRole.ID, EnvironmentID: nil},
	}))
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, envScopedAdmin.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: customRole.ID, EnvironmentID: &envID},
	}))
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, serviceAdmin.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: customRole.ID, EnvironmentID: nil},
	}))

	count, err := roleSvc.CountGlobalAdmins(ctx, userSvc.DB, "")
	require.NoError(t, err)
	require.Equal(t, 1, count)
}

func setupAuthServiceTestDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&settingsInternal.SettingVariable{},
		&userInternal.User{},
		&sessionInternal.UserSession{},
		&testEnvironmentRow{},
		&roleInternal.Role{},
		&roleInternal.UserRoleAssignment{},
		&groupInternal.GroupMember{},
		&groupInternal.GroupRoleAssignment{},
		&testApiKeyRow{},
		&roleInternal.ApiKeyPermission{},
		&roleInternal.OidcRoleMapping{},
	))
	return &database.DB{DB: db}
}

func setupUserAndRoleServices(t *testing.T) (*database.DB, *roleInternal.RoleService) {
	t.Helper()
	db := setupAuthServiceTestDB(t)
	roleService := roleInternal.NewRoleService(db)
	require.NoError(t, roleService.EnsureBuiltInRoles(t.Context()))
	return db, roleService
}

func createTestUser(t *testing.T, db *database.DB, id, username string) *userInternal.User {
	t.Helper()
	created := &userInternal.User{ID: id, Username: username}
	require.NoError(t, db.WithContext(t.Context()).Create(created).Error)
	return created
}

func grantGlobalAdmin(t *testing.T, roleService *roleInternal.RoleService, userID string) {
	t.Helper()
	require.NoError(t, roleService.ReplaceUserAssignments(t.Context(), userID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleAdmin},
	}))
}

func createTestEnvironment(t *testing.T, db *database.DB, id, apiURL string, accessToken *string) {
	t.Helper()
	now := time.Now()
	require.NoError(t, db.WithContext(t.Context()).Create(&testEnvironmentRow{
		ID: id, CreatedAt: now, UpdatedAt: &now,
		Name:        "env-" + id,
		ApiUrl:      apiURL,
		Status:      "online",
		Enabled:     true,
		AccessToken: accessToken,
	}).Error)
}

func (testEnvironmentRow) TableName() string { return "environments" }

func (testApiKeyRow) TableName() string { return "api_keys" }

func TestResolveExecutionPermissions(t *testing.T) {
	t.Run("personal keys use current user permissions and explicit scope", func(t *testing.T) {
		db, service := setupUserAndRoleServices(t)
		owner := createTestUser(t, db, "owner", "owner")
		grantGlobalAdmin(t, service, owner.ID)
		environmentID := "env-1"
		key := testApiKeyRow{ID: "personal", Kind: "personal", UserID: &owner.ID, EnvironmentID: &environmentID}
		require.NoError(t, db.Create(&key).Error)
		permissions, err := service.ResolveExecutionPermissions(t.Context(), owner.ID, key.ID)
		require.NoError(t, err)
		require.True(t, permissions.Allows(authz.PermJobsRun, environmentID))
		require.False(t, permissions.Allows(authz.PermJobsRun, "env-2"))
		require.False(t, permissions.IsGlobalAdmin())

		require.NoError(t, db.Where("user_id = ?", owner.ID).Delete(&roleInternal.UserRoleAssignment{}).Error)
		for _, keyID := range []string{"", key.ID} {
			permissions, err = service.ResolveExecutionPermissions(t.Context(), owner.ID, keyID)
			require.NoError(t, err)
			require.False(t, permissions.Allows(authz.PermJobsRun, environmentID))
		}
	})

	t.Run("scoped keys bypass cached grants", func(t *testing.T) {
		db, service := setupUserAndRoleServices(t)
		owner := createTestUser(t, db, "owner", "owner")
		grantGlobalAdmin(t, service, owner.ID)
		environmentID := "env-1"
		key := testApiKeyRow{ID: "scoped", Kind: "scoped", UserID: &owner.ID, EnvironmentID: &environmentID}
		require.NoError(t, db.Create(&key).Error)
		require.NoError(t, service.SetApiKeyPermissions(t.Context(), key.ID, []roleInternal.ApiKeyPermission{{Permission: authz.PermJobsRun}}))
		cached, err := service.ResolveApiKeyPermissions(t.Context(), key.ID)
		require.NoError(t, err)
		require.True(t, cached.Allows(authz.PermJobsRun, "env-2"))
		permissions, err := service.ResolveExecutionPermissions(t.Context(), owner.ID, key.ID)
		require.NoError(t, err)
		require.True(t, permissions.Allows(authz.PermJobsRun, environmentID))
		require.False(t, permissions.Allows(authz.PermJobsRun, "env-2"))

		require.NoError(t, db.Model(owner).Update("disabled", true).Error)
		for _, keyID := range []string{"", key.ID} {
			_, err = service.ResolveExecutionPermissions(t.Context(), owner.ID, keyID)
			require.Error(t, err)
		}
		require.NoError(t, db.Model(owner).Update("disabled", false).Error)

		require.NoError(t, db.Where("api_key_id = ?", key.ID).Delete(&roleInternal.ApiKeyPermission{}).Error)
		permissions, err = service.ResolveExecutionPermissions(t.Context(), owner.ID, key.ID)
		require.NoError(t, err)
		require.False(t, permissions.Allows(authz.PermJobsRun, environmentID))
	})

	t.Run("rejects invalid persisted identities", func(t *testing.T) {
		db, service := setupUserAndRoleServices(t)
		owner := createTestUser(t, db, "owner", "owner")
		otherOwner := "other"
		emptyEnvironment := ""
		expired := time.Now().Add(-time.Minute)
		for _, key := range []testApiKeyRow{
			{ID: "expired", Kind: "personal", UserID: &owner.ID, ExpiresAt: &expired},
			{ID: "other-owner", Kind: "personal", UserID: &otherOwner},
			{ID: "ownerless", Kind: "scoped"},
			{ID: "invalid-kind", Kind: "unknown", UserID: &owner.ID},
			{ID: "invalid-scope", Kind: "personal", UserID: &owner.ID, EnvironmentID: &emptyEnvironment},
		} {
			require.NoError(t, db.Create(&key).Error)
			_, err := service.ResolveExecutionPermissions(t.Context(), owner.ID, key.ID)
			require.Error(t, err, key.ID)
		}
		_, err := service.ResolveExecutionPermissions(t.Context(), owner.ID, "deleted-key")
		require.Error(t, err)
		require.NoError(t, db.Delete(owner).Error)
		_, err = service.ResolveExecutionPermissions(t.Context(), owner.ID, "")
		require.Error(t, err)
	})
}

func TestCreateAndUpdateRoleStoreRequiredPermissions(t *testing.T) {
	ctx := t.Context()
	_, roleSvc := setupUserAndRoleServices(t)

	created, err := roleSvc.CreateRole(ctx, "Image patcher", nil, []string{authz.PermImagesPatch})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{
		authz.PermImagesList,
		authz.PermImagesRead,
		authz.PermImagesPatch,
		authz.PermVulnsList,
		authz.PermActivitiesList,
		authz.PermActivitiesRead,
	}, []string(created.Permissions))

	updated, err := roleSvc.UpdateRole(ctx, created.ID, "Image patcher", nil, []string{authz.PermDiagnosticsProfile})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{
		authz.PermDiagnosticsRead,
		authz.PermDiagnosticsProfile,
	}, []string(updated.Permissions))

	stored, err := roleSvc.GetRole(ctx, created.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, []string(updated.Permissions), []string(stored.Permissions))
}

func TestPermissionsManifestExposesTransitiveRequirements(t *testing.T) {
	requires := make(map[string][]string)
	descriptions := make(map[string]string)
	for _, resource := range roleInternal.BuildPermissionsManifest().Resources {
		require.NotEmpty(t, resource.Description, "resource %s", resource.Key)
		for _, action := range resource.Actions {
			requires[action.Permission] = action.Requires
			descriptions[action.Permission] = action.Description
		}
	}
	require.ElementsMatch(t, []string{authz.PermImagesList, authz.PermImagesRead, authz.PermVulnsList, authz.PermActivitiesList, authz.PermActivitiesRead}, requires[authz.PermImagesPatch])
	require.Empty(t, requires[authz.PermContainersList])
	require.NotEmpty(t, descriptions[authz.PermContainersList])
}

func TestPermissionsManifestETagIsStableHex(t *testing.T) {
	service := roleInternal.NewRoleService(nil)
	_, etag := service.PermissionsManifest()
	decoded, err := hex.DecodeString(etag)
	require.NoError(t, err)
	require.Len(t, decoded, 8)
	_, cached := service.PermissionsManifest()
	require.Equal(t, etag, cached)

	service.RegisterPluginPermissions("storage", "Storage", []string{"scan"})
	manifest, updated := service.PermissionsManifest()
	require.NotEqual(t, etag, updated)
	require.Equal(t, "plugin:storage:scan", manifest.Resources[len(manifest.Resources)-1].Actions[0].Permission)

	service.UnregisterPluginPermissions("storage")
	_, restored := service.PermissionsManifest()
	require.Equal(t, etag, restored)
	require.Equal(t, "plugin:storage:scan", manifest.Resources[len(manifest.Resources)-1].Actions[0].Permission)
}
