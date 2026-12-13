package apikey

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/require"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	groupInternal "getarcane.dev/arcane/v3/internal/group"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	testEnvironmentRow struct {
		database.BaseModel
		AccessToken *string `gorm:"column:access_token"`
		ApiKeyID    *string `gorm:"column:api_key_id"`
		Name        string
		ApiUrl      string `gorm:"column:api_url"`
		Status      string
		Enabled     bool
	}
)

func setupAPIKeyServiceTestDB(t *testing.T) *database.DB {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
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
		&ApiKey{},
		&roleInternal.ApiKeyPermission{},
		&roleInternal.OidcRoleMapping{},
	))

	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)

	return &database.DB{DB: db}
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

func createTestAPIKeyUser(t *testing.T, ctx context.Context, userService *userInternal.UserService, id string, usernames ...string) *userInternal.User {
	t.Helper()
	username := "user-" + id
	if len(usernames) > 0 {
		username = usernames[0]
	}

	localUser := &userInternal.User{
		ID:       id,
		Username: username,
	}

	created, err := userService.CreateUser(ctx, localUser)
	require.NoError(t, err)
	return created
}

func fetchAPIKey(t *testing.T, db *database.DB, keyID string) ApiKey {
	t.Helper()

	var apiKey ApiKey
	err := db.WithContext(t.Context()).Where("id = ?", keyID).First(&apiKey).Error
	require.NoError(t, err)
	return apiKey
}

func listAPIKeysForUser(t *testing.T, db *database.DB, userID string) []ApiKey {
	t.Helper()

	var apiKeys []ApiKey
	err := db.WithContext(t.Context()).Where("user_id = ?", userID).Order("created_at asc").Find(&apiKeys).Error
	require.NoError(t, err)
	return apiKeys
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

func createDefaultAdminUser(t *testing.T, ctx context.Context, service *ApiKeyService, userService *userInternal.UserService) *userInternal.User {
	t.Helper()

	localUser := &userInternal.User{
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
	require.NoError(t, service.roleService.ReplaceUserAssignments(ctx, userID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleAdmin},
	}))
}

func TestListApiKeysPermissionQueryCountIsConstant(t *testing.T) {
	queryCounts := make(map[int]int64, 2)
	userQueryCounts := make(map[int]int64, 2)

	for _, keyCount := range []int{1, 5} {
		t.Run(fmt.Sprintf("%d_keys", keyCount), func(t *testing.T) {
			db := setupAPIKeyServiceTestDB(t)
			service := NewApiKeyService(db, userInternal.NewUserService(userInternal.UserServiceParams{
				DB:                   db,
				RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
			}), roleInternal.NewRoleService(db))
			userID := "query-count-user"

			apiKeys := make([]ApiKey, keyCount)
			permissions := make([]roleInternal.ApiKeyPermission, keyCount)
			for i := range keyCount {
				keyID := fmt.Sprintf("key-%d", i)
				apiKeys[i] = ApiKey{
					ID:        keyID,
					Name:      keyID,
					KeyHash:   "hash",
					KeyPrefix: fmt.Sprintf("arc_%04d", i),
					Kind:      ApiKeyKindScoped,
					UserID:    &userID,
				}
				permissions[i] = roleInternal.ApiKeyPermission{
					ID:         fmt.Sprintf("permission-%d", i),
					ApiKeyID:   keyID,
					Permission: authz.PermContainersList,
				}
			}
			require.NoError(t, db.Create(&apiKeys).Error)
			require.NoError(t, db.Create(&permissions).Error)

			var queryCount atomic.Int64
			require.NoError(t, db.Callback().Query().Before("gorm:query").Register("count_api_key_list_queries", func(*gorm.DB) {
				queryCount.Add(1)
			}))

			result, _, err := service.ListApiKeys(t.Context(), pagination.QueryParams{
				Limit: 100,
			})
			require.NoError(t, err)
			require.Len(t, result, keyCount)
			for _, apiKey := range result {
				require.Len(t, apiKey.Permissions, 1)
			}
			queryCounts[keyCount] = queryCount.Load()

			queryCount.Store(0)
			result, err = service.ListApiKeysByUser(t.Context(), userID)
			require.NoError(t, err)
			require.Len(t, result, keyCount)
			for _, apiKey := range result {
				require.Len(t, apiKey.Permissions, 1)
			}
			userQueryCounts[keyCount] = queryCount.Load()
		})
	}

	// Each list call spends one extra constant query on the set of
	// environment-referenced key ids (bootstrap-protection flag).
	require.Equal(t, int64(4), queryCounts[1])
	require.Equal(t, int64(4), queryCounts[5])
	require.Equal(t, int64(3), userQueryCounts[1])
	require.Equal(t, int64(3), userQueryCounts[5])
}

func TestCreateDefaultAdminAPIKeyUsesProvidedRawKey(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-default-admin")

	rawKey := "arc_bootstrapprovidedkey1234567890"
	created, err := service.CreateDefaultAdminAPIKey(ctx, localUser.ID, rawKey)
	require.NoError(t, err)
	require.Equal(t, rawKey, created.Key)
	require.Equal(t, defaultAdminAPIKeyName, created.Name)
	require.True(t, created.IsStatic)

	stored := fetchAPIKey(t, db, created.ID)
	require.NotEqual(t, rawKey, stored.KeyHash)
	require.Equal(t, rawKey[:len(apiKeyPrefix)+apiKeyPrefixLen], stored.KeyPrefix)
	require.NotNil(t, stored.ManagedBy)
	require.Equal(t, managedByAdminBootstrap, *stored.ManagedBy)
}

func TestReconcileDefaultAdminAPIKeyCreatesManagedKey(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	adminUser := createDefaultAdminUser(t, ctx, service, userService)

	rawKey := "arc_bootstrapcreate1234567890"
	err := service.ReconcileDefaultAdminAPIKey(ctx, "arcane", rawKey)
	require.NoError(t, err)

	apiKeys := listAPIKeysForUser(t, db, adminUser.ID)
	require.Len(t, apiKeys, 1)
	require.Equal(t, defaultAdminAPIKeyName, apiKeys[0].Name)
	require.NotNil(t, apiKeys[0].Description)
	require.Equal(t, *defaultAdminAPIKeyDescription, *apiKeys[0].Description)
	require.NotNil(t, apiKeys[0].ManagedBy)
	require.Equal(t, managedByAdminBootstrap, *apiKeys[0].ManagedBy)

	validatedUser, err := service.ValidateApiKey(ctx, rawKey)
	require.NoError(t, err)
	require.Equal(t, adminUser.ID, validatedUser.ID)
}

func TestDeleteApiKeyRejectsStaticKey(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	adminUser := createDefaultAdminUser(t, ctx, service, userService)

	created, err := service.CreateDefaultAdminAPIKey(ctx, adminUser.ID, "arc_bootstrapprotected1234567890")
	require.NoError(t, err)

	err = service.DeleteApiKey(ctx, created.ID)
	require.ErrorIs(t, err, ErrApiKeyProtected)

	apiKeys := listAPIKeysForUser(t, db, adminUser.ID)
	require.Len(t, apiKeys, 1)
	require.Equal(t, created.ID, apiKeys[0].ID)
}

func TestUpdateApiKeyRejectsStaticKey(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	adminUser := createDefaultAdminUser(t, ctx, service, userService)

	created, err := service.CreateDefaultAdminAPIKey(ctx, adminUser.ID, "arc_bootstrapupdateprotected1234567890")
	require.NoError(t, err)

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
	require.NoError(t, db.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_akp_uniq ON api_key_permissions(api_key_id, permission, COALESCE(environment_id, ''))").Error)

	roleSvc := roleInternal.NewRoleService(db)
	require.NoError(t, roleSvc.EnsureBuiltInRoles(ctx))
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleSvc,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	service := NewApiKeyService(db, userSvc, roleSvc)
	admin := createTestAPIKeyUser(t, ctx, userSvc, "admin-update-rollback", "admin-update-rollback")
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, admin.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleAdmin, EnvironmentID: nil},
	}))

	created, err := service.CreateApiKey(ctx, admin.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "original",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)

	require.NoError(t, db.Exec("CREATE TRIGGER reject_containers_read BEFORE INSERT ON api_key_permissions WHEN NEW.permission = 'containers:read' BEGIN SELECT RAISE(ABORT, 'rejected'); END").Error)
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

	require.NoError(t, db.WithContext(ctx).Create(&ApiKey{
		Name:      "grantless",
		KeyHash:   "hash",
		KeyPrefix: "arc_gless",
		UserID:    new(owner.ID),
	}).Error)
	var grantless ApiKey
	require.NoError(t, db.WithContext(ctx).Where("key_prefix = ?", "arc_gless").First(&grantless).Error)
	_, err = service.UpdateApiKey(ctx, authz.SudoPermissionSet(), grantless.ID, ApiKeyUpdate{
		Request: types.ApiKey{
			Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
		},
		Submitted: map[string]bool{"permissions": true},
	})
	require.ErrorIs(t, err, ErrApiKeyPermissionEscalation)

	// Ownerless rows (not env-bootstrap; no production path creates these)
	// have no owner ceiling to validate against — grant edits are refused.
	require.NoError(t, db.WithContext(ctx).Create(&ApiKey{
		Name:      "orphaned",
		KeyHash:   "hash",
		KeyPrefix: "arc_orph",
	}).Error)
	var orphan ApiKey
	require.NoError(t, db.WithContext(ctx).Where("key_prefix = ?", "arc_orph").First(&orphan).Error)
	_, err = service.UpdateApiKey(ctx, authz.SudoPermissionSet(), orphan.ID, ApiKeyUpdate{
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
	serviceAccount := &userInternal.User{
		ID:               "svc-personal-key",
		Username:         "svc_federated_test",
		IsServiceAccount: true,
	}
	require.NoError(t, db.WithContext(ctx).Create(serviceAccount).Error)
	_, err = service.CreatePersonalApiKey(ctx, serviceAccount.ID, types.ApiKey{Name: "persistent"})
	require.ErrorIs(t, err, common.ErrForbidden)

	rawLegacyKey, err := service.generateApiKey()
	require.NoError(t, err)
	legacyKey, err := service.createAPIKeyWithRawKey(ctx, db.DB, &serviceAccount.ID, rawLegacyKey, types.ApiKey{Name: "pre-existing"}, nil, nil, ApiKeyKindPersonal)
	require.NoError(t, err)
	_, _, err = service.ValidateApiKeyWithID(ctx, legacyKey.Key)
	require.ErrorIs(t, err, ErrApiKeyInvalid)
}

func TestReconcileDefaultAdminAPIKeyNoOpWhenUnchanged(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	adminUser := createDefaultAdminUser(t, ctx, service, userService)

	rawKey := "arc_bootstrapstable1234567890"
	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", rawKey))
	first := listAPIKeysForUser(t, db, adminUser.ID)
	require.Len(t, first, 1)

	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", rawKey))
	second := listAPIKeysForUser(t, db, adminUser.ID)
	require.Len(t, second, 1)
	require.Equal(t, first[0].ID, second[0].ID)
}

func TestReconcileDefaultAdminAPIKeyReplacesManagedKeyOnRotation(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	adminUser := createDefaultAdminUser(t, ctx, service, userService)

	oldKey := "arc_bootstrapoldvalue1234567890"
	newKey := "arc_bootstrapnewvalue1234567890"
	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", oldKey))
	first := listAPIKeysForUser(t, db, adminUser.ID)
	require.Len(t, first, 1)

	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", newKey))
	second := listAPIKeysForUser(t, db, adminUser.ID)
	require.Len(t, second, 1)
	require.NotEqual(t, first[0].ID, second[0].ID)

	_, err := service.ValidateApiKey(ctx, oldKey)
	require.ErrorIs(t, err, ErrApiKeyInvalid)

	validatedUser, err := service.ValidateApiKey(ctx, newKey)
	require.NoError(t, err)
	require.Equal(t, adminUser.ID, validatedUser.ID)
}

func TestReconcileDefaultAdminAPIKeyRotationEvictsRacingCacheFill(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	adminUser := createDefaultAdminUser(t, ctx, service, userService)

	oldKey := "arc_bootstraprotateold1234567890"
	newKey := "arc_bootstraprotatenew1234567890"
	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", oldKey))
	oldRow := listAPIKeysForUser(t, db, adminUser.ID)[0]

	published := false
	require.NoError(t, db.Callback().Create().After("gorm:create").Register("simulate_racing_validation", func(*gorm.DB) {
		if published {
			return
		}
		published = true
		service.storeValidatedKey(service.cacheGen.Load(), service.hashRawAPIKey(oldKey), oldRow)
	}))

	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", newKey))
	require.True(t, published)

	_, err := service.ValidateApiKey(ctx, oldKey)
	require.ErrorIs(t, err, ErrApiKeyInvalid)

	validatedUser, err := service.ValidateApiKey(ctx, newKey)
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

func TestReconcileDefaultAdminAPIKeyDeletesDuplicateManagedKeys(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	adminUser := createDefaultAdminUser(t, ctx, service, userService)

	rawKey := "arc_bootstrapduplicate1234567890"
	first, err := service.CreateDefaultAdminAPIKey(ctx, adminUser.ID, rawKey)
	require.NoError(t, err)
	_, err = service.CreateDefaultAdminAPIKey(ctx, adminUser.ID, rawKey)
	require.NoError(t, err)

	require.NoError(t, service.ReconcileDefaultAdminAPIKey(ctx, "arcane", rawKey))

	apiKeys := listAPIKeysForUser(t, db, adminUser.ID)
	require.Len(t, apiKeys, 1)
	require.Equal(t, first.ID, apiKeys[0].ID)
}

func TestReconcileDefaultAdminAPIKeySkipsWhenDefaultAdminMissing(t *testing.T) {
	ctx := t.Context()
	service, db, _ := setupAPIKeyService(t)

	err := service.ReconcileDefaultAdminAPIKey(ctx, "arcane", "arc_bootstrapmissing1234567890")
	require.NoError(t, err)

	var count int64
	err = db.WithContext(ctx).Model(&ApiKey{}).Count(&count).Error
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestReconcileDefaultAdminAPIKeyRejectsInvalidKey(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	adminUser := createDefaultAdminUser(t, ctx, service, userService)

	err := service.ReconcileDefaultAdminAPIKey(ctx, "arcane", "invalid-key")
	require.ErrorIs(t, err, ErrApiKeyInvalid)
	require.Empty(t, listAPIKeysForUser(t, db, adminUser.ID))
}

func TestValidateAPIKeyUpdatesLastUsedAt(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-validate")
	grantAPIKeyTestAdmin(t, ctx, service, localUser.ID)

	created, err := service.CreateApiKey(ctx, localUser.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "validate-key",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)
	require.Nil(t, fetchAPIKey(t, db, created.ID).LastUsedAt)

	validatedUser, err := service.ValidateApiKey(ctx, created.Key)
	require.NoError(t, err)
	require.Equal(t, localUser.ID, validatedUser.ID)

	apiKey := fetchAPIKey(t, db, created.ID)
	require.NotNil(t, apiKey.LastUsedAt)
}

func TestAPIKeyHashingUsesSHA256AndUpgradesLegacyArgon2(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-hash-upgrade")
	grantAPIKeyTestAdmin(t, ctx, service, localUser.ID)

	created, err := service.CreateApiKey(ctx, localUser.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "sha-key",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(fetchAPIKey(t, db, created.ID).KeyHash, apiKeySHA256HashPrefix))

	legacyHash, err := userService.HashPassword(ctx, created.Key)
	require.NoError(t, err)
	require.NoError(t, db.Model(&ApiKey{}).Where("id = ?", created.ID).Update("key_hash", legacyHash).Error)

	validatedUser, err := service.ValidateApiKey(ctx, created.Key)
	require.NoError(t, err)
	require.Equal(t, localUser.ID, validatedUser.ID)
	require.Equal(t, apiKeySHA256HashPrefix+kit.SHA256Hex(created.Key), fetchAPIKey(t, db, created.ID).KeyHash)

	static, err := service.CreateDefaultAdminAPIKey(ctx, localUser.ID, "arc_staticoperatorkey1234567890")
	require.NoError(t, err)
	_, err = service.ValidateApiKey(ctx, static.Key)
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

	_, err = service.ValidateApiKey(ctx, created.Key)
	require.NoError(t, err)

	// Corrupt the stored hash: a second validation can only succeed by hitting
	// the validated-key cache and skipping the Argon2id check.
	require.NoError(t, db.Model(&ApiKey{}).Where("id = ?", created.ID).Update("key_hash", "corrupted").Error)

	validatedUser, err := service.ValidateApiKey(ctx, created.Key)
	require.NoError(t, err)
	require.Equal(t, localUser.ID, validatedUser.ID)

	// Revocation must reject immediately despite the cache.
	require.NoError(t, service.DeleteApiKey(ctx, created.ID))
	_, err = service.ValidateApiKey(ctx, created.Key)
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

	_, err = service.ValidateApiKey(ctx, created.Key)
	require.ErrorIs(t, err, ErrApiKeyInvalid)
}

func TestValidateAPIKeyDebouncesLastUsedWrites(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-debounce")
	grantAPIKeyTestAdmin(t, ctx, service, localUser.ID)

	created, err := service.CreateApiKey(ctx, localUser.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "debounce-key",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)

	_, err = service.ValidateApiKey(ctx, created.Key)
	require.NoError(t, err)
	require.NotNil(t, fetchAPIKey(t, db, created.ID).LastUsedAt)

	// Clear the column directly; a validation inside the debounce window must
	// not issue another write.
	require.NoError(t, db.Model(&ApiKey{}).Where("id = ?", created.ID).Update("last_used_at", nil).Error)

	_, err = service.ValidateApiKey(ctx, created.Key)
	require.NoError(t, err)
	require.Nil(t, fetchAPIKey(t, db, created.ID).LastUsedAt)
}

func TestValidateAPIKeyDebounceReleasedOnWriteFailure(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-debounce-retry")
	grantAPIKeyTestAdmin(t, ctx, service, localUser.ID)

	created, err := service.CreateApiKey(ctx, localUser.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "debounce-retry-key",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	service.markApiKeyUsedDebounced(canceledCtx, created.ID)
	require.Nil(t, fetchAPIKey(t, db, created.ID).LastUsedAt)

	// The failed write must not leave the key debounced: the next use inside
	// the window must retry and persist.
	service.markApiKeyUsedDebounced(ctx, created.ID)
	require.NotNil(t, fetchAPIKey(t, db, created.ID).LastUsedAt)
}

func TestValidateAPIKeyLastUsedUpdateIsRequestScoped(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-request-scoped")
	grantAPIKeyTestAdmin(t, ctx, service, localUser.ID)

	created, err := service.CreateApiKey(ctx, localUser.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "request-scoped-key",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)

	updateStarted := make(chan struct{})
	releaseUpdate := make(chan struct{})
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("block_api_key_last_used_update", func(*gorm.DB) {
		close(updateStarted)
		<-releaseUpdate
	}))

	validationDone := make(chan error, 1)
	go func() {
		_, validateApiKeyErr := service.ValidateApiKey(ctx, created.Key)
		validationDone <- validateApiKeyErr
	}()

	select {
	case <-updateStarted:
	case <-time.After(time.Second):
		close(releaseUpdate)
		require.FailNow(t, "last-used update did not start")
	}

	select {
	case operationErr := <-validationDone:
		close(releaseUpdate)
		require.NoError(t, operationErr)
		require.FailNow(t, "validation returned before its last-used update completed")
	case <-time.After(50 * time.Millisecond):
	}

	close(releaseUpdate)
	require.NoError(t, <-validationDone)
}

func TestMarkAPIKeyUsedHonorsRequestCancellation(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-canceled-usage")
	grantAPIKeyTestAdmin(t, ctx, service, localUser.ID)

	created, err := service.CreateApiKey(ctx, localUser.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "canceled-usage-key",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	err = service.markApiKeyUsed(canceledCtx, created.ID)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, fetchAPIKey(t, db, created.ID).LastUsedAt)
}

func TestMarkAPIKeyUsedReturnsDatabaseErrors(t *testing.T) {
	ctx := t.Context()
	service, db, userService := setupAPIKeyService(t)
	localUser := createTestAPIKeyUser(t, ctx, userService, "user-usage-error")
	grantAPIKeyTestAdmin(t, ctx, service, localUser.ID)

	created, err := service.CreateApiKey(ctx, localUser.ID, authz.SudoPermissionSet(), types.ApiKey{
		Name:        "usage-error-key",
		Permissions: []types.ApiKeyPermissionGrant{{Permission: authz.PermContainersList}},
	})
	require.NoError(t, err)

	sqlDB, err := db.DB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	err = service.markApiKeyUsed(ctx, created.ID)
	require.Error(t, err)
	require.ErrorContains(t, err, "failed to update API key last-used timestamp")
}

func TestGetEnvironmentByAPIKeyUpdatesLastUsedAt(t *testing.T) {
	ctx := t.Context()
	service, db, _ := setupAPIKeyService(t)

	created, err := service.CreateEnvironmentApiKey(ctx, "env-123")
	require.NoError(t, err)
	require.Nil(t, fetchAPIKey(t, db, created.ID).LastUsedAt)

	environmentID, err := service.GetEnvironmentByApiKey(ctx, created.Key)
	require.NoError(t, err)
	require.NotNil(t, environmentID)
	require.Equal(t, "env-123", *environmentID)

	apiKey := fetchAPIKey(t, db, created.ID)
	require.NotNil(t, apiKey.LastUsedAt)
}

func TestApiKeyProtectedWhileEnvironmentReferenced(t *testing.T) {
	ctx := t.Context()
	service, db, _ := setupAPIKeyService(t)

	created, err := service.CreateEnvironmentApiKey(ctx, "env-referenced")
	require.NoError(t, err)

	env := &testEnvironmentRow{
		ID:       "env-referenced",
		Name:     "referenced",
		ApiUrl:   "http://localhost:2375",
		ApiKeyID: &created.ID,
	}
	require.NoError(t, db.WithContext(ctx).Create(env).Error)

	require.ErrorIs(t, service.DeleteApiKey(ctx, created.ID), ErrApiKeyProtected)
	_, err = service.UpdateApiKey(ctx, authz.SudoPermissionSet(), created.ID, ApiKeyUpdate{
		Request:   types.ApiKey{Name: "renamed"},
		Submitted: map[string]bool{"name": true},
	})
	require.ErrorIs(t, err, ErrApiKeyProtected)

	// Legacy pre-046 bootstrap rows carry an owner; the reference alone must
	// still protect them.
	legacyUserID := "legacy-owner"
	legacy := &ApiKey{
		ID:            "legacy-key",
		Name:          "Environment Bootstrap Key - legacy",
		KeyHash:       "hash",
		KeyPrefix:     "arc_lgcy",
		Kind:          ApiKeyKindScoped,
		UserID:        &legacyUserID,
		EnvironmentID: new("env-referenced"),
	}
	require.NoError(t, db.WithContext(ctx).Create(legacy).Error)
	require.NoError(t, db.WithContext(ctx).Model(&testEnvironmentRow{}).
		Where("id = ?", env.ID).Update("api_key_id", legacy.ID).Error)
	require.ErrorIs(t, service.DeleteApiKey(ctx, legacy.ID), ErrApiKeyProtected)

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

	_, err = service.ValidateApiKey(ctx, invalidateAPIKey(created.Key))
	require.ErrorIs(t, err, ErrApiKeyInvalid)

	apiKey := fetchAPIKey(t, db, created.ID)
	require.Nil(t, apiKey.LastUsedAt)
}

func TestValidateAPIKeyRejectsShortPrefixedInput(t *testing.T) {
	ctx := t.Context()
	service, _, _ := setupAPIKeyService(t)

	_, err := service.ValidateApiKey(ctx, "arc_123")
	require.ErrorIs(t, err, ErrApiKeyInvalid)
}

func TestGetEnvironmentByAPIKeyExpiredDoesNotUpdateLastUsedAt(t *testing.T) {
	ctx := t.Context()
	service, db, _ := setupAPIKeyService(t)

	created, err := service.CreateEnvironmentApiKey(ctx, "env-expired")
	require.NoError(t, err)

	expiredAt := time.Now().Add(-time.Minute)
	err = db.WithContext(ctx).Model(&ApiKey{}).Where("id = ?", created.ID).Update("expires_at", expiredAt).Error
	require.NoError(t, err)

	_, err = service.GetEnvironmentByApiKey(ctx, created.Key)
	require.ErrorIs(t, err, ErrApiKeyExpired)

	apiKey := fetchAPIKey(t, db, created.ID)
	require.Nil(t, apiKey.LastUsedAt)
}

func TestCreateEnvironmentApiKeySeedsAllPermissionsScopedToEnv(t *testing.T) {
	ctx := t.Context()
	db := setupAPIKeyServiceTestDB(t)
	require.NoError(t, db.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_akp_uniq ON api_key_permissions(api_key_id, permission, COALESCE(environment_id, ''))").Error)

	roleSvc := roleInternal.NewRoleService(db)
	require.NoError(t, roleSvc.EnsureBuiltInRoles(ctx))
	userSvc := userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RoleService:          roleSvc,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	})
	service := NewApiKeyService(db, userSvc, roleSvc)
	admin := createTestAPIKeyUser(t, ctx, userSvc, "admin-env-bootstrap", "admin-env-bootstrap")
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, admin.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleAdmin, EnvironmentID: nil},
	}))

	envID := "env-bootstrap-test"
	created, err := service.CreateEnvironmentApiKey(ctx, envID)
	require.NoError(t, err)

	var grants []roleInternal.ApiKeyPermission
	require.NoError(t, db.WithContext(ctx).Where("api_key_id = ?", created.ID).Find(&grants).Error)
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
	require.NoError(t, db.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_akp_uniq ON api_key_permissions(api_key_id, permission, COALESCE(environment_id, ''))").Error)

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
	require.NoError(t, db.WithContext(ctx).Create(&ApiKey{
		Name:          "Environment Bootstrap Key - broken",
		KeyHash:       "hash",
		KeyPrefix:     "arc_brkn",
		EnvironmentID: &envID,
	}).Error)

	// A user-owned key with a single deliberate grant must NOT be rehydrated
	// from the owner's effective permissions by the backfill.
	owner := createTestAPIKeyUser(t, ctx, userSvc, "backfill-scoped-owner")
	scopedKey := ApiKey{
		Name:      "Custom scoped key",
		KeyHash:   "scoped-hash",
		KeyPrefix: "arc_scpd",
		Kind:      ApiKeyKindScoped,
		UserID:    &owner.ID,
	}
	require.NoError(t, db.WithContext(ctx).Create(&scopedKey).Error)
	require.NoError(t, db.WithContext(ctx).Create(&roleInternal.ApiKeyPermission{
		ApiKeyID:   scopedKey.ID,
		Permission: authz.PermTemplatesRead,
	}).Error)

	require.NoError(t, service.BackfillApiKeyPermissions(ctx))

	var keys []ApiKey
	require.NoError(t, db.WithContext(ctx).Where("environment_id = ?", envID).Find(&keys).Error)
	require.Len(t, keys, 1)
	var grants []roleInternal.ApiKeyPermission
	require.NoError(t, db.WithContext(ctx).Where("api_key_id = ? AND environment_id = ?", keys[0].ID, envID).Find(&grants).Error)
	require.Len(t, grants, len(authz.AllPermissions()))

	var scopedPerms []roleInternal.ApiKeyPermission
	require.NoError(t, db.WithContext(ctx).Where("api_key_id = ?", scopedKey.ID).Find(&scopedPerms).Error)
	require.Len(t, scopedPerms, 1)
	require.Equal(t, authz.PermTemplatesRead, scopedPerms[0].Permission)
}

func TestBackfillPermsForKeyDeduplicatesGlobalAndEnvironmentPermissions(t *testing.T) {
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

	admin := createTestAPIKeyUser(t, ctx, userSvc, "admin", "admin")
	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, admin.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleAdmin},
	}))
	owner := createTestAPIKeyUser(t, ctx, userSvc, "api-key-owner")
	envID := "env-1"
	now := time.Now()
	require.NoError(t, db.WithContext(ctx).Create(&testEnvironmentRow{
		ID: envID, CreatedAt: now, UpdatedAt: &now,
		Name:    "env-" + envID,
		ApiUrl:  "http://localhost:3552",
		Status:  "online",
		Enabled: true,
	}).Error)

	require.NoError(t, roleSvc.ReplaceUserAssignments(ctx, owner.ID, roleInternal.RoleAssignmentSourceManual, []roleInternal.UserRoleAssignment{
		{RoleID: authz.BuiltInRoleViewer, EnvironmentID: nil},
		{RoleID: authz.BuiltInRoleEditor, EnvironmentID: &envID},
	}))

	perms, err := service.backfillPermsForKey(ctx, db.WithContext(ctx), ApiKey{
		UserID:        &owner.ID,
		EnvironmentID: &envID,
	})
	require.NoError(t, err)
	require.Contains(t, perms, authz.PermContainersList)
	count := 0
	for _, p := range perms {
		if p == authz.PermContainersList {
			count++
		}
	}
	require.Equal(t, 1, count)
}

func TestGetEnvironmentByAPIKeyRecentLastUsedAtDoesNotRewriteImmediately(t *testing.T) {
	ctx := t.Context()
	service, db, _ := setupAPIKeyService(t)

	created, err := service.CreateEnvironmentApiKey(ctx, "env-456")
	require.NoError(t, err)

	recent := time.Now().Add(-time.Minute)
	err = db.WithContext(ctx).Model(&ApiKey{}).Where("id = ?", created.ID).Update("last_used_at", recent).Error
	require.NoError(t, err)

	before := fetchAPIKey(t, db, created.ID)
	require.NotNil(t, before.LastUsedAt)

	environmentID, err := service.GetEnvironmentByApiKey(ctx, created.Key)
	require.NoError(t, err)
	require.NotNil(t, environmentID)
	require.Equal(t, "env-456", *environmentID)

	after := fetchAPIKey(t, db, created.ID)
	require.NotNil(t, after.LastUsedAt)
	require.Equal(t, before.LastUsedAt.UTC().Unix(), after.LastUsedAt.UTC().Unix())
}

func (testEnvironmentRow) TableName() string { return "environments" }

func TestApiKeyGrantsExpandToRequiredPermissionsInTheirScope(t *testing.T) {
	ctx := t.Context()
	service, _, userService := setupAPIKeyService(t)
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

func TestListApiKeysFiltersByExpiryWindow(t *testing.T) {
	db := setupAPIKeyServiceTestDB(t)
	service := NewApiKeyService(db, userInternal.NewUserService(userInternal.UserServiceParams{
		DB:                   db,
		RevokeSessionsExcept: sessionInternal.RevokeAllUserSessionsExceptInDB,
	}), roleInternal.NewRoleService(db))

	now := time.Now()
	apiKeys := []ApiKey{
		{
			ID:        "never",
			Name:      "never",
			KeyHash:   "hash",
			KeyPrefix: "arc_0001",
			Kind:      ApiKeyKindScoped,
		},
		{
			ID:        "expired",
			Name:      "expired",
			KeyHash:   "hash",
			KeyPrefix: "arc_0002",
			Kind:      ApiKeyKindScoped,
			ExpiresAt: new(now.Add(-time.Hour)),
		},
		{
			ID:        "soon",
			Name:      "soon",
			KeyHash:   "hash",
			KeyPrefix: "arc_0003",
			Kind:      ApiKeyKindScoped,
			ExpiresAt: new(now.AddDate(0, 0, 3)),
		},
		{
			ID:        "later",
			Name:      "later",
			KeyHash:   "hash",
			KeyPrefix: "arc_0004",
			Kind:      ApiKeyKindScoped,
			ExpiresAt: new(now.AddDate(0, 0, 30)),
		},
	}
	require.NoError(t, db.Create(&apiKeys).Error)

	listIDs := func(filters map[string]string) []string {
		result, _, err := service.ListApiKeys(t.Context(), pagination.QueryParams{
			Filters: filters,
			Params:  pagination.Params{Limit: -1},
		})
		require.NoError(t, err)
		ids := make([]string, len(result))
		for i, apiKey := range result {
			ids[i] = apiKey.ID
		}
		return ids
	}

	require.ElementsMatch(t, []string{"expired", "soon"}, listIDs(map[string]string{"expiresWithinDays": "14"}))
	require.ElementsMatch(t, []string{"never", "expired", "soon", "later"}, listIDs(map[string]string{"expiresWithinDays": "0"}))
	require.ElementsMatch(t, []string{"never", "expired", "soon", "later"}, listIDs(nil))
}
