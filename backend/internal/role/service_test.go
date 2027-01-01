package role_test

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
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

func TestBackfillLegacyRoleAssignments(t *testing.T) {
	ctx := t.Context()

	t.Run("converts legacy roles once", func(t *testing.T) {
		db, err := database.Initialize(ctx, "file:"+filepath.Join(t.TempDir(), "arcane.db"), database.MigrationOptions{})
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, db.Close()) })
		var hasRoles bool
		require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pragma_table_info('users') WHERE name = 'roles')").Scan(&hasRoles))
		require.True(t, hasRoles)
		roleSvc := roleInternal.NewRoleService(db)
		require.NoError(t, roleSvc.EnsureBuiltInRoles(ctx))
		createTestEnvironment(t, db, "env-1", "http://env-1")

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
			require.NoError(t, db.CreateUser(ctx, database.CreateUserParams{ID: id, Username: id, PasswordHash: "unused", TimeFormat: types.TimeFormatAuto, Roles: database.LegacyRoles(roles)}))
		}
		require.NoError(t, db.CreateUserAssignment(ctx, database.CreateUserAssignmentParams{
			ID:     "assignment",
			UserID: "seed-admin",
			RoleID: authz.BuiltInRoleAdmin,
			Source: roleInternal.RoleAssignmentSourceManual,
		}))
		envID := "env-1"
		require.NoError(t, roleSvc.ReplaceUserAssignments(
			ctx,
			"scoped-manual",
			roleInternal.RoleAssignmentSourceManual,
			[]database.UserRoleAssignment{{RoleID: authz.BuiltInRoleViewer, EnvironmentID: &envID}},
		))
		require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, "global-oidc", roleInternal.RoleAssignmentSourceOidc, []database.UserRoleAssignment{{RoleID: authz.BuiltInRoleViewer}}))

		require.NoError(t, roleSvc.BackfillLegacyRoleAssignments(ctx))
		require.Equal(t, []string{authz.BuiltInRoleAdmin}, assignedRoleIDs(t, roleSvc, "legacy-admin"))
		for _, id := range []string{"legacy-user", "legacy-empty", "legacy-null", "legacy-blank", "legacy-broken"} {
			require.Equal(t, []string{authz.BuiltInRoleViewer}, assignedRoleIDs(t, roleSvc, id), id)
		}
		scoped, err := roleSvc.ListUserAssignments(ctx, "scoped-manual")
		require.NoError(t, err)
		require.Len(t, scoped, 1)
		require.Equal(t, &envID, scoped[0].UserRoleAssignment.EnvironmentID)
		oidc, err := roleSvc.ListUserAssignments(ctx, "global-oidc")
		require.NoError(t, err)
		require.Len(t, oidc, 1)
		require.Equal(t, roleInternal.RoleAssignmentSourceOidc, oidc[0].UserRoleAssignment.Source)
		sets, err := roleInternal.ResolvePermissionsForUsersInDB(ctx, db.Queries, []string{"scoped-manual"})
		require.NoError(t, err)
		require.True(t, sets["scoped-manual"].Allows(authz.PermContainersList, "env-1"))
		require.False(t, sets["scoped-manual"].Allows(authz.PermContainersList, ""))

		require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, "legacy-user", roleInternal.RoleAssignmentSourceManual, nil))
		require.NoError(t, db.CreateUser(ctx, database.CreateUserParams{ID: "later-admin", Username: "later-admin", PasswordHash: "unused", TimeFormat: types.TimeFormatAuto, Roles: `["admin"]`}))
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
		ids = append(ids, a.UserRoleAssignment.RoleID)
	}
	return ids
}

func TestEnsureBuiltInRolesMigratesVariablePermissionsWithoutBackfillingCustomGrants(t *testing.T) {
	ctx := t.Context()
	userSvc, roleSvc := setupUserAndRoleServices(t)

	customRole, err := roleSvc.CreateRole(ctx, "Template Reader", nil, []string{authz.PermTemplatesRead})
	require.NoError(t, err)
	owner := createTestUser(t, userSvc, "variable-migration-owner", "variable-migration-owner")
	scopedKey := database.SaveApiKeyParams{
		ID:        "scoped-key",
		Name:      "Custom scoped key",
		KeyHash:   "variable-migration-hash",
		KeyPrefix: "arc_vars",
		Kind:      "scoped",
		UserID:    &owner.ID,
	}
	require.NoError(t, userSvc.SaveApiKey(ctx, scopedKey))
	require.NoError(t, userSvc.CreateApiKeyPermission(ctx, database.CreateApiKeyPermissionParams{
		ID:         "grant",
		ApiKeyID:   scopedKey.ID,
		Permission: authz.PermTemplatesRead,
	}))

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
	editor, err := userSvc.GetRole(ctx, authz.BuiltInRoleEditor)
	require.NoError(t, err)
	editor.Permissions = oldEditorPermissions
	require.NoError(t, userSvc.SaveRole(ctx, database.SaveRoleParams(editor)))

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

	keyPermissions, err := userSvc.ListApiKeyPermissions(ctx, scopedKey.ID)
	require.NoError(t, err)
	require.Len(t, keyPermissions, 1)
	require.Equal(t, authz.PermTemplatesRead, keyPermissions[0].Permission)
}

func TestEffectiveGlobalAdminCountIncludesCustomAllPermissionsRole(t *testing.T) {
	ctx := t.Context()
	userSvc, roleSvc := setupUserAndRoleServices(t)
	customAdmin := createTestUser(t, userSvc, "custom-admin", "custom-admin")
	customRole, err := roleSvc.CreateRole(ctx, "Custom Admin", nil, authz.AllPermissions())
	require.NoError(t, err)

	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, customAdmin.ID, roleInternal.RoleAssignmentSourceManual, []database.UserRoleAssignment{
		{RoleID: customRole.ID, EnvironmentID: nil},
	}))

	admins, err := roleInternal.GlobalAdminsInDB(ctx, userSvc.Queries, database.ListGlobalGrantsParams{})
	require.NoError(t, err)
	require.Len(t, admins, 1)
	require.NoError(t, roleSvc.AssertGlobalAdminExists(ctx, userSvc.Queries))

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
	createTestEnvironment(t, userSvc, envID, "http://localhost:3552")

	globalAdmin := createTestUser(t, userSvc, "global-admin", "global-admin")
	envScopedAdmin := createTestUser(t, userSvc, "env-scoped-admin", "env-scoped-admin")
	serviceAdmin := database.CreateUserParams{
		ID:               "service-admin",
		Username:         "service-admin",
		IsServiceAccount: true,
		TimeFormat:       types.TimeFormatAuto,
	}
	require.NoError(t, userSvc.CreateUser(ctx, serviceAdmin))

	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, globalAdmin.ID, roleInternal.RoleAssignmentSourceManual, []database.UserRoleAssignment{
		{RoleID: customRole.ID, EnvironmentID: nil},
	}))
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, envScopedAdmin.ID, roleInternal.RoleAssignmentSourceManual, []database.UserRoleAssignment{
		{RoleID: customRole.ID, EnvironmentID: &envID},
	}))
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, serviceAdmin.ID, roleInternal.RoleAssignmentSourceManual, []database.UserRoleAssignment{
		{RoleID: customRole.ID, EnvironmentID: nil},
	}))

	admins, err := roleInternal.GlobalAdminsInDB(ctx, userSvc.Queries, database.ListGlobalGrantsParams{})
	require.NoError(t, err)
	require.Len(t, admins, 1)
}

func setupAuthServiceTestDB(t *testing.T) *database.DB {
	t.Helper()
	return databaseTesting.New(t)
}

func setupUserAndRoleServices(t *testing.T) (*database.DB, *roleInternal.RoleService) {
	t.Helper()
	db := setupAuthServiceTestDB(t)
	roleService := roleInternal.NewRoleService(db)
	require.NoError(t, roleService.EnsureBuiltInRoles(t.Context()))
	return db, roleService
}

func createTestUser(t *testing.T, db *database.DB, id, username string) *database.User {
	t.Helper()
	created := &database.User{ID: id, Username: username, TimeFormat: types.TimeFormatAuto}
	require.NoError(t, db.CreateUser(t.Context(), database.CreateUserParams(*created)))
	return created
}

func grantGlobalAdmin(t *testing.T, roleService *roleInternal.RoleService, userID string) {
	t.Helper()
	require.NoError(t, roleService.ReplaceUserAssignments(t.Context(), userID, roleInternal.RoleAssignmentSourceManual, []database.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleAdmin},
	}))
}

func createTestEnvironment(t *testing.T, db *database.DB, id, apiURL string) {
	t.Helper()
	now := time.Now()
	_, err := db.CreateEnvironment(t.Context(), database.CreateEnvironmentParams{
		ID: id, CreatedAt: now, UpdatedAt: &now,
		Name:    "env-" + id,
		ApiURL:  apiURL,
		Status:  "online",
		Enabled: true,
	})
	require.NoError(t, err)
}

func TestResolveExecutionPermissions(t *testing.T) {
	t.Run("personal keys use current user permissions and explicit scope", func(t *testing.T) {
		db, service := setupUserAndRoleServices(t)
		owner := createTestUser(t, db, "owner", "owner")
		grantGlobalAdmin(t, service, owner.ID)
		environmentID := "env-1"
		createTestEnvironment(t, db, environmentID, "")
		key := database.SaveApiKeyParams{ID: "personal", Kind: "personal", UserID: &owner.ID, EnvironmentID: &environmentID}
		require.NoError(t, db.SaveApiKey(t.Context(), key))
		permissions, err := service.ResolveExecutionPermissions(t.Context(), owner.ID, key.ID)
		require.NoError(t, err)
		require.True(t, permissions.Allows(authz.PermJobsRun, environmentID))
		require.False(t, permissions.Allows(authz.PermJobsRun, "env-2"))
		require.False(t, permissions.IsGlobalAdmin())

		require.NoError(t, db.DeleteUserAssignments(t.Context(), database.DeleteUserAssignmentsParams{UserID: owner.ID, Source: roleInternal.RoleAssignmentSourceManual}))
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
		createTestEnvironment(t, db, environmentID, "")
		key := database.SaveApiKeyParams{ID: "scoped", Kind: "scoped", UserID: &owner.ID, EnvironmentID: &environmentID}
		require.NoError(t, db.SaveApiKey(t.Context(), key))
		require.NoError(t, service.SetApiKeyPermissionsInDB(t.Context(), db.Queries, key.ID, []types.ApiKeyPermissionGrant{{Permission: authz.PermJobsRun}}))
		cached, err := service.ResolveApiKeyPermissions(t.Context(), key.ID)
		require.NoError(t, err)
		require.True(t, cached.Allows(authz.PermJobsRun, "env-2"))
		permissions, err := service.ResolveExecutionPermissions(t.Context(), owner.ID, key.ID)
		require.NoError(t, err)
		require.True(t, permissions.Allows(authz.PermJobsRun, environmentID))
		require.False(t, permissions.Allows(authz.PermJobsRun, "env-2"))

		_, err = db.UpdateProvisionedUser(t.Context(), database.UpdateProvisionedUserParams{ID: owner.ID, Username: owner.Username, Disabled: true})
		require.NoError(t, err)
		for _, keyID := range []string{"", key.ID} {
			_, err = service.ResolveExecutionPermissions(t.Context(), owner.ID, keyID)
			require.Error(t, err)
		}
		_, err = db.UpdateProvisionedUser(t.Context(), database.UpdateProvisionedUserParams{ID: owner.ID, Username: owner.Username})
		require.NoError(t, err)

		require.NoError(t, db.DeleteApiKeyPermissions(t.Context(), key.ID))
		permissions, err = service.ResolveExecutionPermissions(t.Context(), owner.ID, key.ID)
		require.NoError(t, err)
		require.False(t, permissions.Allows(authz.PermJobsRun, environmentID))
	})

	t.Run("rejects invalid persisted identities", func(t *testing.T) {
		db, service := setupUserAndRoleServices(t)
		owner := createTestUser(t, db, "owner", "owner")
		otherOwner := createTestUser(t, db, "other", "other").ID
		emptyEnvironment := ""
		createTestEnvironment(t, db, emptyEnvironment, "")
		expired := time.Now().Add(-time.Minute)
		for _, key := range []database.SaveApiKeyParams{
			{ID: "expired", KeyHash: "expired", Kind: "personal", UserID: &owner.ID, ExpiresAt: &expired},
			{ID: "other-owner", KeyHash: "other-owner", Kind: "personal", UserID: &otherOwner},
			{ID: "ownerless", KeyHash: "ownerless", Kind: "scoped"},
			{ID: "invalid-kind", KeyHash: "invalid-kind", Kind: "unknown", UserID: &owner.ID},
			{ID: "invalid-scope", KeyHash: "invalid-scope", Kind: "personal", UserID: &owner.ID, EnvironmentID: &emptyEnvironment},
		} {
			require.NoError(t, db.SaveApiKey(t.Context(), key))
			_, err := service.ResolveExecutionPermissions(t.Context(), owner.ID, key.ID)
			require.Error(t, err, key.ID)
		}
		_, err := service.ResolveExecutionPermissions(t.Context(), owner.ID, "deleted-key")
		require.Error(t, err)
		require.NoError(t, db.DeleteUser(t.Context(), owner.ID))
		_, err = service.ResolveExecutionPermissions(t.Context(), owner.ID, "")
		require.Error(t, err)
	})
}
