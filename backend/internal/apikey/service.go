package apikey

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"gorm.io/gorm"

	kit "kit.getarcane.app"
	"kit.getarcane.app/cache"
	"kit.getarcane.app/normalization"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	ApiKeyService struct {
		db                *database.DB
		userService       *userInternal.UserService
		roleService       *roleInternal.RoleService
		argon2Params      *userInternal.Argon2Params
		validatedKeyCache *cache.Cache[string, ApiKey]
		rejectedKeyCache  *cache.Cache[string, struct{}]
		lastUsedWrites    map[string]time.Time
		argon2Match       atomic.Pointer[string]
		cacheKeyPepper    []byte
		cacheGen          atomic.Uint64
		cacheFillMu       sync.Mutex
		lastUsedMu        sync.Mutex
	}

	ApiKeyUpdate struct {
		Submitted map[string]bool
		Request   types.ApiKey
	}

	ManagedApiKey struct {
		ManagedBy   string
		Name        string
		Permissions []string
	}
)

const (
	apiKeyPrefix              = "arc_"
	apiKeyLength              = 32
	apiKeyPrefixLen           = 8
	apiKeyLastUsedWriteWindow = 5 * time.Minute
	apiKeySHA256HashPrefix    = "sha256$"
	managedByAdminBootstrap   = "admin_account_default_api_key"
	defaultAdminAPIKeyName    = "Static Admin API Key"
)

var (
	ErrApiKeyNotFound             = errors.New("API key not found")
	ErrApiKeyExpired              = errors.New("API key has expired")
	ErrApiKeyInvalid              = errors.New("invalid API key")
	ErrApiKeyProtected            = errors.New("API key is protected")
	ErrApiKeyPermissionEscalation = common.Classify(common.ErrForbidden, errors.New("cannot grant a permission you do not have"))
	ErrApiKeyPersonalNoGrants     = errors.New("personal API keys inherit the owner's permissions and cannot carry grants")

	defaultAdminAPIKeyDescription = new("Environment-managed static API key for the built-in admin account")
)

func NewApiKeyService(db *database.DB, userService *userInternal.UserService, roleService *roleInternal.RoleService) *ApiKeyService {
	pepper := make([]byte, 32)
	if _, err := rand.Read(pepper); err != nil {
		panic(fmt.Errorf("failed to generate API key cache pepper: %w", err))
	}
	return &ApiKeyService{
		cacheKeyPepper: pepper,
		db:             db,
		userService:    userService,
		roleService:    roleService,
		argon2Params:   userInternal.DefaultArgon2Params(),
		validatedKeyCache: &cache.Cache[string, ApiKey]{
			Capacity:        4096,
			TTL:             15 * time.Second,
			JanitorInterval: 15 * time.Second,
		},
		rejectedKeyCache: &cache.Cache[string, struct{}]{
			Capacity:        4096,
			TTL:             30 * time.Second,
			JanitorInterval: 30 * time.Second,
		},
		lastUsedWrites: make(map[string]time.Time),
	}
}

func (s *ApiKeyService) BackfillApiKeyPermissions(ctx context.Context) error {
	var keys []ApiKey
	if err := s.db.WithContext(ctx).Where("user_id IS NULL OR managed_by IS NOT NULL").Find(&keys).Error; err != nil {
		return fmt.Errorf("failed to list bootstrap api keys for backfill: %w", err)
	}
	if len(keys) == 0 {
		return nil
	}

	return s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		keyIDs := make([]string, 0, len(keys))
		for _, key := range keys {
			keyIDs = append(keyIDs, key.ID)
		}
		var grantedKeyIDs []string
		if err := tx.Model(&database.ApiKeyPermission{}).Where("api_key_id IN ?", keyIDs).Distinct().Pluck("api_key_id", &grantedKeyIDs).Error; err != nil {
			return fmt.Errorf("failed to count permissions for bootstrap api keys: %w", err)
		}
		for _, key := range keys {
			if slices.Contains(grantedKeyIDs, key.ID) {
				continue
			}
			perms, err := s.backfillPermsForKey(ctx, tx, key)
			if err != nil {
				return err
			}
			for _, p := range perms {
				if createKeyPermissionErr := tx.Create(&database.ApiKeyPermission{
					ID:            uuid.New().String(),
					ApiKeyID:      key.ID,
					Permission:    p,
					EnvironmentID: key.EnvironmentID,
				}).Error; createKeyPermissionErr != nil {
					return fmt.Errorf("failed to seed api key permission: %w", createKeyPermissionErr)
				}
			}
			slog.InfoContext(ctx, "Backfilled missing permissions for bootstrap api key", "apiKeyId", key.ID, "permCount", len(perms), "envId", key.EnvironmentID)
		}
		return nil
	})
}

func (s *ApiKeyService) backfillPermsForKey(ctx context.Context, tx *gorm.DB, key ApiKey) ([]string, error) {
	if key.UserID == nil {
		return authz.AllPermissions(), nil
	}
	var owner userInternal.User
	if err := tx.WithContext(ctx).Where("id = ?", *key.UserID).First(&owner).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to load api key owner: %w", err)
	}
	sets, err := roleInternal.ResolvePermissionsForUsersInDB(ctx, database.New(tx.Statement.ConnPool), []string{owner.ID})
	if err != nil {
		return nil, err
	}
	ps := sets[owner.ID]
	seen := make(map[string]struct{}, len(ps.Global))
	for p := range ps.Global {
		seen[p] = struct{}{}
	}
	if key.EnvironmentID != nil {
		if env, ok := ps.PerEnv[*key.EnvironmentID]; ok {
			for p := range env {
				seen[p] = struct{}{}
			}
		}
	}
	out := slices.Collect(maps.Keys(seen))
	return out, nil
}

func (s *ApiKeyService) generateApiKey() (string, error) {
	bytes := make([]byte, apiKeyLength)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("failed to generate API key: %w", err)
	}
	return apiKeyPrefix + hex.EncodeToString(bytes), nil
}

func parseAPIKeyPrefix(rawKey string) (string, error) {
	rawKey = strings.TrimSpace(rawKey)
	if !strings.HasPrefix(rawKey, apiKeyPrefix) {
		return "", ErrApiKeyInvalid
	}

	prefixLen := len(apiKeyPrefix) + apiKeyPrefixLen
	if len(rawKey) < prefixLen {
		return "", ErrApiKeyInvalid
	}

	return rawKey[:prefixLen], nil
}

func (s *ApiKeyService) markApiKeyUsed(ctx context.Context, keyID string) error {
	now := time.Now()
	cutoff := now.Add(-apiKeyLastUsedWriteWindow)
	if err := s.db.WithContext(ctx).
		Model(&ApiKey{}).
		Where("id = ? AND (last_used_at IS NULL OR last_used_at < ?)", keyID, cutoff).
		Update("last_used_at", now).Error; err != nil {
		return fmt.Errorf("failed to update API key last-used timestamp: %w", err)
	}
	return nil
}

func (s *ApiKeyService) markApiKeyUsedDebounced(ctx context.Context, keyID string) {
	now := time.Now()
	s.lastUsedMu.Lock()
	if last, ok := s.lastUsedWrites[keyID]; ok && now.Sub(last) < apiKeyLastUsedWriteWindow {
		s.lastUsedMu.Unlock()
		return
	}
	s.lastUsedWrites[keyID] = now
	s.lastUsedMu.Unlock()

	if err := s.markApiKeyUsed(ctx, keyID); err != nil {
		slog.WarnContext(ctx, "failed to persist API key usage", "apiKeyId", keyID, "error", err)
		s.lastUsedMu.Lock()
		if last, ok := s.lastUsedWrites[keyID]; ok && last.Equal(now) {
			delete(s.lastUsedWrites, keyID)
		}
		s.lastUsedMu.Unlock()
	}
}

func (s *ApiKeyService) hashAPIKey(ctx context.Context, rawKey string, operatorChosen bool) (string, error) {
	if operatorChosen {
		return s.userService.HashPassword(ctx, rawKey)
	}
	return apiKeySHA256HashPrefix + kit.SHA256Hex(rawKey), nil
}

func (s *ApiKeyService) apiKeyMatches(ctx context.Context, keyHash, rawKey string) bool {
	if digest, ok := strings.CutPrefix(keyHash, apiKeySHA256HashPrefix); ok {
		return subtle.ConstantTimeCompare([]byte(digest), []byte(kit.SHA256Hex(rawKey))) == 1
	}
	match := s.hashRawAPIKey(rawKey) + keyHash
	if kit.FromPtr(s.argon2Match.Load()) == match {
		return true
	}
	if s.userService.ValidatePassword(ctx, keyHash, rawKey) != nil {
		return false
	}
	s.argon2Match.Store(&match)
	return true
}

func (s *ApiKeyService) upgradeAPIKeyHash(ctx context.Context, apiKey ApiKey, rawKey string) {
	if strings.HasPrefix(apiKey.KeyHash, apiKeySHA256HashPrefix) || kit.FromPtr(apiKey.ManagedBy) == managedByAdminBootstrap {
		return
	}
	if err := s.db.WithContext(ctx).
		Model(&ApiKey{}).
		Where("id = ? AND key_hash = ?", apiKey.ID, apiKey.KeyHash).
		UpdateColumn("key_hash", apiKeySHA256HashPrefix+kit.SHA256Hex(rawKey)).Error; err != nil {
		slog.WarnContext(ctx, "Failed to upgrade API key hash", "apiKeyId", apiKey.ID, "error", err)
	}
}

func (s *ApiKeyService) hashRawAPIKey(rawKey string) string {
	mac := hmac.New(sha256.New, s.cacheKeyPepper)
	mac.Write([]byte(rawKey))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *ApiKeyService) invalidateValidatedKeys(ids ...string) {
	if len(ids) == 0 {
		return
	}
	idSet := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		idSet[id] = struct{}{}
	}

	s.cacheFillMu.Lock()
	s.cacheGen.Add(1)
	var cacheKeys []string
	s.validatedKeyCache.Range(func(key string, entry ApiKey) bool {
		if _, ok := idSet[entry.ID]; ok {
			cacheKeys = append(cacheKeys, key)
		}
		return true
	})
	s.validatedKeyCache.Delete(cacheKeys...)
	s.cacheFillMu.Unlock()

	s.lastUsedMu.Lock()
	for id := range idSet {
		delete(s.lastUsedWrites, id)
	}
	s.lastUsedMu.Unlock()
}

func (s *ApiKeyService) CreateApiKey(ctx context.Context, userID string, callerPerms *authz.PermissionSet, req types.ApiKey) (*types.ApiKeyCreatedDto, error) {
	if err := normalization.Normalize(&req); err != nil {
		return nil, common.Classify(common.ErrValidation, err)
	}
	if len(req.Permissions) == 0 {
		return nil, common.Classify(common.ErrValidation, errors.New("at least one permission is required"))
	}
	grants := expandApiKeyGrants(req.Permissions)
	if err := validateGrantsAgainstPermissionSet(callerPerms, grants); err != nil {
		return nil, err
	}
	if err := s.validateGrantsAgainstOwner(ctx, userID, grants); err != nil {
		return nil, err
	}
	rawKey, err := s.generateApiKey()
	if err != nil {
		return nil, err
	}

	var created *types.ApiKeyCreatedDto
	if createTxErr := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var createErr error
		if created, createErr = s.createAPIKeyWithRawKey(ctx, tx, &userID, rawKey, req, nil, nil, ApiKeyKindScoped); createErr != nil {
			return createErr
		}
		rows := toApiKeyPermissionRows(created.ID, grants)
		if setApiKeyPermissionsErr := s.roleService.SetApiKeyPermissionsInDB(ctx, database.New(tx.Statement.ConnPool), created.ID, rows); setApiKeyPermissionsErr != nil {
			return fmt.Errorf("failed to persist api key permissions: %w", setApiKeyPermissionsErr)
		}
		return nil
	}); createTxErr != nil {
		return nil, createTxErr
	}
	created.Permissions = s.loadKeyGrants(ctx, created.ID)
	return created, nil
}

func (s *ApiKeyService) validateGrantsAgainstOwner(ctx context.Context, ownerID string, grants []types.ApiKeyPermissionGrant) error {
	if len(grants) == 0 {
		return nil
	}
	localUser, err := s.userService.GetUserByID(ctx, ownerID)
	if err != nil {
		return fmt.Errorf("load owner for permission validation: %w", err)
	}
	ps, err := s.roleService.ResolvePermissions(ctx, localUser.ID)
	if err != nil {
		return fmt.Errorf("resolve owner permissions: %w", err)
	}
	if validateGrantsAgainstPermissionSetErr := validateGrantsAgainstPermissionSet(ps, grants); validateGrantsAgainstPermissionSetErr != nil {
		return fmt.Errorf("owner's roles do not allow this grant: %w", validateGrantsAgainstPermissionSetErr)
	}
	return nil
}

func validateGrantsAgainstPermissionSet(callerPerms *authz.PermissionSet, grants []types.ApiKeyPermissionGrant) error {
	for _, g := range grants {
		envID := kit.FromPtr(g.EnvironmentID)
		if !callerPerms.Allows(g.Permission, envID) {
			return fmt.Errorf("%s (env=%q): %w", g.Permission, envID, ErrApiKeyPermissionEscalation)
		}
	}
	return nil
}

func expandApiKeyGrants(grants []types.ApiKeyPermissionGrant) []types.ApiKeyPermissionGrant {
	environments := make(map[string]*string)
	permissions := make(map[string][]string)
	var order []string
	for _, grant := range grants {
		environmentID := kit.FromPtr(grant.EnvironmentID)
		if _, seen := environments[environmentID]; !seen {
			environments[environmentID] = grant.EnvironmentID
			order = append(order, environmentID)
		}
		permissions[environmentID] = append(permissions[environmentID], grant.Permission)
	}
	out := make([]types.ApiKeyPermissionGrant, 0, len(grants))
	for _, environmentID := range order {
		for _, permission := range authz.ExpandPermissions(permissions[environmentID]) {
			out = append(out, types.ApiKeyPermissionGrant{
				EnvironmentID: environments[environmentID],
				Permission:    permission,
			})
		}
	}
	return out
}

func toApiKeyPermissionRows(apiKeyID string, grants []types.ApiKeyPermissionGrant) []database.ApiKeyPermission {
	out := make([]database.ApiKeyPermission, len(grants))
	for i, g := range grants {
		out[i] = database.ApiKeyPermission{
			ApiKeyID:      apiKeyID,
			Permission:    g.Permission,
			EnvironmentID: g.EnvironmentID,
		}
	}
	return out
}

func (s *ApiKeyService) CreatePersonalApiKey(ctx context.Context, userID string, req types.ApiKey) (*types.ApiKeyCreatedDto, error) {
	if err := normalization.Normalize(&req); err != nil {
		return nil, common.Classify(common.ErrValidation, err)
	}
	localUser, err := s.userService.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if localUser.IsServiceAccount {
		return nil, common.Classify(common.ErrForbidden, errors.New("service accounts cannot create personal API keys"))
	}
	rawKey, err := s.generateApiKey()
	if err != nil {
		return nil, err
	}

	return s.createAPIKeyWithRawKey(ctx, s.db.DB, &userID, rawKey, req, nil, nil, ApiKeyKindPersonal)
}

func (s *ApiKeyService) createAPIKeyWithRawKey(
	ctx context.Context,
	db *gorm.DB,
	userID *string,
	rawKey string,
	req types.ApiKey,
	managedBy *string,
	environmentID *string,
	kind string,
) (*types.ApiKeyCreatedDto, error) {
	if req.Name == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("API key name is required"))
	}
	rawKey = strings.TrimSpace(rawKey)
	keyPrefix, err := parseAPIKeyPrefix(rawKey)
	if err != nil {
		return nil, err
	}

	keyHash, err := s.hashAPIKey(ctx, rawKey, kit.FromPtr(managedBy) == managedByAdminBootstrap)
	if err != nil {
		return nil, fmt.Errorf("failed to hash API key: %w", err)
	}

	ak := &ApiKey{
		Name:          req.Name,
		Description:   req.Description,
		KeyHash:       keyHash,
		KeyPrefix:     keyPrefix,
		ManagedBy:     managedBy,
		Kind:          kind,
		UserID:        userID,
		EnvironmentID: environmentID,
		ExpiresAt:     req.ExpiresAt,
	}
	if createAPIKeyErr := db.WithContext(ctx).Create(ak).Error; createAPIKeyErr != nil {
		return nil, fmt.Errorf("failed to create API key: %w", createAPIKeyErr)
	}
	s.rejectedKeyCache.Delete(s.hashRawAPIKey(rawKey))
	// A just-minted environment key is about to be linked as the
	// environment's pairing key, so present it as bootstrap already.
	return &types.ApiKeyCreatedDto{
		ApiKey: toAPIKeyDTO(ak, environmentID != nil, nil),
		Key:    rawKey,
	}, nil
}

func (s *ApiKeyService) isEnvironmentReferencedApiKey(ctx context.Context, keyID string) (bool, error) {
	var count int64
	if err := s.db.WithContext(ctx).Table("environments").
		Where("api_key_id = ?", keyID).Count(&count).Error; err != nil {
		return false, fmt.Errorf("failed to check environment references for API key: %w", err)
	}
	return count > 0, nil
}

func (s *ApiKeyService) environmentReferencedApiKeyIDs(ctx context.Context) (map[string]struct{}, error) {
	var ids []string
	if err := s.db.WithContext(ctx).Table("environments").
		Where("api_key_id IS NOT NULL").Pluck("api_key_id", &ids).Error; err != nil {
		return nil, fmt.Errorf("failed to list environment-referenced API key ids: %w", err)
	}
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	return set, nil
}

func toAPIKeyDTO(ak *ApiKey, isBootstrap bool, permissions []types.ApiKeyPermissionGrant) types.ApiKey {
	return types.ApiKey{
		ID:          ak.ID,
		Name:        ak.Name,
		Description: ak.Description,
		KeyPrefix:   ak.KeyPrefix,
		UserID:      ak.UserID,
		Kind:        ak.Kind,
		IsStatic:    kit.FromPtr(ak.ManagedBy) == managedByAdminBootstrap,
		IsBootstrap: isBootstrap,
		ExpiresAt:   ak.ExpiresAt,
		LastUsedAt:  ak.LastUsedAt,
		CreatedAt:   ak.CreatedAt,
		UpdatedAt:   ak.UpdatedAt,
		Permissions: permissions,
	}
}

func toAPIKeyDTOWithPermissions(ak *ApiKey, isBootstrap bool) types.ApiKey {
	permissions := make([]types.ApiKeyPermissionGrant, len(ak.PermissionGrants))
	for i, grant := range ak.PermissionGrants {
		permissions[i] = types.ApiKeyPermissionGrant{
			Permission:    grant.Permission,
			EnvironmentID: grant.EnvironmentID,
		}
	}
	return toAPIKeyDTO(ak, isBootstrap, permissions)
}

func (s *ApiKeyService) CreateDefaultAdminAPIKey(ctx context.Context, userID, rawKey string) (*types.ApiKeyCreatedDto, error) {
	return s.createAPIKeyWithRawKey(ctx, s.db.DB, &userID, rawKey, types.ApiKey{
		Name:        defaultAdminAPIKeyName,
		Description: defaultAdminAPIKeyDescription,
	}, new(managedByAdminBootstrap), nil, ApiKeyKindScoped)
}

func (s *ApiKeyService) getDefaultAdminUser(ctx context.Context, username string) (*userInternal.User, error) {
	adminUser, err := s.userService.GetUserByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, common.ErrUserNotFound) {
			slog.WarnContext(ctx, "Default admin user not found, skipping default admin API key reconciliation", "username", username)
			return nil, nil
		}
		return nil, fmt.Errorf("failed to load default admin user: %w", err)
	}

	// The username is mutable and not proof of provenance — never mint the
	// managed full-permission key onto an account that isn't a global admin.
	perms, resolvePermissionsErr := s.roleService.ResolvePermissions(ctx, adminUser.ID)
	if resolvePermissionsErr != nil {
		return nil, fmt.Errorf("failed to resolve default admin permissions: %w", resolvePermissionsErr)
	}
	if !perms.IsGlobalAdmin() {
		slog.WarnContext(ctx, "User is not a global admin, skipping default admin API key reconciliation", "username", username)
		return nil, nil
	}

	return adminUser, nil
}

func (s *ApiKeyService) listManagedAPIKeys(tx *gorm.DB, userID string) ([]ApiKey, error) {
	var managedKeys []ApiKey
	if err := tx.Where("user_id = ? AND managed_by = ?", userID, managedByAdminBootstrap).
		Order("created_at asc, id asc").
		Find(&managedKeys).Error; err != nil {
		return nil, fmt.Errorf("failed to load managed API keys: %w", err)
	}
	return managedKeys, nil
}

func (s *ApiKeyService) deleteManagedAPIKeysByIDs(tx *gorm.DB, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if err := tx.Delete(&ApiKey{}, "id IN ?", ids).Error; err != nil {
		return fmt.Errorf("failed to delete managed API keys: %w", err)
	}
	return nil
}

func (s *ApiKeyService) findMatchingManagedAPIKey(ctx context.Context, rawKey string, managedKeys []ApiKey) (int, error) {
	for i, managedKey := range managedKeys {
		if s.apiKeyMatches(ctx, managedKey.KeyHash, rawKey) {
			return i, nil
		}
		if ctx.Err() != nil {
			return -1, ctx.Err()
		}
	}
	return -1, nil
}

func managedAPIKeyDeleteIDs(managedKeys []ApiKey, keepIndex int) []string {
	deleteIDs := make([]string, 0, len(managedKeys))
	for i, managedKey := range managedKeys {
		if i == keepIndex {
			continue
		}
		deleteIDs = append(deleteIDs, managedKey.ID)
	}
	return deleteIDs
}

func (s *ApiKeyService) updateMatchingManagedAPIKey(tx *gorm.DB, apiKeyID string) error {
	if err := tx.Model(&ApiKey{}).
		Where("id = ?", apiKeyID).
		Updates(map[string]any{
			"name":        defaultAdminAPIKeyName,
			"description": defaultAdminAPIKeyDescription,
			"managed_by":  managedByAdminBootstrap,
		}).Error; err != nil {
		return fmt.Errorf("failed to update managed API key metadata: %w", err)
	}
	return nil
}

func (s *ApiKeyService) createManagedDefaultAdminAPIKey(ctx context.Context, tx *gorm.DB, userID, rawKey string) error {
	keyPrefix, err := parseAPIKeyPrefix(rawKey)
	if err != nil {
		return err
	}

	keyHash, err := s.hashAPIKey(ctx, rawKey, true)
	if err != nil {
		return fmt.Errorf("failed to hash API key: %w", err)
	}

	ak := &ApiKey{
		Name:        defaultAdminAPIKeyName,
		Description: defaultAdminAPIKeyDescription,
		KeyHash:     keyHash,
		KeyPrefix:   keyPrefix,
		ManagedBy:   new(managedByAdminBootstrap),
		UserID:      &userID,
	}
	if createManagedKeyErr := tx.Create(ak).Error; createManagedKeyErr != nil {
		return fmt.Errorf("failed to create managed API key: %w", createManagedKeyErr)
	}
	return nil
}

func (s *ApiKeyService) reconcileManagedAPIKeys(ctx context.Context, tx *gorm.DB, userID, rawKey string) ([]string, error) {
	managedKeys, err := s.listManagedAPIKeys(tx, userID)
	if err != nil {
		return nil, err
	}

	if rawKey == "" {
		deleteIDs := managedAPIKeyDeleteIDs(managedKeys, -1)
		return deleteIDs, s.deleteManagedAPIKeysByIDs(tx, deleteIDs)
	}

	matchingIndex, err := s.findMatchingManagedAPIKey(ctx, rawKey, managedKeys)
	if err != nil {
		return nil, err
	}
	if matchingIndex >= 0 {
		if updateMatchingManagedAPIKeyErr := s.updateMatchingManagedAPIKey(tx, managedKeys[matchingIndex].ID); updateMatchingManagedAPIKeyErr != nil {
			return nil, updateMatchingManagedAPIKeyErr
		}
		deleteIDs := managedAPIKeyDeleteIDs(managedKeys, matchingIndex)
		if deleteManagedAPIKeysByIDsErr := s.deleteManagedAPIKeysByIDs(tx, deleteIDs); deleteManagedAPIKeysByIDsErr != nil {
			return nil, deleteManagedAPIKeysByIDsErr
		}
		// The kept key's metadata changed too; its cached copy is stale.
		return append(deleteIDs, managedKeys[matchingIndex].ID), nil
	}

	deleteIDs := managedAPIKeyDeleteIDs(managedKeys, -1)
	if deleteRemovedManagedKeysErr := s.deleteManagedAPIKeysByIDs(tx, deleteIDs); deleteRemovedManagedKeysErr != nil {
		return nil, deleteRemovedManagedKeysErr
	}

	return deleteIDs, s.createManagedDefaultAdminAPIKey(ctx, tx, userID, rawKey)
}

func (s *ApiKeyService) ReconcileDefaultAdminAPIKey(ctx context.Context, username, rawKey string) error {
	rawKey = strings.TrimSpace(rawKey)

	adminUser, err := s.getDefaultAdminUser(ctx, username)
	if err != nil {
		return err
	}

	var affectedIDs []string
	if transactionErr := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if pluckErr := tx.Model(&ApiKey{}).
			Where("managed_by = ? AND user_id <> ?", managedByAdminBootstrap, kit.FromPtr(adminUser).ID).
			Pluck("id", &affectedIDs).Error; pluckErr != nil {
			return fmt.Errorf("failed to load managed API keys of previous owners: %w", pluckErr)
		}
		if deleteErr := s.deleteManagedAPIKeysByIDs(tx, affectedIDs); deleteErr != nil {
			return deleteErr
		}
		if adminUser == nil {
			return nil
		}
		reconciledIDs, reconcileErr := s.reconcileManagedAPIKeys(ctx, tx, adminUser.ID, rawKey)
		affectedIDs = append(affectedIDs, reconciledIDs...)
		return reconcileErr
	}); transactionErr != nil {
		// Rolled back: the DB is unchanged, so cached entries are still valid.
		return transactionErr
	}
	s.invalidateValidatedKeys(affectedIDs...)
	s.rejectedKeyCache.Delete(s.hashRawAPIKey(rawKey))
	return nil
}

func (s *ApiKeyService) revokeManagedKeys(tx *gorm.DB, managedBy string) ([]string, error) {
	if tx.Name() == "postgres" {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext('api_keys.managed_by'), hashtext(?))", managedBy).Error; err != nil {
			return nil, fmt.Errorf("failed to lock managed API keys: %w", err)
		}
	}
	var ids []string
	if err := tx.Model(&ApiKey{}).Where("managed_by = ?", managedBy).Pluck("id", &ids).Error; err != nil {
		return nil, fmt.Errorf("failed to load managed API keys: %w", err)
	}
	return ids, s.deleteManagedAPIKeysByIDs(tx, ids)
}

func (s *ApiKeyService) ReplaceManagedApiKey(ctx context.Context, opts ManagedApiKey) (*types.ApiKeyCreatedDto, error) {
	rawKey, err := s.generateApiKey()
	if err != nil {
		return nil, err
	}
	var created *types.ApiKeyCreatedDto
	var revokedIDs []string
	if txErr := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var revokeErr error
		if revokedIDs, revokeErr = s.revokeManagedKeys(tx, opts.ManagedBy); revokeErr != nil {
			return revokeErr
		}
		var createErr error
		if created, createErr = s.createAPIKeyWithRawKey(ctx, tx, nil, rawKey, types.ApiKey{Name: opts.Name}, &opts.ManagedBy, nil, ApiKeyKindScoped); createErr != nil {
			return createErr
		}
		grants := make([]database.ApiKeyPermission, len(opts.Permissions))
		for i, permission := range opts.Permissions {
			grants[i] = database.ApiKeyPermission{ApiKeyID: created.ID, Permission: permission}
		}
		return s.roleService.SetApiKeyPermissionsInDB(ctx, database.New(tx.Statement.ConnPool), created.ID, grants)
	}); txErr != nil {
		return nil, txErr
	}
	s.invalidateValidatedKeys(revokedIDs...)
	created.Permissions = s.loadKeyGrants(ctx, created.ID)
	return created, nil
}

func (s *ApiKeyService) DeleteManagedApiKeys(ctx context.Context, managedBy string) error {
	var ids []string
	if err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var revokeErr error
		ids, revokeErr = s.revokeManagedKeys(tx, managedBy)
		return revokeErr
	}); err != nil {
		return err
	}
	s.invalidateValidatedKeys(ids...)
	return nil
}

func (s *ApiKeyService) GetManagedApiKey(ctx context.Context, managedBy string) (*types.ApiKey, error) {
	var keys []ApiKey
	if err := s.db.WithContext(ctx).Preload("PermissionGrants").Where("managed_by = ?", managedBy).Order("created_at DESC").Limit(1).Find(&keys).Error; err != nil {
		return nil, fmt.Errorf("failed to load managed API key: %w", err)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	return new(toAPIKeyDTOWithPermissions(&keys[0], false)), nil
}

func (s *ApiKeyService) CreateEnvironmentApiKey(ctx context.Context, environmentID string) (*types.ApiKeyCreatedDto, error) {
	rawKey, err := s.generateApiKey()
	if err != nil {
		return nil, err
	}

	envIDShort := environmentID
	if len(environmentID) > 8 {
		envIDShort = environmentID[:8]
	}
	name := "Agent Bootstrap Key - " + envIDShort
	created, err := s.createAPIKeyWithRawKey(ctx, s.db.DB, nil, rawKey, types.ApiKey{
		Name:        name,
		Description: new("Auto-generated key for agent pairing"),
	}, nil, &environmentID, ApiKeyKindScoped)
	if err != nil {
		return nil, err
	}
	all := authz.AllPermissions()
	grants := make([]database.ApiKeyPermission, len(all))
	for i, p := range all {
		grants[i] = database.ApiKeyPermission{
			ApiKeyID:      created.ID,
			Permission:    p,
			EnvironmentID: &environmentID,
		}
	}
	if setApiKeyPermissionsErr := s.roleService.SetApiKeyPermissions(ctx, created.ID, grants); setApiKeyPermissionsErr != nil {
		return nil, fmt.Errorf("failed to persist environment bootstrap key permissions: %w", setApiKeyPermissionsErr)
	}
	// Re-load grants into the response DTO so callers see the seeded
	// permissions immediately, not null.
	created.Permissions = s.loadKeyGrants(ctx, created.ID)
	return created, nil
}

func (s *ApiKeyService) GetApiKey(ctx context.Context, id string) (*types.ApiKey, error) {
	var ak ApiKey
	if err := s.db.WithContext(ctx).Preload("PermissionGrants").Where("id = ?", id).First(&ak).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrApiKeyNotFound
		}
		return nil, fmt.Errorf("failed to get API key: %w", err)
	}
	isBootstrap, err := s.isEnvironmentReferencedApiKey(ctx, ak.ID)
	if err != nil {
		return nil, err
	}
	return new(toAPIKeyDTOWithPermissions(&ak, isBootstrap)), nil
}

func (s *ApiKeyService) ListApiKeys(ctx context.Context, params pagination.QueryParams) ([]types.ApiKey, pagination.Response, error) {
	var apiKeys []ApiKey
	query := s.db.WithContext(ctx).Model(&ApiKey{}).Preload("PermissionGrants")

	if term := strings.TrimSpace(params.Search); term != "" {
		searchPattern := "%" + term + "%"
		query = query.Where(
			"name LIKE ? OR COALESCE(description, '') LIKE ?",
			searchPattern, searchPattern,
		)
	}
	if days, _ := strconv.Atoi(params.Filters["expiresWithinDays"]); days > 0 {
		query = query.Where("expires_at IS NOT NULL AND expires_at <= ?", time.Now().AddDate(0, 0, days))
	}

	paginationResp, err := pagination.PaginateAndSortDB(params, query, &apiKeys)
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to paginate API keys: %w", err)
	}

	referenced, err := s.environmentReferencedApiKeyIDs(ctx)
	if err != nil {
		return nil, pagination.Response{}, err
	}

	result := make([]types.ApiKey, len(apiKeys))
	for i := range apiKeys {
		_, isBootstrap := referenced[apiKeys[i].ID]
		result[i] = toAPIKeyDTOWithPermissions(&apiKeys[i], isBootstrap)
	}

	return result, paginationResp, nil
}

func (s *ApiKeyService) ListApiKeysByUser(ctx context.Context, userID string) ([]types.ApiKey, error) {
	var apiKeys []ApiKey
	if err := s.db.WithContext(ctx).Preload("PermissionGrants").
		Where("user_id = ?", userID).
		Order("created_at DESC").
		Find(&apiKeys).Error; err != nil {
		return nil, fmt.Errorf("failed to list user api keys: %w", err)
	}

	referenced, err := s.environmentReferencedApiKeyIDs(ctx)
	if err != nil {
		return nil, err
	}

	result := make([]types.ApiKey, 0, len(apiKeys))
	for i := range apiKeys {
		if _, isBootstrap := referenced[apiKeys[i].ID]; isBootstrap || kit.FromPtr(apiKeys[i].ManagedBy) == managedByAdminBootstrap {
			continue
		}
		result = append(result, toAPIKeyDTOWithPermissions(&apiKeys[i], false))
	}
	return result, nil
}

func (s *ApiKeyService) UpdateApiKey(ctx context.Context, callerPerms *authz.PermissionSet, id string, change ApiKeyUpdate) (*types.ApiKey, error) {
	var ak ApiKey
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&ak).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrApiKeyNotFound
		}
		return nil, fmt.Errorf("failed to get API key: %w", err)
	}
	if kit.FromPtr(ak.ManagedBy) == managedByAdminBootstrap {
		return nil, ErrApiKeyProtected
	}
	if referenced, err := s.isEnvironmentReferencedApiKey(ctx, ak.ID); err != nil {
		return nil, err
	} else if referenced {
		return nil, ErrApiKeyProtected
	}

	change.Request = types.ApiKey{
		Name:        kit.Ternary(change.Submitted["name"], change.Request.Name, ak.Name),
		Description: kit.Ternary(change.Submitted["description"], change.Request.Description, ak.Description),
		ExpiresAt:   kit.Ternary(change.Submitted["expiresAt"], change.Request.ExpiresAt, ak.ExpiresAt),
		Permissions: change.Request.Permissions,
	}
	if err := normalization.Normalize(&change.Request); err != nil {
		return nil, common.Classify(common.ErrValidation, err)
	}
	grants := expandApiKeyGrants(change.Request.Permissions)

	if change.Submitted["permissions"] {
		if ak.Kind == ApiKeyKindPersonal {
			return nil, ErrApiKeyPersonalNoGrants
		}
		if err := validateGrantsAgainstPermissionSet(callerPerms, grants); err != nil {
			return nil, err
		}
		if ak.UserID == nil {
			return nil, ErrApiKeyProtected
		}
		if err := s.validateGrantsAgainstOwner(ctx, *ak.UserID, grants); err != nil {
			return nil, err
		}
	}

	changes := ApiKey{
		BaseModel: database.BaseModel{
			UpdatedAt: new(time.Now()),
		},
		Name:        change.Request.Name,
		Description: change.Request.Description,
		ExpiresAt:   change.Request.ExpiresAt,
	}

	permissionsUpdated := false
	if err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&ApiKey{}).
			Where("id = ?", ak.ID).
			Select("name", "description", "expires_at", "updated_at").
			Updates(&changes).Error; err != nil {
			return fmt.Errorf("failed to update API key: %w", err)
		}
		if change.Submitted["permissions"] {
			if err := s.roleService.SetApiKeyPermissionsInDB(ctx, database.New(tx.Statement.ConnPool), ak.ID, toApiKeyPermissionRows(ak.ID, grants)); err != nil {
				return fmt.Errorf("failed to update api key permissions: %w", err)
			}
			permissionsUpdated = true
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if permissionsUpdated {
		s.roleService.InvalidateApiKey(ak.ID)
	}
	s.invalidateValidatedKeys(ak.ID)

	return &types.ApiKey{
		ID:          ak.ID,
		Name:        changes.Name,
		Description: changes.Description,
		KeyPrefix:   ak.KeyPrefix,
		UserID:      ak.UserID,
		Kind:        ak.Kind,
		IsStatic:    kit.FromPtr(ak.ManagedBy) == managedByAdminBootstrap,
		IsBootstrap: false, // an environment-referenced key can't reach this return
		ExpiresAt:   changes.ExpiresAt,
		LastUsedAt:  ak.LastUsedAt,
		CreatedAt:   ak.CreatedAt,
		UpdatedAt:   changes.UpdatedAt,
		Permissions: s.loadKeyGrants(ctx, ak.ID),
	}, nil
}

func (s *ApiKeyService) loadKeyGrants(ctx context.Context, apiKeyID string) []types.ApiKeyPermissionGrant {
	var rows []database.ApiKeyPermission
	if err := s.db.WithContext(ctx).Where("api_key_id = ?", apiKeyID).Find(&rows).Error; err != nil {
		slog.WarnContext(ctx, "failed to load api key permission grants", "apiKeyId", apiKeyID, "error", err)
		return nil
	}
	out := make([]types.ApiKeyPermissionGrant, len(rows))
	for i, r := range rows {
		out[i] = types.ApiKeyPermissionGrant{Permission: r.Permission, EnvironmentID: r.EnvironmentID}
	}
	return out
}

func (s *ApiKeyService) DeleteApiKey(ctx context.Context, id string) error {
	var apiKey ApiKey
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&apiKey).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrApiKeyNotFound
		}
		return fmt.Errorf("failed to load API key: %w", err)
	}
	if kit.FromPtr(apiKey.ManagedBy) == managedByAdminBootstrap {
		return ErrApiKeyProtected
	}
	if referenced, err := s.isEnvironmentReferencedApiKey(ctx, apiKey.ID); err != nil {
		return err
	} else if referenced {
		return ErrApiKeyProtected
	}

	result := s.db.WithContext(ctx).Delete(&ApiKey{}, "id = ?", id)
	if result.Error != nil {
		return fmt.Errorf("failed to delete API key: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrApiKeyNotFound
	}
	s.invalidateValidatedKeys(id)
	return nil
}

func (s *ApiKeyService) Stop() {
	s.validatedKeyCache.Close()
	s.rejectedKeyCache.Close()
}

func (s *ApiKeyService) ValidateApiKey(ctx context.Context, rawKey string) (*userInternal.User, error) {
	localUser, _, err := s.ValidateApiKeyWithID(ctx, rawKey)
	return localUser, err
}

func (s *ApiKeyService) ValidateApiKeyWithID(ctx context.Context, rawKey string) (*userInternal.User, *ApiKey, error) {
	apiKey, err := s.ValidateRawApiKey(ctx, rawKey)
	if err != nil {
		return nil, nil, err
	}

	if apiKey.UserID == nil {
		return nil, nil, ErrApiKeyInvalid
	}

	localUser, err := s.userService.GetUserByID(ctx, *apiKey.UserID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get user for API key: %w", err)
	}
	if localUser.Disabled {
		return nil, nil, ErrApiKeyInvalid
	}
	if apiKey.Kind == ApiKeyKindPersonal && localUser.IsServiceAccount {
		return nil, nil, ErrApiKeyInvalid
	}

	return localUser, apiKey, nil
}

func (s *ApiKeyService) GetEnvironmentByApiKey(ctx context.Context, rawKey string) (*string, error) {
	apiKey, err := s.ValidateRawApiKey(ctx, rawKey)
	if err != nil {
		return nil, err
	}
	return apiKey.EnvironmentID, nil
}

func (s *ApiKeyService) ValidateRawApiKey(ctx context.Context, rawKey string) (*ApiKey, error) {
	rawKey = strings.TrimSpace(rawKey)
	keyPrefix, err := parseAPIKeyPrefix(rawKey)
	if err != nil {
		return nil, err
	}

	cacheKey := s.hashRawAPIKey(rawKey)
	if cached, ok, _ := s.validatedKeyCache.Get(cacheKey); ok {
		if cached.ExpiresAt != nil && cached.ExpiresAt.Before(time.Now()) {
			s.validatedKeyCache.Delete(cacheKey)
			return nil, ErrApiKeyExpired
		}
		s.markApiKeyUsedDebounced(ctx, cached.ID)
		return &cached, nil
	}
	if _, rejected, _ := s.rejectedKeyCache.Get(cacheKey); rejected {
		return nil, ErrApiKeyInvalid
	}

	// Snapshot before the read: if a revocation lands between this read and the
	// publish below, the generation will have moved and the publish is dropped.
	gen := s.cacheGen.Load()
	var apiKeys []ApiKey
	if findAPIKeysErr := s.db.WithContext(ctx).Where("key_prefix = ?", keyPrefix).Find(&apiKeys).Error; findAPIKeysErr != nil {
		return nil, fmt.Errorf("failed to find API keys: %w", findAPIKeysErr)
	}

	for _, apiKey := range apiKeys {
		if s.apiKeyMatches(ctx, apiKey.KeyHash, rawKey) {
			if apiKey.ExpiresAt != nil && apiKey.ExpiresAt.Before(time.Now()) {
				return nil, ErrApiKeyExpired
			}
			s.upgradeAPIKeyHash(ctx, apiKey, rawKey)

			s.storeValidatedKey(gen, cacheKey, apiKey)
			s.markApiKeyUsedDebounced(ctx, apiKey.ID)

			return &apiKey, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}

	s.rejectedKeyCache.Set(cache.Entry[string, struct{}]{
		Key:   cacheKey,
		Value: struct{}{},
	})
	return nil, ErrApiKeyInvalid
}

func (s *ApiKeyService) storeValidatedKey(gen uint64, cacheKey string, apiKey ApiKey) {
	s.cacheFillMu.Lock()
	defer s.cacheFillMu.Unlock()
	if s.cacheGen.Load() == gen {
		s.validatedKeyCache.Set(cache.Entry[string, ApiKey]{
			Key:   cacheKey,
			Value: apiKey,
		})
	}
}
