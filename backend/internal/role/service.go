package role

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"reflect"
	"slices"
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
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	GlobalAdminSet map[string]struct{}

	RoleService struct {
		db             *database.DB
		userCache      *cache.Cache[string, *authz.PermissionSet]
		apiKeyCache    *cache.Cache[string, *authz.PermissionSet]
		manifestETag   string
		manifest       types.PermissionsManifest
		manifestMu     sync.RWMutex
		cacheFillMu    sync.Mutex
		userCacheGen   atomic.Uint64
		apiKeyCacheGen atomic.Uint64
	}
)

const (
	permissionCacheTTL                   = 60 * time.Second
	legacyRoleBackfillCompletedKey       = "migration.legacy_user_roles.v1.completed"
	globalAdminGuardLockKey        int64 = 0x617263616e65

	RoleAssignmentSourceManual = "manual"
	RoleAssignmentSourceOidc   = "oidc"
	RoleAssignmentSourceLdap   = "ldap"
	OidcMappingSourceManual    = "manual"
	OidcMappingSourceEnv       = "env"
)

func manifestETag(manifest types.PermissionsManifest) string {
	encoded, err := json.Marshal(manifest)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:8])
}

func NewRoleService(db *database.DB) *RoleService {
	manifest := BuildPermissionsManifest()
	return &RoleService{
		db:           db,
		manifest:     manifest,
		manifestETag: manifestETag(manifest),
		userCache: &cache.Cache[string, *authz.PermissionSet]{
			Capacity:        2048,
			TTL:             permissionCacheTTL,
			JanitorInterval: permissionCacheTTL,
		},
		apiKeyCache: &cache.Cache[string, *authz.PermissionSet]{
			Capacity:        2048,
			TTL:             permissionCacheTTL,
			JanitorInterval: permissionCacheTTL,
		},
	}
}

func (s *RoleService) EnsureBuiltInRoles(ctx context.Context) error {
	builtIns := map[string]struct {
		name string
		desc string
		perm []string
	}{
		authz.BuiltInRoleAdmin:         {name: "Admin", desc: "Full administrative access", perm: authz.AllPermissions()},
		authz.BuiltInRoleEditor:        {name: "Editor", desc: "Read and write on Docker resources", perm: authz.BuiltInEditorPermissions()},
		authz.BuiltInRoleNoShellEditor: {name: "No-Shell Editor", desc: "Editor without interactive container shell access", perm: authz.BuiltInNoShellEditorPermissions()},
		authz.BuiltInRoleDeployer:      {name: "Deployer", desc: "Deploy and lifecycle containers and projects", perm: authz.BuiltInDeployerPermissions()},
		authz.BuiltInRoleMonitor:       {name: "Monitor", desc: "Observability-only access: logs, dashboards, events", perm: authz.BuiltInMonitorPermissions()},
		authz.BuiltInRolePluginUser:    {name: "Plugin User", desc: "List, open and run agent plugins", perm: []string{authz.PermPluginsList, authz.PermPluginsRead, authz.PermPluginsExecute}},
		authz.BuiltInRoleViewer:        {name: "Viewer", desc: "Read-only access to all resources", perm: authz.BuiltInViewerPermissions()},
	}

	return s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := s.LockGlobalAdminGuard(ctx, tx); err != nil {
			return err
		}
		var lookup database.ListRolesByIDOrNameParams
		for id, spec := range builtIns {
			lookup.Ids = append(lookup.Ids, id)
			lookup.Names = append(lookup.Names, spec.name)
		}
		roles, err := tx.ListRolesByIDOrName(ctx, lookup)
		if err != nil {
			return fmt.Errorf("failed to load built-in roles: %w", err)
		}
		stored := make(map[string]database.Role, len(roles))
		for _, role := range roles {
			if _, builtIn := builtIns[role.ID]; builtIn {
				stored[role.ID] = role
				continue
			}
			previousName := role.Name
			role.Name = fmt.Sprintf("%s (%s)", role.Name, role.ID)
			role.UpdatedAt = new(time.Now().UTC())
			if renameErr := tx.SaveRole(ctx, database.SaveRoleParams(role)); renameErr != nil {
				return fmt.Errorf("failed to rename role %s: %w", role.ID, renameErr)
			}
			slog.WarnContext(ctx, "Renamed a role because a built-in role uses its name", "roleId", role.ID, "previousName", previousName, "name", role.Name)
		}
		for id, spec := range builtIns {
			current, exists := stored[id]
			//exhaustruct:enforce
			role := database.Role{
				ID:          id,
				Name:        spec.name,
				Description: new(spec.desc),
				Permissions: spec.perm,
				BuiltIn:     true,
				CreatedAt:   current.CreatedAt,
				UpdatedAt:   current.UpdatedAt,
			}
			if reflect.DeepEqual(role, current) {
				continue
			}
			now := time.Now()
			role.UpdatedAt = new(now.UTC())
			if !exists {
				role.CreatedAt = now
			}
			if saveErr := tx.SaveRole(ctx, database.SaveRoleParams(role)); saveErr != nil {
				return fmt.Errorf("failed to save built-in role %s: %w", id, saveErr)
			}
		}
		return nil
	})
}

func (s *RoleService) BackfillLegacyRoleAssignments(ctx context.Context) error {
	var inserted int
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		claimed, err := kvInternal.NewKVService(&database.DB{Queries: tx}).CreateIfAbsent(ctx, legacyRoleBackfillCompletedKey, time.Now().UTC().Format(time.RFC3339))
		if err != nil {
			return fmt.Errorf("failed to claim legacy role backfill marker: %w", err)
		}
		if !claimed {
			return nil
		}
		users, err := tx.ListUnassignedUserLegacyRoles(ctx)
		if err != nil {
			return fmt.Errorf("failed to read legacy users.roles for backfill: %w", err)
		}
		now := time.Now()
		rows := make([]database.CreateUserAssignmentParams, len(users))
		for i, user := range users {
			//exhaustruct:enforce
			rows[i] = database.CreateUserAssignmentParams{
				ID:            uuid.New().String(),
				UserID:        user.ID,
				RoleID:        kit.Ternary(legacyRolesContainsAdmin(user.Roles), authz.BuiltInRoleAdmin, authz.BuiltInRoleViewer),
				EnvironmentID: nil,
				Source:        RoleAssignmentSourceManual,
				CreatedAt:     now,
				UpdatedAt:     new(now.UTC()),
				ResourceType:  nil,
				ResourceID:    nil,
			}
		}
		if insertErr := tx.InsertRows(ctx, (*database.Queries).CreateUserAssignment, rows); insertErr != nil {
			return fmt.Errorf("failed to backfill assignments: %w", insertErr)
		}
		inserted = len(rows)
		return nil
	})
	if err != nil {
		return err
	}
	if inserted > 0 {
		slog.InfoContext(ctx, "Backfilled legacy users.roles into user_role_assignments", "assignmentCount", inserted)
	}
	return nil
}

func legacyRolesContainsAdmin(raw string) bool {
	var roles []string
	if err := json.Unmarshal([]byte(raw), &roles); err != nil {
		return false
	}
	for _, r := range roles {
		if strings.EqualFold(strings.TrimSpace(r), "admin") {
			return true
		}
	}
	return false
}

func (s *RoleService) AssertGlobalAdminExists(ctx context.Context, tx *database.Queries) error {
	admins, err := GlobalAdminsInDB(ctx, tx, database.ListGlobalGrantsParams{})
	if err != nil {
		return err
	}
	if len(admins) == 0 {
		return common.Classify(common.ErrNoGlobalAdminRemains, errors.New("At least one user must retain a global Admin role assignment")) //nolint:staticcheck // Preserve the existing error message.
	}
	return nil
}

func (s *RoleService) LockGlobalAdminGuard(ctx context.Context, tx *database.Queries) error {
	if s.db.Name() != "postgres" {
		return nil
	}
	if err := tx.LockGlobalAdmins(ctx, globalAdminGuardLockKey); err != nil {
		return fmt.Errorf("failed to lock global admin guard: %w", err)
	}
	return nil
}

func (s *RoleService) ListRoles(ctx context.Context, params pagination.QueryParams) ([]database.Role, pagination.Response, error) {
	var search *string
	if term := strings.TrimSpace(params.Search); term != "" {
		search = new("%" + term + "%")
	}
	offset, limit := params.OffsetLimit()
	roles, err := s.db.ListRoles(ctx, database.ListRolesParams{
		Search:    search,
		SortDesc:  kit.Ternary(params.Order == pagination.SortDesc, params.Sort, ""),
		SortAsc:   kit.Ternary(params.Order == pagination.SortDesc, "", params.Sort),
		PageSize:  kit.Ternary(limit < 0, math.MaxInt64, int64(limit)),
		PageStart: int64(offset),
	})
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to paginate roles: %w", err)
	}
	totalItems := kit.FromPtr(params.KnownTotal)
	if params.NeedsCount() {
		totalItems = int64(len(roles))
		if offset > 0 || len(roles) == limit {
			if totalItems, err = s.db.CountRoles(ctx, search); err != nil {
				return nil, pagination.Response{}, fmt.Errorf("failed to paginate roles: %w", err)
			}
		}
	}
	roles, response := pagination.Page(params.Params, roles, totalItems)
	return roles, response, nil
}

func (s *RoleService) GetRole(ctx context.Context, id string) (*database.Role, error) {
	role, err := s.db.GetRole(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, common.ErrRoleNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load role: %w", err)
	}
	return &role, nil
}

func (s *RoleService) CreateRole(ctx context.Context, name string, description *string, permissions []string) (*database.Role, error) {
	input := types.Role{Name: name, Description: description}
	if err := normalization.Normalize(&input); err != nil {
		return nil, common.Classify(common.ErrValidation, err)
	}
	if input.Name == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("role name is required"))
	}
	if len(permissions) == 0 {
		return nil, common.Classify(common.ErrValidation, errors.New("role requires at least one permission"))
	}
	if err := validatePermissions(permissions); err != nil {
		return nil, err
	}
	now := time.Now()
	//exhaustruct:enforce
	role := database.Role{
		ID:          uuid.New().String(),
		Name:        input.Name,
		Description: input.Description,
		Permissions: authz.ExpandPermissions(permissions),
		BuiltIn:     false,
		CreatedAt:   now,
		UpdatedAt:   new(now.UTC()),
	}
	if err := s.db.SaveRole(ctx, database.SaveRoleParams(role)); err != nil {
		if database.IsDuplicateKeyError(s.db.DB, err) {
			return nil, common.ErrRoleNameTaken
		}
		return nil, fmt.Errorf("failed to create role: %w", err)
	}
	return &role, nil
}

func loadEditableRole(ctx context.Context, tx *database.Queries, id string) (*database.Role, error) {
	role, err := tx.GetRoleForUpdate(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, common.ErrRoleNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load role: %w", err)
	}
	if role.BuiltIn {
		return nil, common.Classify(common.ErrRoleBuiltIn, errors.New("Built-in role cannot be modified")) //nolint:staticcheck // Preserve the existing error message.
	}
	return &role, nil
}

func (s *RoleService) UpdateRole(ctx context.Context, id string, update types.Role, submitted map[string]bool, caller *authz.PermissionSet) (*database.Role, error) {
	var out database.Role
	var affected []string
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := s.LockGlobalAdminGuard(ctx, tx); err != nil {
			return err
		}
		existing, err := loadEditableRole(ctx, tx, id)
		if err != nil {
			return err
		}
		permissions := authz.ExpandPermissions(kit.Ternary(submitted["permissions"], update.Permissions, []string(existing.Permissions)))
		if validateErr := s.ValidatePermissionsAgainstCaller(caller, permissions); validateErr != nil {
			return validateErr
		}
		input := types.Role{
			Name:        kit.Ternary(submitted["name"], update.Name, existing.Name),
			Description: kit.Ternary(submitted["description"], update.Description, existing.Description),
		}
		if normalizeErr := normalization.Normalize(&input); normalizeErr != nil {
			return common.Classify(common.ErrValidation, normalizeErr)
		}
		if len(permissions) == 0 {
			return common.Classify(common.ErrValidation, errors.New("role requires at least one permission"))
		}
		if affected, err = tx.ListRoleUsersForUpdate(ctx, id); err != nil {
			return fmt.Errorf("failed to lock users assigned to role: %w", err)
		}
		//exhaustruct:enforce
		out = database.Role{
			ID:          existing.ID,
			Name:        input.Name,
			Description: input.Description,
			Permissions: permissions,
			BuiltIn:     existing.BuiltIn,
			CreatedAt:   existing.CreatedAt,
			UpdatedAt:   new(time.Now().UTC()),
		}
		if updateErr := tx.SaveRole(ctx, database.SaveRoleParams(out)); updateErr != nil {
			if database.IsDuplicateKeyError(s.db.DB, updateErr) {
				return common.ErrRoleNameTaken
			}
			return fmt.Errorf("failed to update role: %w", updateErr)
		}
		// Narrowing a role can demote every holder, so re-check the global-admin guard.
		if len(affected) == 0 {
			return nil
		}
		return s.AssertGlobalAdminExists(ctx, tx)
	})
	if err != nil {
		return nil, err
	}
	for _, userID := range affected {
		s.InvalidateUser(userID)
	}
	return &out, nil
}

func (s *RoleService) DeleteRole(ctx context.Context, id string) error {
	var affected []string
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := s.LockGlobalAdminGuard(ctx, tx); err != nil {
			return err
		}
		if _, err := loadEditableRole(ctx, tx, id); err != nil {
			return err
		}
		used, err := tx.RoleHasFederatedCredentials(ctx, id)
		if err != nil {
			return fmt.Errorf("failed to check federated credentials for role: %w", err)
		}
		if used {
			return common.ErrRoleUsedByFederatedCredential
		}
		if affected, err = tx.ListRoleUsersForUpdate(ctx, id); err != nil {
			return fmt.Errorf("failed to lock users assigned to role: %w", err)
		}
		if deleteRoleErr := tx.DeleteRole(ctx, id); deleteRoleErr != nil {
			return fmt.Errorf("failed to delete role: %w", deleteRoleErr)
		}
		if len(affected) == 0 {
			return nil
		}
		return s.AssertGlobalAdminExists(ctx, tx)
	})
	if err != nil {
		return err
	}
	// Invalidate after commit so a concurrent cache miss cannot refill stale permissions.
	for _, uid := range affected {
		s.InvalidateUser(uid)
	}
	return nil
}

func (s *RoleService) AssignedUserCounts(ctx context.Context, roleIDs ...string) map[string]int {
	if len(roleIDs) == 0 {
		return nil
	}
	rows, err := s.db.CountRoleUsers(ctx, roleIDs)
	if err != nil {
		slog.ErrorContext(ctx, "failed to count users assigned to roles", "error", err)
		return nil
	}
	counts := make(map[string]int, len(rows))
	for _, row := range rows {
		counts[row.RoleID] = int(row.Count)
	}
	return counts
}

func (s *RoleService) ListUserAssignments(ctx context.Context, userIDs ...string) ([]database.ListUserAssignmentsRow, error) {
	rows, err := s.db.ListUserAssignments(ctx, userIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to list user assignments: %w", err)
	}
	return rows, nil
}

func (s *RoleService) ReplaceUserAssignments(ctx context.Context, userID, source string, desired []database.UserRoleAssignment) error {
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := s.ReplaceUserAssignmentsInDB(ctx, tx, userID, source, desired); err != nil {
			return err
		}
		return s.AssertGlobalAdminExists(ctx, tx)
	})
	if err != nil {
		return err
	}
	s.InvalidateUser(userID)
	return nil
}

func (s *RoleService) ReplaceUserAssignmentsInDB(ctx context.Context, tx *database.Queries, userID, source string, desired []database.UserRoleAssignment) error {
	now := time.Now()
	seen := make(map[string]struct{}, len(desired))
	rows := make([]database.CreateUserAssignmentParams, 0, len(desired))
	for _, a := range desired {
		key := a.RoleID + "\x00" + kit.FromPtr(a.EnvironmentID) + "\x00" + kit.FromPtr(a.ResourceType) + "\x00" + kit.FromPtr(a.ResourceID)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		//exhaustruct:enforce
		rows = append(rows, database.CreateUserAssignmentParams{
			ID:            uuid.New().String(),
			UserID:        userID,
			RoleID:        a.RoleID,
			EnvironmentID: a.EnvironmentID,
			Source:        source,
			CreatedAt:     now,
			UpdatedAt:     new(now.UTC()),
			ResourceType:  a.ResourceType,
			ResourceID:    a.ResourceID,
		})
	}
	if err := s.LockGlobalAdminGuard(ctx, tx); err != nil {
		return err
	}
	// Lock the user row so assignment swaps serialize with user-domain privilege checks.
	if _, err := tx.GetUserIDForUpdate(ctx, userID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return common.ErrUserNotFound
		}
		return fmt.Errorf("failed to lock user for assignment update: %w", err)
	}
	if err := validateAssignmentsExist(ctx, tx, desired); err != nil {
		return err
	}
	if err := tx.DeleteUserAssignments(ctx, database.DeleteUserAssignmentsParams{UserID: userID, Source: source}); err != nil {
		return fmt.Errorf("failed to clear %s assignments: %w", source, err)
	}
	if err := tx.InsertRows(ctx, (*database.Queries).CreateUserAssignment, rows); err != nil {
		return fmt.Errorf("failed to insert %s assignments: %w", source, err)
	}
	return nil
}

func MappedAssignments(mappings []database.OidcRoleMapping, groups []string) []database.UserRoleAssignment {
	members := make(map[string]struct{}, len(groups))
	for _, g := range groups {
		members[g] = struct{}{}
	}
	var desired []database.UserRoleAssignment
	for _, m := range mappings {
		if _, ok := members[m.ClaimValue]; !ok {
			continue
		}
		desired = append(desired, database.UserRoleAssignment{
			RoleID:        m.RoleID,
			EnvironmentID: m.EnvironmentID,
		})
	}
	return desired
}

func validateAssignmentsExist(ctx context.Context, tx *database.Queries, desired []database.UserRoleAssignment) error {
	roleIDSet := make(map[string]struct{}, len(desired))
	envIDSet := make(map[string]struct{}, len(desired))
	for _, a := range desired {
		if err := ValidateResourceScope(a.EnvironmentID, a.ResourceType, a.ResourceID); err != nil {
			return err
		}
		roleIDSet[a.RoleID] = struct{}{}
		if a.EnvironmentID != nil {
			envIDSet[*a.EnvironmentID] = struct{}{}
		}
	}

	return ValidateRoleAndEnvIDsExist(ctx, tx, roleIDSet, envIDSet)
}

func ValidateRoleAndEnvIDsExist(ctx context.Context, tx *database.Queries, roleIDSet, envIDSet map[string]struct{}) error {
	if err := VerifyIDsExist(ctx, tx.FindRoleIDs, roleIDSet, "role"); err != nil {
		return err
	}
	return VerifyIDsExist(ctx, tx.FindEnvironmentIDs, envIDSet, "environment")
}

func ValidateResourceScope(environmentID, resourceType, resourceID *string) error {
	rt := strings.TrimSpace(kit.FromPtr(resourceType))
	rid := strings.TrimSpace(kit.FromPtr(resourceID))
	if rt == "" && rid == "" {
		return nil
	}
	if rt == "" || rid == "" {
		return common.Classify(common.ErrInvalidRoleAssignment, errors.New("invalid role assignment: resourceType and resourceId must both be set"))
	}
	if strings.TrimSpace(kit.FromPtr(environmentID)) == "" {
		return common.Classify(common.ErrInvalidRoleAssignment, errors.New("invalid role assignment: resource-scoped assignments require an environmentId"))
	}
	if !authz.IsKnownResourceType(rt) {
		return common.Classify(common.ErrInvalidRoleAssignment, fmt.Errorf("invalid role assignment: unknown resourceType %q", rt))
	}
	return nil
}

func VerifyIDsExist(ctx context.Context, find func(context.Context, database.IDs) ([]string, error), idSet map[string]struct{}, kind string) error {
	if len(idSet) == 0 {
		return nil
	}
	found, err := find(ctx, slices.Collect(maps.Keys(idSet)))
	if err != nil {
		return fmt.Errorf("failed to verify %s ids: %w", kind, err)
	}
	foundSet := make(map[string]struct{}, len(found))
	for _, id := range found {
		foundSet[id] = struct{}{}
	}
	for id := range idSet {
		if _, ok := foundSet[id]; !ok {
			return common.Classify(common.ErrInvalidRoleAssignment, fmt.Errorf("invalid role assignment: %s %q does not exist", kind, id))
		}
	}
	return nil
}

func GlobalAdminsInDB(ctx context.Context, tx *database.Queries, filter database.ListGlobalGrantsParams) (GlobalAdminSet, error) {
	grants, err := tx.ListGlobalGrants(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("failed to list global role grants for admin count: %w", err)
	}
	roleIDs := make([]string, len(grants))
	for i, grant := range grants {
		roleIDs[i] = grant.RoleID
	}
	permissions, err := loadRolePermissions(ctx, tx, roleIDs)
	if err != nil {
		return nil, err
	}

	permissionsByUser := make(map[string]*authz.PermissionSet, len(grants))
	for _, grant := range grants {
		ps := permissionsByUser[grant.UserID]
		if ps == nil {
			ps = authz.NewPermissionSet()
			permissionsByUser[grant.UserID] = ps
		}
		ps.AddGlobal(permissions[grant.RoleID]...)
	}

	admins := make(GlobalAdminSet)
	for id, ps := range permissionsByUser {
		if ps.IsGlobalAdmin() {
			admins[id] = struct{}{}
		}
	}
	return admins, nil
}

// RefreshUser checks only the changed user while the transaction holds the global admin guard.
func (admins GlobalAdminSet) RefreshUser(ctx context.Context, tx *database.Queries, userID string) error {
	current, err := GlobalAdminsInDB(ctx, tx, database.ListGlobalGrantsParams{UserID: &userID})
	if err != nil {
		return err
	}
	if _, ok := current[userID]; !ok {
		return admins.Remove(userID)
	}
	admins[userID] = struct{}{}
	return nil
}

func (admins GlobalAdminSet) Remove(userID string) error {
	// Rejected changes roll back to a savepoint, so keep the previous set intact.
	if _, ok := admins[userID]; len(admins) == 0 || (ok && len(admins) == 1) {
		return common.ErrNoGlobalAdminRemains
	}
	delete(admins, userID)
	return nil
}

func (s *RoleService) ResolvePermissions(ctx context.Context, userID string) (*authz.PermissionSet, error) {
	sets, err := s.ResolvePermissionsForUsers(ctx, []string{userID})
	return sets[userID], err
}

func (s *RoleService) ResolvePermissionsForUsers(ctx context.Context, userIDs []string) (map[string]*authz.PermissionSet, error) {
	sets := make(map[string]*authz.PermissionSet, len(userIDs))
	var missing []string
	gen := s.userCacheGen.Load()
	for _, id := range userIDs {
		if id == "" {
			sets[id] = authz.NewPermissionSet()
		} else if ps, ok, _ := s.userCache.Get(id); ok {
			sets[id] = ps
		} else {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return sets, nil
	}
	resolved, err := ResolvePermissionsForUsersInDB(ctx, s.db.Queries, missing)
	if err != nil {
		return sets, err
	}
	s.cacheFillMu.Lock()
	defer s.cacheFillMu.Unlock()
	for id, ps := range resolved {
		sets[id] = ps
		if s.userCacheGen.Load() == gen {
			s.userCache.Set(cache.Entry[string, *authz.PermissionSet]{Key: id, Value: ps})
		}
	}
	return sets, nil
}

// ResolvePermissionsForUsersInDB reads current permissions without consulting the role cache.
func ResolvePermissionsForUsersInDB(ctx context.Context, tx *database.Queries, userIDs []string) (map[string]*authz.PermissionSet, error) {
	grants, err := tx.ListUserGrants(ctx, userIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve user permissions: %w", err)
	}
	roleIDs := make([]string, len(grants))
	for i, grant := range grants {
		roleIDs[i] = grant.RoleID
	}
	permissions, err := loadRolePermissions(ctx, tx, roleIDs)
	if err != nil {
		return nil, err
	}
	sets := make(map[string]*authz.PermissionSet, len(userIDs))
	for _, id := range userIDs {
		sets[id] = authz.NewPermissionSet()
	}
	for _, r := range grants {
		ps := sets[r.UserID]
		perms, exists := permissions[r.RoleID]
		if !exists {
			continue
		}
		switch {
		case r.EnvironmentID != nil && r.ResourceType != nil && r.ResourceID != nil && *r.ResourceType != "" && *r.ResourceID != "":
			ps.AddResource(*r.EnvironmentID, *r.ResourceType, *r.ResourceID, perms...)
		case r.EnvironmentID != nil:
			ps.AddEnv(*r.EnvironmentID, perms...)
		default:
			ps.AddGlobal(perms...)
		}
	}
	return sets, nil
}

func loadRolePermissions(ctx context.Context, tx *database.Queries, roleIDs []string) (map[string][]string, error) {
	if len(roleIDs) == 0 {
		return nil, nil
	}
	roles, err := tx.ListRolePermissions(ctx, kit.Unique(roleIDs))
	if err != nil {
		return nil, fmt.Errorf("failed to load role permissions: %w", err)
	}
	permissions := make(map[string][]string, len(roles))
	for _, role := range roles {
		permissions[role.ID] = role.Permissions
	}
	return permissions, nil
}

func (s *RoleService) ResolveExecutionPermissions(ctx context.Context, userID, keyID string) (*authz.PermissionSet, error) {
	if userID == "" {
		return nil, errors.New("requesting user unavailable")
	}
	if _, err := s.db.GetActiveUserID(ctx, database.GetActiveUserIDParams{ID: userID, Disabled: false}); err != nil {
		return nil, fmt.Errorf("failed to load requesting user: %w", err)
	}
	if keyID == "" {
		sets, err := ResolvePermissionsForUsersInDB(ctx, s.db.Queries, []string{userID})
		return sets[userID], err
	}
	key, err := s.db.GetApiKeyAccess(ctx, keyID)
	if err != nil {
		return nil, fmt.Errorf("failed to load requesting API key: %w", err)
	}
	if kit.PointerToOption(key.UserID) != kit.Some(userID) || (key.ExpiresAt != nil && !key.ExpiresAt.After(time.Now())) {
		return nil, errors.New("requesting API key is no longer valid")
	}
	var permissions *authz.PermissionSet
	switch key.Kind {
	case "personal":
		var sets map[string]*authz.PermissionSet
		sets, err = ResolvePermissionsForUsersInDB(ctx, s.db.Queries, []string{userID})
		permissions = sets[userID]
	case "scoped":
		permissions, err = s.resolveApiKeyPermissionsInDB(ctx, keyID, userID)
	default:
		return nil, errors.New("requesting API key kind is invalid")
	}
	if err != nil {
		return nil, err
	}
	if key.EnvironmentID == nil {
		return permissions, nil
	}
	if *key.EnvironmentID == "" {
		return nil, errors.New("requesting API key agent scope is invalid")
	}
	restricted := authz.NewPermissionSet()
	for permission := range permissions.Global {
		restricted.AddEnv(*key.EnvironmentID, permission)
	}
	for permission := range permissions.PerEnv[*key.EnvironmentID] {
		restricted.AddEnv(*key.EnvironmentID, permission)
	}
	for resKey, resPerms := range permissions.PerResource[*key.EnvironmentID] {
		for permission := range resPerms {
			restricted.AddResource(*key.EnvironmentID, resKey.Type, resKey.ID, permission)
		}
	}
	return restricted, nil
}

func (s *RoleService) ResolveApiKeyPermissions(ctx context.Context, apiKeyID string) (*authz.PermissionSet, error) {
	if ps, ok, _ := s.apiKeyCache.Get(apiKeyID); ok {
		return ps, nil
	}
	gen := s.apiKeyCacheGen.Load()
	key, err := s.db.GetApiKeyAccess(ctx, apiKeyID)
	if err != nil {
		return nil, fmt.Errorf("failed to load api key owner: %w", err)
	}
	permissions, err := s.resolveApiKeyPermissionsInDB(ctx, apiKeyID, kit.FromPtr(key.UserID))
	if err != nil {
		return nil, err
	}
	s.cacheFillMu.Lock()
	if s.apiKeyCacheGen.Load() == gen {
		s.apiKeyCache.Set(cache.Entry[string, *authz.PermissionSet]{
			Key:   apiKeyID,
			Value: permissions,
		})
	}
	s.cacheFillMu.Unlock()
	return permissions, nil
}

func (s *RoleService) resolveApiKeyPermissionsInDB(ctx context.Context, apiKeyID, ownerID string) (*authz.PermissionSet, error) {
	if ownerID == "" {
		return authz.NewPermissionSet(), nil
	}
	sets, err := ResolvePermissionsForUsersInDB(ctx, s.db.Queries, []string{ownerID})
	if err != nil {
		return nil, err
	}
	owner := sets[ownerID]
	grants, err := s.db.ListApiKeyPermissions(ctx, apiKeyID)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve api key permissions: %w", err)
	}
	permissions := authz.NewPermissionSet()
	for _, grant := range grants {
		switch {
		case grant.EnvironmentID != nil:
			if owner.Allows(grant.Permission, *grant.EnvironmentID) {
				permissions.AddEnv(*grant.EnvironmentID, grant.Permission)
			}
		case owner.Allows(grant.Permission, ""):
			permissions.AddGlobal(grant.Permission)
		default:
			for envID, envPermissions := range owner.PerEnv {
				if _, ok := envPermissions[grant.Permission]; ok {
					permissions.AddEnv(envID, grant.Permission)
				}
			}
		}
		for envID, resources := range owner.PerResource {
			if kit.PointerToOption(grant.EnvironmentID).OrElse(envID) != envID {
				continue
			}
			for key, resourcePermissions := range resources {
				if _, ok := resourcePermissions[grant.Permission]; ok {
					permissions.AddResource(envID, key.Type, key.ID, grant.Permission)
				}
			}
		}
	}
	return permissions, nil
}

func (s *RoleService) SetApiKeyPermissions(ctx context.Context, apiKeyID string, grants []database.ApiKeyPermission) error {
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		return s.SetApiKeyPermissionsInDB(ctx, tx, apiKeyID, grants)
	})
	if err != nil {
		return err
	}
	s.InvalidateApiKey(apiKeyID)
	return nil
}

func (s *RoleService) SetApiKeyPermissionsInDB(ctx context.Context, tx *database.Queries, apiKeyID string, grants []database.ApiKeyPermission) error {
	now := time.Now()
	rows := make([]database.CreateApiKeyPermissionParams, len(grants))
	for i, grant := range grants {
		//exhaustruct:enforce
		rows[i] = database.CreateApiKeyPermissionParams{
			ID:            uuid.New().String(),
			ApiKeyID:      apiKeyID,
			Permission:    grant.Permission,
			EnvironmentID: grant.EnvironmentID,
			CreatedAt:     now,
			UpdatedAt:     new(now.UTC()),
		}
	}
	if err := tx.DeleteApiKeyPermissions(ctx, apiKeyID); err != nil {
		return fmt.Errorf("failed to clear api key permissions: %w", err)
	}
	if err := tx.InsertRows(ctx, (*database.Queries).CreateApiKeyPermission, rows); err != nil {
		if database.IsForeignKeyError(s.db.DB, err) {
			return common.Classify(common.ErrValidation, errors.New("a permission grant references an agent that does not exist"))
		}
		return fmt.Errorf("failed to insert api key permissions: %w", err)
	}
	return nil
}

func (s *RoleService) ListOidcMappings(ctx context.Context) ([]database.OidcRoleMapping, error) {
	mappings, err := s.db.ListOidcRoleMappings(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list oidc mappings: %w", err)
	}
	return mappings, nil
}

func normalizeOidcMapping(ctx context.Context, tx *database.Queries, mapping types.OidcRoleMapping) (types.OidcRoleMapping, error) {
	normalized := types.OidcRoleMapping{
		ClaimValue:    strings.TrimSpace(mapping.ClaimValue),
		RoleID:        strings.TrimSpace(mapping.RoleID),
		EnvironmentID: mapping.EnvironmentID,
	}
	if normalized.ClaimValue == "" {
		return normalized, common.Classify(common.ErrValidation, errors.New("claim value is required"))
	}
	if normalized.RoleID == "" {
		return normalized, common.Classify(common.ErrValidation, errors.New("role id is required"))
	}
	return normalized, validateAssignmentsExist(ctx, tx, []database.UserRoleAssignment{{RoleID: normalized.RoleID, EnvironmentID: normalized.EnvironmentID}})
}

func (s *RoleService) CreateOidcMapping(ctx context.Context, claimValue, roleID string, environmentID *string) (*database.OidcRoleMapping, error) {
	var mapping database.OidcRoleMapping
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		input, err := normalizeOidcMapping(ctx, tx, types.OidcRoleMapping{ClaimValue: claimValue, RoleID: roleID, EnvironmentID: environmentID})
		if err != nil {
			return err
		}
		now := time.Now()
		//exhaustruct:enforce
		mapping = database.OidcRoleMapping{
			ID:            uuid.New().String(),
			ClaimValue:    input.ClaimValue,
			RoleID:        input.RoleID,
			EnvironmentID: input.EnvironmentID,
			Source:        OidcMappingSourceManual,
			CreatedAt:     now,
			UpdatedAt:     new(now.UTC()),
		}
		if createErr := tx.CreateOidcRoleMapping(ctx, database.CreateOidcRoleMappingParams(mapping)); createErr != nil {
			return fmt.Errorf("failed to create oidc mapping: %w", createErr)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &mapping, nil
}

func loadEditableOidcMapping(ctx context.Context, tx *database.Queries, id string) (*database.OidcRoleMapping, error) {
	existing, err := tx.GetOidcRoleMappingForUpdate(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, common.ErrOidcMappingNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load mapping: %w", err)
	}
	if existing.Source == OidcMappingSourceEnv {
		return nil, common.Classify(common.ErrOidcMappingEnvManaged, errors.New("OIDC role mapping is managed by ARCANE_OIDC_ROLE_MAPPINGS and cannot be edited at runtime"))
	}
	return &existing, nil
}

func (s *RoleService) UpdateOidcMapping(ctx context.Context, id string, update types.OidcRoleMapping, submitted map[string]bool) (*database.OidcRoleMapping, error) {
	var out database.OidcRoleMapping
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		existing, err := loadEditableOidcMapping(ctx, tx, id)
		if err != nil {
			return err
		}
		input, err := normalizeOidcMapping(ctx, tx, types.OidcRoleMapping{
			ClaimValue:    kit.Ternary(submitted["claimValue"], update.ClaimValue, existing.ClaimValue),
			RoleID:        kit.Ternary(submitted["roleId"], update.RoleID, existing.RoleID),
			EnvironmentID: kit.Ternary(submitted["environmentId"], update.EnvironmentID, existing.EnvironmentID),
		})
		if err != nil {
			return err
		}
		//exhaustruct:enforce
		out = database.OidcRoleMapping{
			ID:            existing.ID,
			ClaimValue:    input.ClaimValue,
			RoleID:        input.RoleID,
			EnvironmentID: input.EnvironmentID,
			Source:        existing.Source,
			CreatedAt:     existing.CreatedAt,
			UpdatedAt:     new(time.Now().UTC()),
		}
		//exhaustruct:enforce
		if updateErr := tx.UpdateOidcRoleMapping(ctx, database.UpdateOidcRoleMappingParams{
			ID:            out.ID,
			ClaimValue:    out.ClaimValue,
			RoleID:        out.RoleID,
			EnvironmentID: out.EnvironmentID,
			UpdatedAt:     out.UpdatedAt,
		}); updateErr != nil {
			return fmt.Errorf("failed to update mapping: %w", updateErr)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *RoleService) DeleteOidcMapping(ctx context.Context, id string) error {
	return s.db.InTx(ctx, func(tx *database.Queries) error {
		if _, err := loadEditableOidcMapping(ctx, tx, id); err != nil {
			return err
		}
		if err := tx.DeleteOidcRoleMapping(ctx, id); err != nil {
			return fmt.Errorf("failed to delete mapping: %w", err)
		}
		return nil
	})
}

// Empty rawSpec leaves rows alone; manual rows are never touched.
func (s *RoleService) ReconcileEnvOidcMappings(ctx context.Context, rawSpec string) error {
	rawSpec = strings.TrimSpace(rawSpec)
	if rawSpec == "" {
		return nil
	}
	var specs []types.OidcRoleMappingSpec
	if err := json.Unmarshal([]byte(rawSpec), &specs); err != nil {
		return fmt.Errorf("invalid ARCANE_OIDC_ROLE_MAPPINGS JSON: %w", err)
	}
	now := time.Now()
	roleIDs := make([]string, len(specs))
	rows := make([]database.CreateOidcRoleMappingParams, len(specs))
	for i, sp := range specs {
		if strings.TrimSpace(sp.ClaimValue) == "" {
			return fmt.Errorf("ARCANE_OIDC_ROLE_MAPPINGS[%d]: claimValue is required", i)
		}
		if strings.TrimSpace(sp.RoleID) == "" {
			return fmt.Errorf("ARCANE_OIDC_ROLE_MAPPINGS[%d]: roleId is required", i)
		}
		roleIDs[i] = sp.RoleID
		//exhaustruct:enforce
		rows[i] = database.CreateOidcRoleMappingParams{
			ID:            uuid.New().String(),
			ClaimValue:    sp.ClaimValue,
			RoleID:        sp.RoleID,
			EnvironmentID: sp.EnvironmentID,
			Source:        OidcMappingSourceEnv,
			CreatedAt:     now,
			UpdatedAt:     new(now.UTC()),
		}
	}

	return s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := s.LockGlobalAdminGuard(ctx, tx); err != nil {
			return err
		}
		// Verify roles inside the tx so a concurrent role delete cannot race past it.
		existingIDs, err := tx.FindRoleIDs(ctx, roleIDs)
		if err != nil {
			return fmt.Errorf("ARCANE_OIDC_ROLE_MAPPINGS: failed to verify roles: %w", err)
		}
		for i, sp := range specs {
			if !slices.Contains(existingIDs, sp.RoleID) {
				return fmt.Errorf("ARCANE_OIDC_ROLE_MAPPINGS[%d]: role %q does not exist", i, sp.RoleID)
			}
		}

		if clearErr := tx.DeleteOidcRoleMappingsBySource(ctx, OidcMappingSourceEnv); clearErr != nil {
			return fmt.Errorf("failed to clear env-managed mappings: %w", clearErr)
		}
		if insertErr := tx.InsertRows(ctx, (*database.Queries).CreateOidcRoleMapping, rows); insertErr != nil {
			return fmt.Errorf("failed to insert env-managed mappings: %w", insertErr)
		}
		slog.InfoContext(ctx, "ARCANE_OIDC_ROLE_MAPPINGS reconciled", "envManagedCount", len(rows))
		return nil
	})
}

func (s *RoleService) InvalidateUser(userID string) {
	s.cacheFillMu.Lock()
	defer s.cacheFillMu.Unlock()
	s.userCacheGen.Add(1)
	s.userCache.Delete(userID)
	s.apiKeyCacheGen.Add(1)
	s.apiKeyCache.Purge()
}

func (s *RoleService) Stop() {
	s.userCache.Close()
	s.apiKeyCache.Close()
}

func (s *RoleService) InvalidateApiKey(apiKeyID string) {
	s.cacheFillMu.Lock()
	defer s.cacheFillMu.Unlock()
	s.apiKeyCacheGen.Add(1)
	s.apiKeyCache.Delete(apiKeyID)
}

func validatePermissions(perms []string) error {
	for _, p := range perms {
		if !authz.IsKnownPermission(p) {
			return common.Classify(common.ErrUnknownPermission, errors.New("Unknown permission: "+p))
		}
	}
	return nil
}

func (s *RoleService) ValidatePermissionsAgainstCaller(caller *authz.PermissionSet, desired []string) error {
	if err := validatePermissions(desired); err != nil {
		return err
	}
	return validatePermissionSetAgainstCaller(caller, desired, "")
}

func (s *RoleService) ValidateRoleAssignmentAgainstCaller(ctx context.Context, tx *database.Queries, caller *authz.PermissionSet, roleID string, environmentID *string) error {
	role, err := tx.GetRole(ctx, roleID)
	if errors.Is(err, sql.ErrNoRows) {
		return common.ErrRoleNotFound
	}
	if err != nil {
		return fmt.Errorf("failed to load role: %w", err)
	}

	desired := []string(role.Permissions)
	if validatePermissionsErr := validatePermissions(desired); validatePermissionsErr != nil {
		return validatePermissionsErr
	}
	return validatePermissionSetAgainstCaller(caller, desired, kit.FromPtr(environmentID))
}

func validatePermissionSetAgainstCaller(caller *authz.PermissionSet, desired []string, environmentID string) error {
	if caller == nil {
		if len(desired) == 0 {
			return nil
		}
		return common.Classify(common.ErrRolePermissionEscalation, errors.New("cannot grant a permission you do not hold: "+desired[0]))
	}
	if caller.Sudo {
		return nil
	}
	for _, p := range desired {
		if !caller.Allows(p, environmentID) {
			return common.Classify(common.ErrRolePermissionEscalation, errors.New("cannot grant a permission you do not hold: "+

				p))
		}
	}
	return nil
}

func (s *RoleService) RegisterPluginPermissions(id, name string, methods []string) {
	key := "plugin:" + id
	requires := authz.ExpandPermissions([]string{authz.PermPluginsExecute})
	actions := make([]types.PermissionAction, len(methods))
	for i, method := range methods {
		//exhaustruct:enforce
		actions[i] = types.PermissionAction{
			Key:         method,
			Label:       method,
			Description: "",
			Permission:  key + ":" + method,
			Requires:    requires,
		}
	}
	s.manifestMu.Lock()
	defer s.manifestMu.Unlock()
	//exhaustruct:enforce
	s.manifest.Resources = append(s.manifest.Resources, types.PermissionResource{
		Key:         key,
		Label:       name,
		Description: "",
		Scope:       authz.PermissionScopeEnv,
		Actions:     actions,
	})
	s.manifestETag = manifestETag(s.manifest)
}

func (s *RoleService) UnregisterPluginPermissions(id string) {
	s.manifestMu.Lock()
	defer s.manifestMu.Unlock()
	s.manifest.Resources = slices.DeleteFunc(slices.Clone(s.manifest.Resources), func(resource types.PermissionResource) bool {
		return resource.Key == "plugin:"+id
	})
	s.manifestETag = manifestETag(s.manifest)
}

func (s *RoleService) PermissionsManifest() (types.PermissionsManifest, string) {
	s.manifestMu.RLock()
	defer s.manifestMu.RUnlock()
	return s.manifest, s.manifestETag
}

func BuildPermissionsManifest() types.PermissionsManifest {
	catalog := authz.PermissionCatalog()
	resources := make([]types.PermissionResource, len(catalog))
	for i, resource := range catalog {
		actions := make([]types.PermissionAction, len(resource.Actions))
		for j, action := range resource.Actions {
			actions[j] = types.PermissionAction{
				Key:         action.Key,
				Permission:  action.Permission,
				Label:       action.Label,
				Description: action.Description,
				Requires: slices.DeleteFunc(authz.ExpandPermissions([]string{action.Permission}), func(permission string) bool {
					return permission == action.Permission
				}),
			}
		}
		resources[i] = types.PermissionResource{
			Key:         resource.Key,
			Label:       resource.Label,
			Description: resource.Description,
			Scope:       resource.Scope,
			Actions:     actions,
		}
	}
	return types.PermissionsManifest{
		Resources:      resources,
		AccessSurfaces: buildAccessSurfaceManifest(),
		Presets: []types.PermissionPreset{
			{
				Key:         "editor",
				Label:       "All permissions (non-admin)",
				Description: "Matches the built-in Editor permission set.",
				Permissions: authz.BuiltInEditorPermissions(),
			},
			{
				Key:         "global-admin",
				Label:       "Global Admin",
				Description: "Select every permission in the manifest.",
				Permissions: authz.AllPermissions(),
			},
		},
	}
}

func buildAccessSurfaceManifest() []types.AccessSurface {
	surfaces := authz.AccessSurfaces()
	out := make([]types.AccessSurface, len(surfaces))
	for i, surface := range surfaces {
		out[i] = types.AccessSurface{
			ID:            surface.ID,
			Kind:          surface.Kind,
			URL:           surface.URL,
			Label:         surface.Label,
			AccessMode:    surface.AccessMode,
			MatchMode:     surface.MatchMode,
			ScopeMode:     surface.ScopeMode,
			Permissions:   append([]string(nil), surface.Permissions...),
			Children:      append([]string(nil), surface.Children...),
			FallbackOrder: surface.FallbackOrder,
		}
	}
	return out
}
