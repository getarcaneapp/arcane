package apikey

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

func setupAPIKeyServiceTestDB(t *testing.T) *database.DB {
	t.Helper()
	return databaseTesting.New(t)
}

func setupAPIKeyService(t *testing.T) (*ApiKeyService, *database.DB, *userInternal.UserService) {
	t.Helper()

	db := setupAPIKeyServiceTestDB(t)
	roleService := roleInternal.NewRoleService(db)
	t.Cleanup(roleService.Stop)
	require.NoError(t, roleService.EnsureBuiltInRoles(t.Context()))
	userService := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleService,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	t.Cleanup(userService.Stop)
	service := NewApiKeyService(db, userService, roleService)
	t.Cleanup(service.Stop)
	return service, db, userService
}

func createTestAPIKeyUser(t *testing.T, ctx context.Context, userService *userInternal.UserService, id string, usernames ...string) *database.User {
	t.Helper()
	username := "user-" + id
	if len(usernames) > 0 {
		username = usernames[0]
	}

	localUser := &database.User{
		ID:       id,
		Username: username,
	}

	created, err := userService.CreateUser(ctx, localUser)
	require.NoError(t, err)
	return created
}

func fetchAPIKey(t *testing.T, db *database.DB, keyID string) database.ApiKey {
	t.Helper()

	apiKey, err := db.GetApiKey(t.Context(), keyID)
	require.NoError(t, err)
	return apiKey
}

func listAPIKeysForUser(t *testing.T, db *database.DB, userID string) []database.ApiKey {
	t.Helper()

	apiKeys, err := db.ListUserApiKeys(t.Context(), &userID)
	require.NoError(t, err)
	return apiKeys
}

func createTestEnvironment(t *testing.T, db *database.DB, id string) {
	t.Helper()
	_, err := db.CreateEnvironment(t.Context(), database.CreateEnvironmentParams{ID: id, ApiURL: "agent://" + id})
	require.NoError(t, err)
}

func invalidateAPIKey(rawKey string) string {
	if rawKey == "" {
		return rawKey
	}

	if strings.HasSuffix(rawKey, "0") {
		return rawKey[:len(rawKey)-1] + "1"
	}

	return rawKey[:len(rawKey)-1] + "0"
}

func createDefaultAdminUser(t *testing.T, ctx context.Context, service *ApiKeyService, userService *userInternal.UserService) *database.User {
	t.Helper()

	localUser := &database.User{
		ID:       "default-admin-user",
		Username: "arcane",
	}

	created, err := userService.CreateUser(ctx, localUser)
	require.NoError(t, err)
	grantAPIKeyTestAdmin(t, ctx, service, created.ID)
	return created
}

func grantAPIKeyTestAdmin(t *testing.T, ctx context.Context, service *ApiKeyService, userID string) {
	t.Helper()
	require.NoError(t, service.roleService.ReplaceUserAssignments(ctx, userID, roleInternal.RoleAssignmentSourceManual, []database.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleAdmin},
	}))
}

func TestDeleteApiKeyRejectsStaticKey(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	adminUser := createDefaultAdminUser(t, ctx, service, userService)

	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", "arc_bootstrapprotected1234567890"))
	created := listAPIKeysForUser(t, db, adminUser.ID)[0]

	err := service.DeleteApiKey(ctx, created.ID)
	require.ErrorIs(t, err, ErrApiKeyProtected)

	apiKeys := listAPIKeysForUser(t, db, adminUser.ID)
	require.Len(t, apiKeys, 1)
	require.Equal(t, created.ID, apiKeys[0].ID)
}

func TestUpdateApiKeyRejectsStaticKey(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	adminUser := createDefaultAdminUser(t, ctx, service, userService)

	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", "arc_bootstrapupdateprotected1234567890"))
	created := listAPIKeysForUser(t, db, adminUser.ID)[0]

	updated, err := service.UpdateApiKey(ctx, authz.SudoPermissionSet(), created.ID, ApiKeyUpdate{
		Request: types.ApiKey{
			Name:        "renamed",
			Description: new("updated description"),
		},
		Submitted: map[string]bool{"name": true, "description": true},
	})
	require.Nil(t, updated)
	require.ErrorIs(t, err, ErrApiKeyProtected)

	apiKeys := listAPIKeysForUser(t, db, adminUser.ID)
	require.Len(t, apiKeys, 1)
	require.Equal(t, defaultAdminAPIKeyName, apiKeys[0].Name)
	require.NotNil(t, apiKeys[0].Description)
	require.Equal(t, *defaultAdminAPIKeyDescription, *apiKeys[0].Description)
}

func TestUpdateApiKeyRollsBackMetadataWhenPermissionUpdateFails(t *testing.T) {
	ctx := t.Context()
	db := setupAPIKeyServiceTestDB(t)

	roleSvc := roleInternal.NewRoleService(db)
	require.NoError(t, roleSvc.EnsureBuiltInRoles(ctx))
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleSvc,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	service := NewApiKeyService(db, userSvc, roleSvc)
	admin := createTestAPIKeyUser(t, ctx, userSvc, "admin-update-rollback", "admin-update-rollback")
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, admin.ID, roleInternal.RoleAssignmentSourceManual, []database.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleAdmin, EnvironmentID: nil},
	}))

	created, err := service.CreateApiKey(ctx, admin.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "original",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)

	databaseTesting.Exec(t, db, "CREATE TRIGGER reject_containers_read BEFORE INSERT ON api_key_permissions WHEN NEW.permission = 'containers:read' BEGIN SELECT RAISE(ABORT, 'rejected'); END")
	updated, err := service.UpdateApiKey(ctx, authz.SudoPermissionSet(), created.ID, ApiKeyUpdate{
		Request: types.ApiKey{
			Name:        "renamed",
			Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersRead}},
		},
		Submitted: map[string]bool{"name": true, "permissions": true},
	})
	require.Nil(t, updated)
	require.Error(t, err)

	stored := fetchAPIKey(t, db, created.ID)
	require.Equal(t, "original", stored.Name)
}

func TestCreateApiKeyRejectsGrantsBeyondCallerPermissions(t *testing.T) {
	ctx := t.Context()
	service, _, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-escalation")
	grantAPIKeyTestAdmin(t, ctx, service, localUser.ID)

	callerPerms := authz.NewPermissionSet()
	callerPerms.AddGlobal(authz.PermContainersList)

	_, err := service.CreateApiKey(ctx, localUser.ID, callerPerms, types.ApiKey{
		Name:        "escalated",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermApiKeysCreate}},
	})
	require.ErrorIs(t, err, ErrApiKeyPermissionEscalation)

	created, err := service.CreateApiKey(ctx, localUser.ID, callerPerms, types.ApiKey{
		Name:        "allowed",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)
	require.Equal(t, ApiKeyKindScoped, created.Kind)
}

func TestApiKeyGrantsAreCappedByOwnerRoles(t *testing.T) {
	ctx := t.Context()
	db := setupAPIKeyServiceTestDB(t)

	roleSvc := roleInternal.NewRoleService(db)
	require.NoError(t, roleSvc.EnsureBuiltInRoles(ctx))
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleSvc,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	service := NewApiKeyService(db, userSvc, roleSvc)
	// Owner has no roles at all — their permission ceiling is empty.
	owner := createTestAPIKeyUser(t, ctx, userSvc, "roleless-owner", "roleless-owner")

	// Create path: even a sudo caller cannot mint a key above the owner's roles.
	_, err := service.CreateApiKey(ctx, owner.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "above-owner",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.ErrorIs(t, err, ErrApiKeyPermissionEscalation)

	require.NoError(t, db.SaveApiKey(ctx, database.SaveApiKeyParams{
		ID:        "grantless",
		Name:      "grantless",
		KeyHash:   "hash",
		KeyPrefix: "arc_gless",
		Kind:      ApiKeyKindScoped,
		UserID:    new(owner.ID),
	}))
	_, err = service.UpdateApiKey(ctx, authz.SudoPermissionSet(), "grantless", ApiKeyUpdate{
		Request: types.ApiKey{
			Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
		},
		Submitted: map[string]bool{"permissions": true},
	})
	require.ErrorIs(t, err, ErrApiKeyPermissionEscalation)

	// Ownerless rows (not env-bootstrap; no production path creates these)
	// have no owner ceiling to validate against — grant edits are refused.
	require.NoError(t, db.SaveApiKey(ctx, database.SaveApiKeyParams{
		ID:        "orphaned",
		Name:      "orphaned",
		KeyHash:   "orphaned-hash",
		KeyPrefix: "arc_orph",
		Kind:      ApiKeyKindScoped,
	}))
	_, err = service.UpdateApiKey(ctx, authz.SudoPermissionSet(), "orphaned", ApiKeyUpdate{
		Request: types.ApiKey{
			Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
		},
		Submitted: map[string]bool{"permissions": true},
	})
	require.ErrorIs(t, err, ErrApiKeyProtected)
}

func TestCreatePersonalApiKeyHasNoGrantsAndCannotGainAny(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-personal")

	_, err := service.CreatePersonalApiKey(ctx, localUser.ID, types.ApiKey{Name: " \t "})
	require.EqualError(t, err, "name: must contain at least 1 characters after normalization")
	created, err := service.CreatePersonalApiKey(ctx, localUser.ID, types.ApiKey{Name: "  cafe\u0301 personal  "})
	require.NoError(t, err)
	require.Equal(t, "café personal", created.Name)
	require.Equal(t, ApiKeyKindPersonal, created.Kind)
	require.Empty(t, created.Permissions)
	require.Equal(t, ApiKeyKindPersonal, fetchAPIKey(t, db, created.ID).Kind)

	// Attaching grants to a personal key is rejected even for sudo callers.
	_, err = service.UpdateApiKey(ctx, authz.SudoPermissionSet(), created.ID, ApiKeyUpdate{
		Request: types.ApiKey{
			Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
		},
		Submitted: map[string]bool{"permissions": true},
	})
	require.ErrorIs(t, err, ErrApiKeyPersonalNoGrants)

	// Service accounts cannot mint or use personal API keys.
	serviceAccount := database.CreateUserParams{
		ID:               "svc-personal-key",
		Username:         "svc_federated_test",
		IsServiceAccount: true,
		TimeFormat:       types.TimeFormatAuto,
	}
	require.NoError(t, db.CreateUser(ctx, serviceAccount))
	_, err = service.CreatePersonalApiKey(ctx, serviceAccount.ID, types.ApiKey{Name: "persistent"})
	require.ErrorIs(t, err, common.ErrForbidden)

	rawLegacyKey, err := service.generateApiKey()
	require.NoError(t, err)
	legacyKey, err := service.createAPIKeyWithRawKey(ctx, db.Queries, &serviceAccount.ID, rawLegacyKey, types.ApiKey{Name: "pre-existing"}, nil, nil, ApiKeyKindPersonal)
	require.NoError(t, err)
	_, _, err = service.ValidateApiKeyWithID(ctx, legacyKey.Key)
	require.ErrorIs(t, err, ErrApiKeyInvalid)
}

func TestReconcileDefaultAdminAPIKeyRotationEvictsRacingCacheFill(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	adminUser := createDefaultAdminUser(t, ctx, service, userService)

	oldKey := "arc_bootstraprotateold1234567890"
	newKey := "arc_bootstraprotatenew1234567890"
	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", oldKey))
	oldRow := listAPIKeysForUser(t, db, adminUser.ID)[0]

	service.storeValidatedKey(service.cacheGen.Load(), service.hashRawAPIKey(oldKey), oldRow)
	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", newKey))

	_, _, err := service.ValidateApiKeyWithID(ctx, oldKey)
	require.ErrorIs(t, err, ErrApiKeyInvalid)

	validatedUser, _, err := service.ValidateApiKeyWithID(ctx, newKey)
	require.NoError(t, err)
	require.Equal(t, adminUser.ID, validatedUser.ID)
}

func TestReconcileDefaultAdminAPIKeyDeletesManagedKeyWhenUnset(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	adminUser := createDefaultAdminUser(t, ctx, service, userService)

	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", "arc_bootstrapdelete1234567890"))
	require.Len(t, listAPIKeysForUser(t, db, adminUser.ID), 1)

	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", ""))
	require.Empty(t, listAPIKeysForUser(t, db, adminUser.ID))
}

func TestReconcileDefaultAdminAPIKeyPreservesUserManagedKeys(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	adminUser := createDefaultAdminUser(t, ctx, service, userService)

	userCreated, err := service.CreateApiKey(ctx, adminUser.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "manual-key",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)

	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", "arc_bootstrapmanualsafe1234567890"))

	apiKeys := listAPIKeysForUser(t, db, adminUser.ID)
	require.Len(t, apiKeys, 2)

	foundUserKey := false
	foundManagedKey := false
	for _, apiKey := range apiKeys {
		if apiKey.ID == userCreated.ID {
			foundUserKey = true
			require.Nil(t, apiKey.ManagedBy)
			require.Equal(t, "manual-key", apiKey.Name)
		}
		if apiKey.ManagedBy != nil && *apiKey.ManagedBy == managedByAdminBootstrap {
			foundManagedKey = true
		}
	}

	require.True(t, foundUserKey)
	require.True(t, foundManagedKey)
}

func TestAPIKeyHashingUsesSHA256AndUpgradesLegacyArgon2(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-hash-upgrade", "arcane")
	grantAPIKeyTestAdmin(t, ctx, service, localUser.ID)

	created, err := service.CreateApiKey(ctx, localUser.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "sha-key",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(fetchAPIKey(t, db, created.ID).KeyHash, apiKeySHA256HashPrefix))

	legacyHash, err := userService.HashPassword(ctx, created.Key)
	require.NoError(t, err)
	require.NoError(t, db.UpgradeApiKeyHash(ctx, database.UpgradeApiKeyHashParams{ID: created.ID, KeyHash: legacyHash, PreviousKeyHash: fetchAPIKey(t, db, created.ID).KeyHash}))

	validatedUser, _, err := service.ValidateApiKeyWithID(ctx, created.Key)
	require.NoError(t, err)
	require.Equal(t, localUser.ID, validatedUser.ID)
	require.Equal(t, apiKeySHA256HashPrefix+kit.SHA256Hex(created.Key), fetchAPIKey(t, db, created.ID).KeyHash)

	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", "arc_staticoperatorkey1234567890"))
	_, static, err := service.ValidateApiKeyWithID(ctx, "arc_staticoperatorkey1234567890")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(fetchAPIKey(t, db, static.ID).KeyHash, "$argon2id$"))
}

func TestValidateAPIKeyCacheSkipsHashValidationAndInvalidatesOnRevoke(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-cached")
	grantAPIKeyTestAdmin(t, ctx, service, localUser.ID)

	created, err := service.CreateApiKey(ctx, localUser.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "cached-key",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)

	_, _, err = service.ValidateApiKeyWithID(ctx, created.Key)
	require.NoError(t, err)

	// Corrupt the stored hash: a second validation can only succeed by hitting
	// the validated-key cache and skipping the Argon2id check.
	require.NoError(t, db.UpgradeApiKeyHash(ctx, database.UpgradeApiKeyHashParams{ID: created.ID, KeyHash: "corrupted", PreviousKeyHash: fetchAPIKey(t, db, created.ID).KeyHash}))

	validatedUser, _, err := service.ValidateApiKeyWithID(ctx, created.Key)
	require.NoError(t, err)
	require.Equal(t, localUser.ID, validatedUser.ID)

	// Revocation must reject immediately despite the cache.
	require.NoError(t, service.DeleteApiKey(ctx, created.ID))
	_, _, err = service.ValidateApiKeyWithID(ctx, created.Key)
	require.ErrorIs(t, err, ErrApiKeyInvalid)
}

func TestValidateAPIKeyCacheFillDroppedWhenRevocationRacesValidation(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-fill-race")
	grantAPIKeyTestAdmin(t, ctx, service, localUser.ID)

	created, err := service.CreateApiKey(ctx, localUser.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "fill-race-key",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)

	gen := service.cacheGen.Load()
	stored := fetchAPIKey(t, db, created.ID)
	require.NoError(t, service.DeleteApiKey(ctx, created.ID))
	service.storeValidatedKey(gen, service.hashRawAPIKey(created.Key), stored)

	_, _, err = service.ValidateApiKeyWithID(ctx, created.Key)
	require.ErrorIs(t, err, ErrApiKeyInvalid)
}

func TestApiKeyProtectedWhileEnvironmentReferenced(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)

	envID := "env-referenced"
	createTestEnvironment(t, db, envID)
	created, err := service.CreateEnvironmentApiKey(ctx, envID)
	require.NoError(t, err)
	_, err = db.LinkEnvironmentApiKey(ctx, database.LinkEnvironmentApiKeyParams{ID: envID, ApiKeyID: &created.ID})
	require.NoError(t, err)

	require.ErrorIs(t, service.DeleteApiKey(ctx, created.ID), ErrApiKeyProtected)
	_, err = service.UpdateApiKey(ctx, authz.SudoPermissionSet(), created.ID, ApiKeyUpdate{
		Request:   types.ApiKey{Name: "renamed"},
		Submitted: map[string]bool{"name": true},
	})
	require.ErrorIs(t, err, ErrApiKeyProtected)

	// Legacy pre-046 bootstrap rows carry an owner; the reference alone must
	// still protect them.
	legacyUserID := createTestAPIKeyUser(t, ctx, userService, "legacy-owner").ID
	require.NoError(t, db.SaveApiKey(ctx, database.SaveApiKeyParams{
		ID:            "legacy-key",
		Name:          "Environment Bootstrap Key - legacy",
		KeyHash:       "hash",
		KeyPrefix:     "arc_lgcy",
		Kind:          ApiKeyKindScoped,
		UserID:        &legacyUserID,
		EnvironmentID: new("env-referenced"),
	}))
	_, err = db.LinkEnvironmentApiKey(ctx, database.LinkEnvironmentApiKeyParams{ID: envID, ApiKeyID: new("legacy-key"), PreviousApiKeyID: &created.ID})
	require.NoError(t, err)
	require.ErrorIs(t, service.DeleteApiKey(ctx, "legacy-key"), ErrApiKeyProtected)

	// The first key is no longer referenced (simulates regeneration): stale
	// keys are deletable.
	require.NoError(t, service.DeleteApiKey(ctx, created.ID))
}

func TestValidateAPIKeyInvalidDoesNotUpdateLastUsedAt(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-invalid")
	grantAPIKeyTestAdmin(t, ctx, service, localUser.ID)

	created, err := service.CreateApiKey(ctx, localUser.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "invalid-key",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)

	_, _, err = service.ValidateApiKeyWithID(ctx, invalidateAPIKey(created.Key))
	require.ErrorIs(t, err, ErrApiKeyInvalid)

	apiKey := fetchAPIKey(t, db, created.ID)
	require.Nil(t, apiKey.LastUsedAt)
}

func TestGetEnvironmentByAPIKeyExpiredDoesNotUpdateLastUsedAt(t *testing.T) {
	ctx := t.Context()
	service, db, _ := setupAPIKeyService(t)

	createTestEnvironment(t, db, "env-expired")
	created, err := service.CreateEnvironmentApiKey(ctx, "env-expired")
	require.NoError(t, err)

	stored := fetchAPIKey(t, db, created.ID)
	require.NoError(t, db.SaveApiKey(ctx, database.SaveApiKeyParams{
		ID:            stored.ID,
		Name:          stored.Name,
		Description:   stored.Description,
		KeyHash:       stored.KeyHash,
		KeyPrefix:     stored.KeyPrefix,
		ExpiresAt:     new(time.Now().Add(-time.Minute)),
		CreatedAt:     stored.CreatedAt,
		EnvironmentID: stored.EnvironmentID,
		Kind:          stored.Kind,
	}))

	_, err = service.GetEnvironmentByApiKey(ctx, created.Key)
	require.ErrorIs(t, err, ErrApiKeyExpired)

	apiKey := fetchAPIKey(t, db, created.ID)
	require.Nil(t, apiKey.LastUsedAt)
}

func TestCreateEnvironmentApiKeySeedsAllPermissionsScopedToEnv(t *testing.T) {
	ctx := t.Context()
	db := setupAPIKeyServiceTestDB(t)

	roleSvc := roleInternal.NewRoleService(db)
	require.NoError(t, roleSvc.EnsureBuiltInRoles(ctx))
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleSvc,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	service := NewApiKeyService(db, userSvc, roleSvc)
	admin := createTestAPIKeyUser(t, ctx, userSvc, "admin-env-bootstrap", "admin-env-bootstrap")
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, admin.ID, roleInternal.RoleAssignmentSourceManual, []database.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleAdmin, EnvironmentID: nil},
	}))

	envID := "env-bootstrap-test"
	createTestEnvironment(t, db, envID)
	created, err := service.CreateEnvironmentApiKey(ctx, envID)
	require.NoError(t, err)

	grants, err := db.ListApiKeyPermissions(ctx, created.ID)
	require.NoError(t, err)
	envPerms := make(map[string]struct{}, len(grants))
	for _, grant := range grants {
		require.Equal(t, envID, kit.FromPtr(grant.EnvironmentID), "bootstrap key permissions must be scoped to the environment, not global")
		envPerms[grant.Permission] = struct{}{}
	}
	for _, p := range authz.AllPermissions() {
		_, has := envPerms[p]
		require.True(t, has, "missing permission %s on bootstrap key", p)
	}
}

func TestBackfillApiKeyPermissionsRepairsExistingBootstrapKey(t *testing.T) {
	ctx := t.Context()
	db := setupAPIKeyServiceTestDB(t)

	roleSvc := roleInternal.NewRoleService(db)
	require.NoError(t, roleSvc.EnsureBuiltInRoles(ctx))
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleSvc,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	service := NewApiKeyService(db, userSvc, roleSvc)

	// Simulate a pre-existing env-bootstrap key with NO permission grants
	// (e.g., created on a deployment where the per-key seed step failed).
	envID := "env-broken-bootstrap"
	createTestEnvironment(t, db, envID)
	require.NoError(t, db.SaveApiKey(ctx, database.SaveApiKeyParams{
		ID:            "broken-key",
		Name:          "Environment Bootstrap Key - broken",
		KeyHash:       "hash",
		KeyPrefix:     "arc_brkn",
		Kind:          ApiKeyKindScoped,
		EnvironmentID: &envID,
	}))

	// A user-owned key with a single deliberate grant must NOT be rehydrated
	// from the owner's effective permissions by the backfill.
	owner := createTestAPIKeyUser(t, ctx, userSvc, "backfill-scoped-owner")
	scopedKey := database.SaveApiKeyParams{
		ID:        "scoped-key",
		Name:      "Custom scoped key",
		KeyHash:   "scoped-hash",
		KeyPrefix: "arc_scpd",
		Kind:      ApiKeyKindScoped,
		UserID:    &owner.ID,
	}
	require.NoError(t, db.SaveApiKey(ctx, scopedKey))
	require.NoError(t, db.CreateApiKeyPermission(ctx, database.CreateApiKeyPermissionParams{
		ID:         "grant",
		ApiKeyID:   scopedKey.ID,
		Permission: authz.PermTemplatesRead,
	}))

	require.NoError(t, service.BackfillApiKeyPermissions(ctx))

	grants, err := db.ListApiKeyPermissions(ctx, "broken-key")
	require.NoError(t, err)
	grants = slices.DeleteFunc(grants, func(grant database.ApiKeyPermission) bool { return kit.FromPtr(grant.EnvironmentID) != envID })
	require.Len(t, grants, len(authz.AllPermissions()))

	scopedPerms, err := db.ListApiKeyPermissions(ctx, scopedKey.ID)
	require.NoError(t, err)
	require.Len(t, scopedPerms, 1)
	require.Equal(t, authz.PermTemplatesRead, scopedPerms[0].Permission)
}

func TestApiKeyGrantsExpandToRequiredPermissionsInTheirScope(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	createTestEnvironment(t, db, "env-a")
	createTestEnvironment(t, db, "env-b")
	owner := createTestAPIKeyUser(t, ctx, userService, "dependency-owner")
	grantAPIKeyTestAdmin(t, ctx, service, owner.ID)
	grantStrings := func(grants []types.ApiKeyPermissionGrant) []string {
		out := make([]string, len(grants))
		for i, grant := range grants {
			out[i] = grant.Permission + "@" + kit.FromPtr(grant.EnvironmentID)
		}
		return out
	}

	created, err := service.CreateApiKey(ctx, owner.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name: "dependencies",
		Permissions: []types.ApiKeyPermissionGrant{
			{EnvironmentID: new("env-a"), Permission: authz.PermContainersStart},
			{Permission: authz.PermSettingsUpdate},
		},
	})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{
		authz.PermContainersList + "@env-a",
		authz.PermContainersRead + "@env-a",
		authz.PermContainersStart + "@env-a",
		authz.PermActivitiesList + "@env-a",
		authz.PermActivitiesRead + "@env-a",
		authz.PermSettingsRead + "@",
		authz.PermSettingsUpdate + "@",
	}, grantStrings(created.Permissions))

	updated, err := service.UpdateApiKey(ctx, authz.SudoPermissionSet(), created.ID, ApiKeyUpdate{
		Request: types.ApiKey{
			Permissions: []types.ApiKeyPermissionGrant{{EnvironmentID: new("env-b"), Permission: authz.PermSwarmNodesPromote}},
		},
		Submitted: map[string]bool{"permissions": true},
	})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{
		authz.PermSwarmRead + "@env-b",
		authz.PermSwarmNodesList + "@env-b",
		authz.PermSwarmNodesRead + "@env-b",
		authz.PermSwarmNodesPromote + "@env-b",
	}, grantStrings(updated.Permissions))
}
