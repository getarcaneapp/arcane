package apikey

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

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
		validatedKeyCache *cache.Cache[string, database.ApiKey]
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
	ApiKeyKindScoped   = "scoped"
	ApiKeyKindPersonal = "personal"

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
		validatedKeyCache: &cache.Cache[string, database.ApiKey]{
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
	keys, err := s.db.ListBootstrapApiKeysWithoutPermissions(ctx)
	if err != nil {
		return fmt.Errorf("failed to list bootstrap api keys for backfill: %w", err)
	}
	if len(keys) == 0 {
		return nil
	}

	return s.db.InTx(ctx, func(tx *database.Queries) error {
		if lockErr := s.lockManagedKeys(ctx, tx, managedByAdminBootstrap); lockErr != nil {
			return lockErr
		}
		if keys, err = tx.ListBootstrapApiKeysWithoutPermissions(ctx); err != nil {
			return fmt.Errorf("failed to list bootstrap api keys for backfill: %w", err)
		}
		for _, key := range keys {
			perms, permsErr := backfillPermsForKey(ctx, tx, key)
			if permsErr != nil {
				return permsErr
			}
			grants := make([]types.ApiKeyPermissionGrant, len(perms))
			for i, p := range perms {
				grants[i] = types.ApiKeyPermissionGrant{Permission: p, EnvironmentID: key.EnvironmentID}
			}
			if setErr := s.roleService.SetApiKeyPermissionsInDB(ctx, tx, key.ID, grants); setErr != nil {
				return fmt.Errorf("failed to seed api key permissions: %w", setErr)
			}
			slog.InfoContext(ctx, "Backfilled missing permissions for bootstrap api key", "apiKeyId", key.ID, "permCount", len(perms), "envId", key.EnvironmentID)
		}
		return nil
	})
}

func backfillPermsForKey(ctx context.Context, tx *database.Queries, key database.ListBootstrapApiKeysWithoutPermissionsRow) ([]string, error) {
	if key.UserID == nil {
		return authz.AllPermissions(), nil
	}
	sets, err := roleInternal.ResolvePermissionsForUsersInDB(ctx, tx, []string{*key.UserID})
	if err != nil {
		return nil, err
	}
	ps := sets[*key.UserID]
	seen := maps.Clone(ps.Global)
	maps.Copy(seen, ps.PerEnv[kit.FromPtr(key.EnvironmentID)])
	return slices.Collect(maps.Keys(seen)), nil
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

func (s *ApiKeyService) markApiKeyUsedDebounced(ctx context.Context, keyID string) {
	now := time.Now()
	s.lastUsedMu.Lock()
	if last, ok := s.lastUsedWrites[keyID]; ok && now.Sub(last) < apiKeyLastUsedWriteWindow {
		s.lastUsedMu.Unlock()
		return
	}
	s.lastUsedWrites[keyID] = now
	s.lastUsedMu.Unlock()

	if err := s.db.MarkApiKeyUsed(ctx, database.MarkApiKeyUsedParams{
		ID:         keyID,
		Now:        &now,
		UpdatedAt:  new(now.UTC()),
		UsedBefore: new(now.Add(-apiKeyLastUsedWriteWindow)),
	}); err != nil {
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

func (s *ApiKeyService) upgradeAPIKeyHash(ctx context.Context, apiKey database.ApiKey, rawKey string) {
	if strings.HasPrefix(apiKey.KeyHash, apiKeySHA256HashPrefix) || kit.FromPtr(apiKey.ManagedBy) == managedByAdminBootstrap {
		return
	}
	if err := s.db.UpgradeApiKeyHash(ctx, database.UpgradeApiKeyHashParams{
		ID:              apiKey.ID,
		KeyHash:         apiKeySHA256HashPrefix + kit.SHA256Hex(rawKey),
		PreviousKeyHash: apiKey.KeyHash,
	}); err != nil {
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
	s.validatedKeyCache.Range(func(key string, entry database.ApiKey) bool {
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
	if err := validateGrantsAgainstOwner(ctx, s.db.Queries, userID, grants); err != nil {
		return nil, err
	}
	rawKey, err := s.generateApiKey()
	if err != nil {
		return nil, err
	}

	var created *types.ApiKeyCreatedDto
	err = s.db.InTx(ctx, func(tx *database.Queries) error {
		created, err = s.createAPIKeyWithRawKey(ctx, tx, &userID, rawKey, types.ApiKey{
			Name:        req.Name,
			Description: req.Description,
			ExpiresAt:   req.ExpiresAt,
			Permissions: grants,
		}, nil, nil, ApiKeyKindScoped)
		return err
	})
	return created, err
}

func validateGrantsAgainstOwner(ctx context.Context, tx *database.Queries, ownerID string, grants []types.ApiKeyPermissionGrant) error {
	if len(grants) == 0 {
		return nil
	}
	sets, err := roleInternal.ResolvePermissionsForUsersInDB(ctx, tx, []string{ownerID})
	if err != nil {
		return fmt.Errorf("resolve owner permissions: %w", err)
	}
	if validateErr := validateGrantsAgainstPermissionSet(sets[ownerID], grants); validateErr != nil {
		return fmt.Errorf("owner's roles do not allow this grant: %w", validateErr)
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

	return s.createAPIKeyWithRawKey(ctx, s.db.Queries, &userID, rawKey, types.ApiKey{
		Name:        req.Name,
		Description: req.Description,
		ExpiresAt:   req.ExpiresAt,
	}, nil, nil, ApiKeyKindPersonal)
}

func (s *ApiKeyService) createAPIKeyWithRawKey(
	ctx context.Context,
	tx *database.Queries,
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

	if req.ExpiresAt != nil {
		req.ExpiresAt = new(req.ExpiresAt.UTC())
	}
	now := time.Now()
	//exhaustruct:enforce
	ak := database.ApiKey{
		ID:            uuid.New().String(),
		Name:          req.Name,
		Description:   req.Description,
		KeyHash:       keyHash,
		KeyPrefix:     keyPrefix,
		UserID:        userID,
		ExpiresAt:     req.ExpiresAt,
		LastUsedAt:    nil,
		CreatedAt:     now,
		UpdatedAt:     new(now.UTC()),
		EnvironmentID: environmentID,
		ManagedBy:     managedBy,
		Kind:          kind,
	}
	if createErr := tx.SaveApiKey(ctx, database.SaveApiKeyParams(ak)); createErr != nil {
		return nil, fmt.Errorf("failed to create API key: %w", createErr)
	}
	if len(req.Permissions) > 0 {
		if permissionsErr := s.roleService.SetApiKeyPermissionsInDB(ctx, tx, ak.ID, req.Permissions); permissionsErr != nil {
			return nil, fmt.Errorf("failed to persist api key permissions: %w", permissionsErr)
		}
	}
	s.rejectedKeyCache.Delete(s.hashRawAPIKey(rawKey))
	// A just-minted environment key is about to be linked as the
	// environment's pairing key, so present it as bootstrap already.
	return &types.ApiKeyCreatedDto{
		ApiKey: toAPIKeyDTO(&ak, environmentID != nil, req.Permissions),
		Key:    rawKey,
	}, nil
}

func toAPIKeyDTO(ak *database.ApiKey, isBootstrap bool, permissions []types.ApiKeyPermissionGrant) types.ApiKey {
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

func (s *ApiKeyService) toAPIKeyDTOs(ctx context.Context, keys []database.ApiKey) ([]types.ApiKey, error) {
	ids := make(database.IDs, len(keys))
	for i := range keys {
		ids[i] = keys[i].ID
	}
	result := make([]types.ApiKey, len(keys))
	if len(keys) == 0 {
		return result, nil
	}
	grants, err := apiKeyGrants(ctx, s.db.Queries, ids)
	if err != nil {
		return nil, err
	}
	bootstrapIDs, err := s.db.ListEnvironmentApiKeyIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to list environment-referenced API key ids: %w", err)
	}
	bootstrap := make(map[string]bool, len(bootstrapIDs))
	for _, id := range bootstrapIDs {
		bootstrap[kit.FromPtr(id)] = true
	}
	for i := range keys {
		result[i] = toAPIKeyDTO(&keys[i], bootstrap[keys[i].ID], grants[keys[i].ID])
	}
	return result, nil
}

func apiKeyGrants(ctx context.Context, tx *database.Queries, ids database.IDs) (map[string][]types.ApiKeyPermissionGrant, error) {
	rows, err := tx.ListApiKeyGrants(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to load api key permission grants: %w", err)
	}
	grants := make(map[string][]types.ApiKeyPermissionGrant, len(ids))
	for _, id := range ids {
		grants[id] = []types.ApiKeyPermissionGrant{}
	}
	for _, row := range rows {
		grants[row.ApiKeyID] = append(grants[row.ApiKeyID], types.ApiKeyPermissionGrant{
			Permission:    row.Permission,
			EnvironmentID: row.EnvironmentID,
		})
	}
	return grants, nil
}

func (s *ApiKeyService) getDefaultAdminUser(ctx context.Context, username string) (*database.User, error) {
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

func (s *ApiKeyService) ReconcileDefaultAdminAPIKey(ctx context.Context, username, rawKey string) error {
	rawKey = strings.TrimSpace(rawKey)

	adminUser, err := s.getDefaultAdminUser(ctx, username)
	if err != nil {
		return err
	}

	if adminUser == nil {
		rawKey = ""
	}

	var affectedIDs database.IDs
	if transactionErr := s.db.InTx(ctx, func(tx *database.Queries) error {
		if lockErr := s.lockManagedKeys(ctx, tx, managedByAdminBootstrap); lockErr != nil {
			return lockErr
		}
		managedKeys, listErr := tx.ListManagedApiKeysForUpdate(ctx, new(managedByAdminBootstrap))
		if listErr != nil {
			return fmt.Errorf("failed to load managed API keys: %w", listErr)
		}
		var current *database.ApiKey
		for i, key := range managedKeys {
			if rawKey != "" && current == nil && kit.FromPtr(key.UserID) == adminUser.ID && s.apiKeyMatches(ctx, key.KeyHash, rawKey) {
				current = &managedKeys[i]
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			affectedIDs = append(affectedIDs, key.ID)
		}
		if len(affectedIDs) > 0 {
			if deleteErr := tx.DeleteApiKeys(ctx, affectedIDs); deleteErr != nil {
				return fmt.Errorf("failed to delete managed API keys: %w", deleteErr)
			}
		}
		if current != nil {
			// The kept key's metadata changed too; its cached copy is stale.
			affectedIDs = append(affectedIDs, current.ID)
			//exhaustruct:enforce
			if saveErr := tx.SaveApiKey(ctx, database.SaveApiKeyParams{
				ID:            current.ID,
				Name:          defaultAdminAPIKeyName,
				Description:   defaultAdminAPIKeyDescription,
				KeyHash:       current.KeyHash,
				KeyPrefix:     current.KeyPrefix,
				UserID:        current.UserID,
				ExpiresAt:     current.ExpiresAt,
				LastUsedAt:    current.LastUsedAt,
				CreatedAt:     current.CreatedAt,
				UpdatedAt:     new(time.Now().UTC()),
				EnvironmentID: current.EnvironmentID,
				ManagedBy:     current.ManagedBy,
				Kind:          current.Kind,
			}); saveErr != nil {
				return fmt.Errorf("failed to update managed API key metadata: %w", saveErr)
			}
			return nil
		}
		if rawKey == "" {
			return nil
		}
		_, createErr := s.createAPIKeyWithRawKey(ctx, tx, &adminUser.ID, rawKey, types.ApiKey{
			Name:        defaultAdminAPIKeyName,
			Description: defaultAdminAPIKeyDescription,
		}, new(managedByAdminBootstrap), nil, ApiKeyKindScoped)
		return createErr
	}); transactionErr != nil {
		// Rolled back: the DB is unchanged, so cached entries are still valid.
		return transactionErr
	}
	s.invalidateValidatedKeys(affectedIDs...)
	s.rejectedKeyCache.Delete(s.hashRawAPIKey(rawKey))
	return nil
}

func (s *ApiKeyService) lockManagedKeys(ctx context.Context, tx *database.Queries, managedBy string) error {
	if s.db.Provider != "postgres" {
		return nil
	}
	if err := tx.LockManagedApiKeys(ctx, managedBy); err != nil {
		return fmt.Errorf("failed to lock managed API keys: %w", err)
	}
	return nil
}

func (s *ApiKeyService) revokeManagedKeys(ctx context.Context, tx *database.Queries, managedBy string) (database.IDs, error) {
	if err := s.lockManagedKeys(ctx, tx, managedBy); err != nil {
		return nil, err
	}
	keys, err := tx.ListManagedApiKeysForUpdate(ctx, &managedBy)
	if err != nil {
		return nil, fmt.Errorf("failed to load managed API keys: %w", err)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	ids := make(database.IDs, len(keys))
	for i := range keys {
		ids[i] = keys[i].ID
	}
	if deleteErr := tx.DeleteApiKeys(ctx, ids); deleteErr != nil {
		return nil, fmt.Errorf("failed to delete managed API keys: %w", deleteErr)
	}
	return ids, nil
}

func (s *ApiKeyService) ReplaceManagedApiKey(ctx context.Context, opts ManagedApiKey) (*types.ApiKeyCreatedDto, error) {
	rawKey, err := s.generateApiKey()
	if err != nil {
		return nil, err
	}
	grants := make([]types.ApiKeyPermissionGrant, len(opts.Permissions))
	for i, permission := range opts.Permissions {
		grants[i] = types.ApiKeyPermissionGrant{Permission: permission}
	}
	var created *types.ApiKeyCreatedDto
	var revokedIDs database.IDs
	if txErr := s.db.InTx(ctx, func(tx *database.Queries) error {
		var revokeErr error
		if revokedIDs, revokeErr = s.revokeManagedKeys(ctx, tx, opts.ManagedBy); revokeErr != nil {
			return revokeErr
		}
		var createErr error
		created, createErr = s.createAPIKeyWithRawKey(ctx, tx, nil, rawKey, types.ApiKey{Name: opts.Name, Permissions: grants}, &opts.ManagedBy, nil, ApiKeyKindScoped)
		return createErr
	}); txErr != nil {
		return nil, txErr
	}
	s.invalidateValidatedKeys(revokedIDs...)
	return created, nil
}

func (s *ApiKeyService) DeleteManagedApiKeys(ctx context.Context, managedBy string) error {
	var ids database.IDs
	if err := s.db.InTx(ctx, func(tx *database.Queries) error {
		var revokeErr error
		ids, revokeErr = s.revokeManagedKeys(ctx, tx, managedBy)
		return revokeErr
	}); err != nil {
		return err
	}
	s.invalidateValidatedKeys(ids...)
	return nil
}

func (s *ApiKeyService) GetManagedApiKey(ctx context.Context, managedBy string) (*types.ApiKey, error) {
	key, err := s.db.GetManagedApiKey(ctx, &managedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load managed API key: %w", err)
	}
	grants, err := apiKeyGrants(ctx, s.db.Queries, database.IDs{key.ID})
	if err != nil {
		return nil, err
	}
	return new(toAPIKeyDTO(&key, false, grants[key.ID])), nil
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
	all := authz.AllPermissions()
	grants := make([]types.ApiKeyPermissionGrant, len(all))
	for i, p := range all {
		grants[i] = types.ApiKeyPermissionGrant{Permission: p, EnvironmentID: &environmentID}
	}
	var created *types.ApiKeyCreatedDto
	err = s.db.InTx(ctx, func(tx *database.Queries) error {
		created, err = s.createAPIKeyWithRawKey(ctx, tx, nil, rawKey, types.ApiKey{
			Name:        "Agent Bootstrap Key - " + envIDShort,
			Description: new("Auto-generated key for agent pairing"),
			Permissions: grants,
		}, nil, &environmentID, ApiKeyKindScoped)
		return err
	})
	return created, err
}

func (s *ApiKeyService) GetApiKey(ctx context.Context, id string) (*types.ApiKey, error) {
	ak, err := s.db.GetApiKey(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrApiKeyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get API key: %w", err)
	}
	result, err := s.toAPIKeyDTOs(ctx, []database.ApiKey{ak})
	if err != nil {
		return nil, err
	}
	return &result[0], nil
}

func (s *ApiKeyService) ListApiKeys(ctx context.Context, params pagination.QueryParams) ([]types.ApiKey, pagination.Response, error) {
	var search *string
	if term := strings.TrimSpace(params.Search); term != "" {
		search = new("%" + term + "%")
	}
	var expiresBefore *time.Time
	if days, _ := strconv.Atoi(params.Filters["expiresWithinDays"]); days > 0 {
		expiresBefore = new(time.Now().UTC().AddDate(0, 0, days))
	}
	offset, limit := params.OffsetLimit()
	apiKeys, err := s.db.ListApiKeys(ctx, database.ListApiKeysParams{
		Search:        search,
		ExpiresBefore: expiresBefore,
		SortDesc:      kit.Ternary(params.Order == pagination.SortDesc, params.Sort, ""),
		SortAsc:       kit.Ternary(params.Order == pagination.SortDesc, "", params.Sort),
		PageSize:      kit.Ternary(limit < 0, math.MaxInt64, int64(limit)),
		PageStart:     int64(offset),
	})
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to paginate API keys: %w", err)
	}
	totalItems := kit.FromPtr(params.KnownTotal)
	if params.NeedsCount() {
		totalItems = int64(len(apiKeys))
		if offset > 0 || len(apiKeys) == limit {
			if totalItems, err = s.db.CountApiKeys(ctx, database.CountApiKeysParams{Search: search, ExpiresBefore: expiresBefore}); err != nil {
				return nil, pagination.Response{}, fmt.Errorf("failed to paginate API keys: %w", err)
			}
		}
	}
	apiKeys, paginationResp := pagination.Page(params.Params, apiKeys, totalItems)
	result, err := s.toAPIKeyDTOs(ctx, apiKeys)
	if err != nil {
		return nil, pagination.Response{}, err
	}
	return result, paginationResp, nil
}

func (s *ApiKeyService) ListApiKeysByUser(ctx context.Context, userID string) ([]types.ApiKey, error) {
	apiKeys, err := s.db.ListUserApiKeys(ctx, &userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list user api keys: %w", err)
	}
	result, err := s.toAPIKeyDTOs(ctx, apiKeys)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(result, func(key types.ApiKey) bool {
		return key.IsBootstrap || key.IsStatic
	}), nil
}

func loadEditableApiKey(ctx context.Context, tx *database.Queries, id string) (*database.ApiKey, error) {
	ak, err := tx.GetApiKeyForUpdate(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrApiKeyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load API key: %w", err)
	}
	if kit.FromPtr(ak.ManagedBy) == managedByAdminBootstrap {
		return nil, ErrApiKeyProtected
	}
	return &ak, nil
}

func (s *ApiKeyService) UpdateApiKey(ctx context.Context, callerPerms *authz.PermissionSet, id string, change ApiKeyUpdate) (*types.ApiKey, error) {
	var out types.ApiKey
	if err := s.db.InTx(ctx, func(tx *database.Queries) error {
		existing, err := loadEditableApiKey(ctx, tx, id)
		if err != nil {
			return err
		}
		linked, err := tx.IsEnvironmentApiKey(ctx, &id)
		if err != nil {
			return fmt.Errorf("failed to check environment references for API key: %w", err)
		}
		if linked {
			return ErrApiKeyProtected
		}
		input := types.ApiKey{
			Name:        kit.Ternary(change.Submitted["name"], change.Request.Name, existing.Name),
			Description: kit.Ternary(change.Submitted["description"], change.Request.Description, existing.Description),
			ExpiresAt:   kit.Ternary(change.Submitted["expiresAt"], change.Request.ExpiresAt, existing.ExpiresAt),
			Permissions: change.Request.Permissions,
		}
		if normalizeErr := normalization.Normalize(&input); normalizeErr != nil {
			return common.Classify(common.ErrValidation, normalizeErr)
		}
		if input.ExpiresAt != nil {
			input.ExpiresAt = new(input.ExpiresAt.UTC())
		}
		grants := expandApiKeyGrants(input.Permissions)
		if change.Submitted["permissions"] {
			if existing.Kind == ApiKeyKindPersonal {
				return ErrApiKeyPersonalNoGrants
			}
			if validateErr := validateGrantsAgainstPermissionSet(callerPerms, grants); validateErr != nil {
				return validateErr
			}
			if existing.UserID == nil {
				return ErrApiKeyProtected
			}
			if validateErr := validateGrantsAgainstOwner(ctx, tx, *existing.UserID, grants); validateErr != nil {
				return validateErr
			}
		}
		//exhaustruct:enforce
		updated := database.ApiKey{
			ID:            existing.ID,
			Name:          input.Name,
			Description:   input.Description,
			KeyHash:       existing.KeyHash,
			KeyPrefix:     existing.KeyPrefix,
			UserID:        existing.UserID,
			ExpiresAt:     input.ExpiresAt,
			LastUsedAt:    existing.LastUsedAt,
			CreatedAt:     existing.CreatedAt,
			UpdatedAt:     new(time.Now().UTC()),
			EnvironmentID: existing.EnvironmentID,
			ManagedBy:     existing.ManagedBy,
			Kind:          existing.Kind,
		}
		if saveErr := tx.SaveApiKey(ctx, database.SaveApiKeyParams(updated)); saveErr != nil {
			return fmt.Errorf("failed to update API key: %w", saveErr)
		}
		if change.Submitted["permissions"] {
			if setErr := s.roleService.SetApiKeyPermissionsInDB(ctx, tx, id, grants); setErr != nil {
				return fmt.Errorf("failed to update api key permissions: %w", setErr)
			}
		} else {
			stored, grantsErr := apiKeyGrants(ctx, tx, database.IDs{id})
			if grantsErr != nil {
				return grantsErr
			}
			grants = stored[id]
		}
		out = toAPIKeyDTO(&updated, false, grants)
		return nil
	}); err != nil {
		return nil, err
	}
	if change.Submitted["permissions"] {
		s.roleService.InvalidateApiKey(id)
	}
	s.invalidateValidatedKeys(id)
	return &out, nil
}

func (s *ApiKeyService) DeleteApiKey(ctx context.Context, id string) error {
	if err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if _, err := loadEditableApiKey(ctx, tx, id); err != nil {
			return err
		}
		deleted, err := tx.DeleteUnlinkedApiKey(ctx, id)
		if err != nil {
			return fmt.Errorf("failed to delete API key: %w", err)
		}
		if deleted == 0 {
			return ErrApiKeyProtected
		}
		return nil
	}); err != nil {
		return err
	}
	s.invalidateValidatedKeys(id)
	return nil
}

func (s *ApiKeyService) Stop() {
	s.validatedKeyCache.Close()
	s.rejectedKeyCache.Close()
}

func (s *ApiKeyService) ValidateApiKeyWithID(ctx context.Context, rawKey string) (*database.User, *database.ApiKey, error) {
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

func (s *ApiKeyService) ValidateRawApiKey(ctx context.Context, rawKey string) (*database.ApiKey, error) {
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
	apiKeys, findAPIKeysErr := s.db.ListApiKeysByPrefix(ctx, keyPrefix)
	if findAPIKeysErr != nil {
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

func (s *ApiKeyService) storeValidatedKey(gen uint64, cacheKey string, apiKey database.ApiKey) {
	s.cacheFillMu.Lock()
	defer s.cacheFillMu.Unlock()
	if s.cacheGen.Load() == gen {
		s.validatedKeyCache.Set(cache.Entry[string, database.ApiKey]{
			Key:   cacheKey,
			Value: apiKey,
		})
	}
}
