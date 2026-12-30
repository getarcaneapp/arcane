package role

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	kit "kit.getarcane.app"
	"kit.getarcane.app/cache"
	"kit.getarcane.app/normalization"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/sqlite"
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

	return s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for id, spec := range builtIns {
			role := Role{
				ID:          id,
				Name:        spec.name,
				Description: new(spec.desc),
				Permissions: database.StringSlice(spec.perm),
				BuiltIn:     true,
			}
			if err := tx.Save(&role).Error; err != nil {
				return fmt.Errorf("failed to upsert built-in role %s: %w", id, err)
			}
		}
		return nil
	})
}

func (s *RoleService) BackfillLegacyRoleAssignments(ctx context.Context) error {
	migrator := s.db.WithContext(ctx).Migrator()
	if !migrator.HasColumn("users", "roles") {
		return nil
	}

	type legacyUser struct {
		ID    string `gorm:"column:id"`
		Roles string `gorm:"column:roles"`
	}

	var inserted int64
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		claimed, err := kvInternal.NewKVService(&database.DB{DB: tx, Queries: database.New(tx.Statement.ConnPool)}).CreateIfAbsent(ctx, legacyRoleBackfillCompletedKey, time.Now().UTC().Format(time.RFC3339))
		if err != nil {
			return fmt.Errorf("failed to claim legacy role backfill marker: %w", err)
		}
		if !claimed {
			return nil
		}
		var rows []legacyUser
		if loadLegacyUsersErr := tx.Table("users").Select("id, roles").
			Where("NOT EXISTS (SELECT 1 FROM user_role_assignments ura WHERE ura.user_id = users.id)").
			Scan(&rows).Error; loadLegacyUsersErr != nil {
			return fmt.Errorf("failed to read legacy users.roles for backfill: %w", loadLegacyUsersErr)
		}
		for _, u := range rows {
			roleID := kit.Ternary(legacyRolesContainsAdmin(u.Roles), authz.BuiltInRoleAdmin, authz.BuiltInRoleViewer)
			assignment := UserRoleAssignment{
				UserID: u.ID,
				RoleID: roleID,
				Source: RoleAssignmentSourceManual,
			}
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&assignment)
			if result.Error != nil {
				return fmt.Errorf("failed to backfill assignment for user %s: %w", u.ID, result.Error)
			}
			inserted += result.RowsAffected
		}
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

func (s *RoleService) AssertGlobalAdminExists(ctx context.Context, tx *gorm.DB) error {
	count, err := s.CountGlobalAdmins(ctx, tx, "")
	if err != nil {
		return err
	}
	if count == 0 {
		return common.Classify(common.ErrNoGlobalAdminRemains, errors.New("At least one user must retain a global Admin role assignment")) //nolint:staticcheck // Preserve the existing error message.
	}
	return nil
}

func (s *RoleService) LockGlobalAdminGuard(tx *gorm.DB) error {
	if tx.Name() != "postgres" {
		return nil
	}
	if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", globalAdminGuardLockKey).Error; err != nil {
		return fmt.Errorf("failed to lock global admin guard: %w", err)
	}
	return nil
}

func (s *RoleService) ListRoles(ctx context.Context, params pagination.QueryParams) ([]Role, pagination.Response, error) {
	var roles []Role
	query := s.db.WithContext(ctx).Model(&Role{})

	if term := strings.TrimSpace(params.Search); term != "" {
		pattern := "%" + term + "%"
		query = query.Where("name LIKE ? OR COALESCE(description, '') LIKE ?", pattern, pattern)
	}

	resp, err := pagination.PaginateAndSortDB(params, query, &roles)
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to paginate roles: %w", err)
	}
	return roles, resp, nil
}

func (s *RoleService) ListAllRoles(ctx context.Context) ([]Role, error) {
	var roles []Role
	if err := s.db.WithContext(ctx).Order("name").Find(&roles).Error; err != nil {
		return nil, fmt.Errorf("failed to list roles: %w", err)
	}
	return roles, nil
}

func (s *RoleService) GetRole(ctx context.Context, id string) (*Role, error) {
	return sqlite.FirstWhere[Role](ctx, s.db.DB, common.Classify(common.ErrRoleNotFound, errors.New("Role not found")), "id = ?", id)
}

func (s *RoleService) CreateRole(ctx context.Context, name string, description *string, permissions []string) (*Role, error) {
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
	role := &Role{
		Name:        input.Name,
		Description: input.Description,
		Permissions: database.StringSlice(authz.ExpandPermissions(permissions)),
		BuiltIn:     false,
	}
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var conflict int64
		if err := tx.Model(&Role{}).Where("name = ?", input.Name).Count(&conflict).Error; err != nil {
			return fmt.Errorf("failed to check role name uniqueness: %w", err)
		}
		if conflict > 0 {
			return common.Classify(common.ErrRoleNameTaken, errors.New("Role name already in use"))
		}
		return tx.Create(role).Error
	})
	if err != nil {
		return nil, err
	}
	return role, nil
}

func assignedUsers(db *gorm.DB, roleIDs []string) *gorm.DB {
	return db.Table(`(
		SELECT role_id, user_id FROM user_role_assignments WHERE role_id IN ?
		UNION
		SELECT gra.role_id, gm.user_id FROM group_role_assignments gra
		JOIN group_members gm ON gm.group_id = gra.group_id
		WHERE gra.role_id IN ?
	) AS assigned_users`, roleIDs, roleIDs)
}

func lockAssignedUserRows(tx *gorm.DB, roleID string) ([]string, error) {
	var ids []string
	if err := assignedUsers(tx, []string{roleID}).Pluck("user_id", &ids).Error; err != nil {
		return nil, fmt.Errorf("failed to list users assigned to role: %w", err)
	}
	if len(ids) == 0 {
		return ids, nil
	}
	var locked []string
	if err := tx.Table("users").
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id IN ?", ids).
		Order("id").
		Pluck("id", &locked).Error; err != nil {
		return nil, fmt.Errorf("failed to lock users assigned to role: %w", err)
	}
	return ids, nil
}

func (s *RoleService) UpdateRole(ctx context.Context, id, name string, description *string, permissions []string) (*Role, error) {
	input := types.Role{Name: name, Description: description}
	if err := normalization.Normalize(&input); err != nil {
		return nil, common.Classify(common.ErrValidation, err)
	}
	if len(permissions) == 0 {
		return nil, common.Classify(common.ErrValidation, errors.New("role requires at least one permission"))
	}
	if err := validatePermissions(permissions); err != nil {
		return nil, err
	}
	var out Role
	var affected []string
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.LockGlobalAdminGuard(tx); err != nil {
			return err
		}
		var existing Role
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.Classify(common.ErrRoleNotFound, errors.New("Role not found"))
			}
			return fmt.Errorf("failed to load role: %w", err)
		}
		if existing.BuiltIn {
			return common.Classify(common.ErrRoleBuiltIn, errors.New("Built-in role cannot be modified")) //nolint:staticcheck // Preserve the existing error message.
		}
		if input.Name != existing.Name {
			var conflict int64
			if err := tx.Model(&Role{}).Where("name = ? AND id <> ?", input.Name, id).Count(&conflict).Error; err != nil {
				return fmt.Errorf("failed to check role name uniqueness: %w", err)
			}
			if conflict > 0 {
				return common.Classify(common.ErrRoleNameTaken, errors.New("Role name already in use"))
			}
		}
		ids, err := lockAssignedUserRows(tx, id)
		if err != nil {
			return err
		}
		affected = ids
		existing.Name = input.Name
		existing.Description = input.Description
		existing.Permissions = authz.ExpandPermissions(permissions)
		if updateRoleErr := tx.Save(&existing).Error; updateRoleErr != nil {
			return fmt.Errorf("failed to update role: %w", updateRoleErr)
		}
		out = existing
		// Narrowing a role can demote every holder, so re-check the global-admin guard.
		if len(ids) == 0 {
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
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.LockGlobalAdminGuard(tx); err != nil {
			return err
		}
		var existing Role
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.Classify(common.ErrRoleNotFound, errors.New("Role not found"))
			}
			return fmt.Errorf("failed to load role: %w", err)
		}
		if existing.BuiltIn {
			return common.Classify(common.ErrRoleBuiltIn, errors.New("Built-in role cannot be modified")) //nolint:staticcheck // Preserve the existing error message.
		}

		var federatedCredentialCount int64
		if countErr := tx.Table("federated_credentials").Where("role_id = ?", id).Count(&federatedCredentialCount).Error; countErr != nil {
			return fmt.Errorf("failed to check federated credentials for role: %w", countErr)
		}
		if federatedCredentialCount > 0 {
			return common.ErrRoleUsedByFederatedCredential
		}

		ids, err := lockAssignedUserRows(tx, id)
		if err != nil {
			return err
		}
		affected = ids
		if deleteRoleErr := tx.Delete(&Role{}, "id = ?", id).Error; deleteRoleErr != nil {
			return fmt.Errorf("failed to delete role: %w", deleteRoleErr)
		}
		if len(ids) == 0 {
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
	var rows []struct {
		RoleID string
		Count  int
	}
	if err := assignedUsers(s.db.WithContext(ctx), roleIDs).
		Select("role_id, COUNT(*) AS count").Group("role_id").Scan(&rows).Error; err != nil {
		slog.ErrorContext(ctx, "failed to count users assigned to roles", "error", err)
		return nil
	}
	counts := make(map[string]int, len(rows))
	for _, row := range rows {
		counts[row.RoleID] = row.Count
	}
	return counts
}

func (s *RoleService) ListUserAssignments(ctx context.Context, userIDs ...string) ([]UserRoleAssignment, error) {
	var out []UserRoleAssignment
	if err := s.db.WithContext(ctx).
		Preload("Role").
		Where("user_id IN ?", userIDs).
		Order("source ASC, role_id ASC").
		Find(&out).Error; err != nil {
		return nil, fmt.Errorf("failed to list user assignments: %w", err)
	}
	return out, nil
}

func (s *RoleService) ReplaceUserAssignments(ctx context.Context, userID, source string, desired []UserRoleAssignment) error {
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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

func (s *RoleService) ReplaceUserAssignmentsInDB(ctx context.Context, tx *gorm.DB, userID, source string, desired []UserRoleAssignment) error {
	seen := make(map[string]struct{}, len(desired))
	desired = slices.DeleteFunc(desired, func(a UserRoleAssignment) bool {
		key := a.RoleID + "\x00" + kit.FromPtr(a.EnvironmentID) + "\x00" + kit.FromPtr(a.ResourceType) + "\x00" + kit.FromPtr(a.ResourceID)
		if _, dup := seen[key]; dup {
			return true
		}
		seen[key] = struct{}{}
		return false
	})
	for i := range desired {
		desired[i].UserID = userID
		desired[i].Source = source
	}
	tx = tx.WithContext(ctx)
	if err := s.LockGlobalAdminGuard(tx); err != nil {
		return err
	}
	// Lock the user row so assignment swaps serialize with user-domain privilege checks.
	var locked struct{ ID string }
	if err := tx.Table("users").
		Select("id").
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", userID).
		Take(&locked).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return common.ErrUserNotFound
		}
		return fmt.Errorf("failed to lock user for assignment update: %w", err)
	}
	if err := validateAssignmentsExist(tx, desired); err != nil {
		return err
	}
	if err := tx.Where("user_id = ? AND source = ?", userID, source).
		Delete(&UserRoleAssignment{}).Error; err != nil {
		return fmt.Errorf("failed to clear %s assignments: %w", source, err)
	}
	if len(desired) == 0 {
		return nil
	}
	if err := tx.CreateInBatches(&desired, 500).Error; err != nil {
		return fmt.Errorf("failed to insert %s assignments: %w", source, err)
	}
	return nil
}

func MappedAssignments(mappings []OidcRoleMapping, groups []string) []UserRoleAssignment {
	members := make(map[string]struct{}, len(groups))
	for _, g := range groups {
		members[g] = struct{}{}
	}
	var desired []UserRoleAssignment
	for _, m := range mappings {
		if _, ok := members[m.ClaimValue]; !ok {
			continue
		}
		desired = append(desired, UserRoleAssignment{
			RoleID:        m.RoleID,
			EnvironmentID: m.EnvironmentID,
		})
	}
	return desired
}

func validateAssignmentsExist(tx *gorm.DB, desired []UserRoleAssignment) error {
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

	return ValidateRoleAndEnvIDsExist(tx, roleIDSet, envIDSet)
}

func ValidateRoleAndEnvIDsExist(tx *gorm.DB, roleIDSet, envIDSet map[string]struct{}) error {
	if err := VerifyIDsExist(tx.Model(&Role{}), roleIDSet, "role"); err != nil {
		return err
	}
	return VerifyIDsExist(tx.Table("environments"), envIDSet, "environment")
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

func VerifyIDsExist(query *gorm.DB, idSet map[string]struct{}, kind string) error {
	if len(idSet) == 0 {
		return nil
	}
	var found []string
	if err := query.Where("id IN ?", slices.Collect(maps.Keys(idSet))).Pluck("id", &found).Error; err != nil {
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

func (s *RoleService) CountGlobalAdmins(ctx context.Context, tx *gorm.DB, excludedUserID string) (int, error) {
	if strings.TrimSpace(excludedUserID) != "" {
		tx = tx.Where("u.id <> ?", excludedUserID)
	}
	admins, err := GlobalAdminsInDB(ctx, tx)
	return len(admins), err
}

func GlobalAdminsInDB(ctx context.Context, tx *gorm.DB) (GlobalAdminSet, error) {
	type globalPermissionRow struct {
		UserID      string `gorm:"column:user_id"`
		Permissions string `gorm:"column:permissions"`
	}

	var rows []globalPermissionRow
	if err := tx.WithContext(ctx).Table(`(
		SELECT user_id, role_id FROM user_role_assignments WHERE environment_id IS NULL
		UNION ALL
		SELECT gm.user_id, gra.role_id FROM group_members gm
		JOIN group_role_assignments gra ON gra.group_id = gm.group_id
		WHERE gra.environment_id IS NULL
	) AS assignments`).
		Select("u.id AS user_id, r.permissions AS permissions").
		Joins("JOIN users AS u ON u.id = assignments.user_id").
		Joins("JOIN roles AS r ON r.id = assignments.role_id").
		Where("u.is_service_account = ? AND u.disabled = ?", false, false).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to list global role permissions for admin count: %w", err)
	}

	permissionsByUser := make(map[string]*authz.PermissionSet, len(rows))
	decoded := make(map[string][]string)
	for _, r := range rows {
		ps := permissionsByUser[r.UserID]
		if ps == nil {
			ps = authz.NewPermissionSet()
			permissionsByUser[r.UserID] = ps
		}
		perms, ok := decoded[r.Permissions]
		if !ok {
			var err error
			if perms, err = decodePermissionsJSON(r.Permissions); err != nil {
				return nil, fmt.Errorf("failed to decode role permissions: %w", err)
			}
			decoded[r.Permissions] = perms
		}
		ps.AddGlobal(perms...)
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
func (admins GlobalAdminSet) RefreshUser(ctx context.Context, tx *gorm.DB, userID string) error {
	current, err := GlobalAdminsInDB(ctx, tx.Where("u.id = ?", userID))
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
	resolved, err := ResolvePermissionsForUsersInDB(s.db.WithContext(ctx), missing)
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

func (s *RoleService) ResolveUserPermissionsInDB(ctx context.Context, tx *gorm.DB, userID string) (*authz.PermissionSet, error) {
	sets, err := ResolvePermissionsForUsersInDB(tx.WithContext(ctx), []string{userID})
	return sets[userID], err
}

// ResolvePermissionsForUsersInDB reads current permissions without consulting the role cache.
func ResolvePermissionsForUsersInDB(tx *gorm.DB, userIDs []string) (map[string]*authz.PermissionSet, error) {
	// Scan permissions as a raw string; GORM cannot wire StringSlice on anonymous structs.
	type row struct {
		UserID        string
		EnvironmentID *string `gorm:"column:environment_id"`
		ResourceType  *string `gorm:"column:resource_type"`
		ResourceID    *string `gorm:"column:resource_id"`
		Permissions   string  `gorm:"column:permissions"`
	}
	var rows []row
	if err := tx.Table("user_role_assignments AS ura").
		Select("ura.user_id, r.permissions, ura.environment_id, ura.resource_type, ura.resource_id").
		Joins("INNER JOIN roles r ON r.id = ura.role_id").
		Where("ura.user_id IN ?", userIDs).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to resolve user permissions: %w", err)
	}
	var groupRows []row
	if err := tx.Table("group_members AS gm").
		Select("gm.user_id, r.permissions, gra.environment_id, gra.resource_type, gra.resource_id").
		Joins("INNER JOIN group_role_assignments gra ON gra.group_id = gm.group_id").
		Joins("INNER JOIN roles r ON r.id = gra.role_id").
		Where("gm.user_id IN ?", userIDs).
		Scan(&groupRows).Error; err != nil {
		return nil, fmt.Errorf("failed to resolve group permissions: %w", err)
	}
	rows = append(rows, groupRows...)
	sets := make(map[string]*authz.PermissionSet, len(userIDs))
	for _, id := range userIDs {
		sets[id] = authz.NewPermissionSet()
	}
	decoded := make(map[string][]string)
	for _, r := range rows {
		ps := sets[r.UserID]
		perms, ok := decoded[r.Permissions]
		if !ok {
			var err error
			if perms, err = decodePermissionsJSON(r.Permissions); err != nil {
				return nil, fmt.Errorf("failed to decode role permissions: %w", err)
			}
			decoded[r.Permissions] = perms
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

func decodePermissionsJSON(raw string) ([]string, error) {
	if raw == "" || raw == "[]" {
		return nil, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *RoleService) ResolveExecutionPermissions(ctx context.Context, userID, keyID string) (*authz.PermissionSet, error) {
	if userID == "" {
		return nil, errors.New("requesting user unavailable")
	}
	db := s.db.WithContext(ctx)
	var user struct{ ID string }
	if err := db.Table("users").Select("id").Where("id = ? AND disabled = ?", userID, false).Take(&user).Error; err != nil {
		return nil, fmt.Errorf("failed to load requesting user: %w", err)
	}
	if keyID == "" {
		return s.ResolveUserPermissionsInDB(ctx, db, userID)
	}
	var key struct {
		UserID        *string
		EnvironmentID *string
		ExpiresAt     *time.Time
		ID            string
		Kind          string
	}
	if err := db.Table("api_keys").Select("id, kind, user_id, environment_id, expires_at").Where("id = ?", keyID).Take(&key).Error; err != nil {
		return nil, fmt.Errorf("failed to load requesting API key: %w", err)
	}
	if kit.PointerToOption(key.UserID) != kit.Some(userID) || (key.ExpiresAt != nil && !key.ExpiresAt.After(time.Now())) {
		return nil, errors.New("requesting API key is no longer valid")
	}
	var permissions *authz.PermissionSet
	var err error
	switch key.Kind {
	case "personal":
		permissions, err = s.ResolveUserPermissionsInDB(ctx, db, userID)
	case "scoped":
		permissions, err = s.resolveApiKeyPermissionsInDB(ctx, db, keyID)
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
	permissions, err := s.resolveApiKeyPermissionsInDB(ctx, s.db.WithContext(ctx), apiKeyID)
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

func (s *RoleService) resolveApiKeyPermissionsInDB(ctx context.Context, db *gorm.DB, apiKeyID string) (*authz.PermissionSet, error) {
	var key struct{ UserID *string }
	if err := db.Table("api_keys").Select("user_id").Where("id = ?", apiKeyID).Take(&key).Error; err != nil {
		return nil, fmt.Errorf("failed to load api key owner: %w", err)
	}
	if kit.FromPtr(key.UserID) == "" {
		return authz.NewPermissionSet(), nil
	}
	owner, err := s.ResolveUserPermissionsInDB(ctx, db, *key.UserID)
	if err != nil {
		return nil, err
	}
	var grants []ApiKeyPermission
	if findGrantsErr := db.Where("api_key_id = ?", apiKeyID).Find(&grants).Error; findGrantsErr != nil {
		return nil, fmt.Errorf("failed to resolve api key permissions: %w", findGrantsErr)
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

func (s *RoleService) SetApiKeyPermissions(ctx context.Context, apiKeyID string, grants []ApiKeyPermission) error {
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return s.SetApiKeyPermissionsInDB(ctx, tx, apiKeyID, grants)
	})
	if err != nil {
		return err
	}
	s.InvalidateApiKey(apiKeyID)
	return nil
}

func (s *RoleService) SetApiKeyPermissionsInDB(ctx context.Context, tx *gorm.DB, apiKeyID string, grants []ApiKeyPermission) error {
	for i := range grants {
		grants[i].ApiKeyID = apiKeyID
	}
	if err := tx.WithContext(ctx).Where("api_key_id = ?", apiKeyID).Delete(&ApiKeyPermission{}).Error; err != nil {
		return fmt.Errorf("failed to clear api key permissions: %w", err)
	}
	if len(grants) > 0 {
		if err := tx.WithContext(ctx).Create(&grants).Error; err != nil {
			if database.IsForeignKeyError(tx, err) {
				return common.Classify(common.ErrValidation, errors.New("a permission grant references an agent that does not exist"))
			}
			return fmt.Errorf("failed to insert api key permissions: %w", err)
		}
	}
	return nil
}

func (s *RoleService) ListOidcMappings(ctx context.Context) ([]OidcRoleMapping, error) {
	var out []OidcRoleMapping
	if err := s.db.WithContext(ctx).Order("claim_value, role_id").Find(&out).Error; err != nil {
		return nil, fmt.Errorf("failed to list oidc mappings: %w", err)
	}
	return out, nil
}

func (s *RoleService) GetOidcMapping(ctx context.Context, id string) (*OidcRoleMapping, error) {
	return sqlite.FirstWhere[OidcRoleMapping](ctx, s.db.DB, common.Classify(common.ErrOidcMappingNotFound, errors.New("OIDC role mapping not found")), "id = ?", id)
}

func (s *RoleService) CreateOidcMapping(ctx context.Context, claimValue, roleID string, environmentID *string) (*OidcRoleMapping, error) {
	claimValue = strings.TrimSpace(claimValue)
	roleID = strings.TrimSpace(roleID)
	if claimValue == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("claim value is required"))
	}
	if roleID == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("role id is required"))
	}
	var mapping OidcRoleMapping
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := validateAssignmentsExist(tx, []UserRoleAssignment{{RoleID: roleID, EnvironmentID: environmentID}}); err != nil {
			return err
		}
		mapping = OidcRoleMapping{
			ClaimValue:    claimValue,
			RoleID:        roleID,
			EnvironmentID: environmentID,
			Source:        OidcMappingSourceManual,
		}
		if err := tx.Create(&mapping).Error; err != nil {
			return fmt.Errorf("failed to create oidc mapping: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &mapping, nil
}

func loadEditableOidcMapping(tx *gorm.DB, id string) (*OidcRoleMapping, error) {
	var existing OidcRoleMapping
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&existing).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, common.Classify(common.ErrOidcMappingNotFound, errors.New("OIDC role mapping not found"))
		}
		return nil, fmt.Errorf("failed to load mapping: %w", err)
	}
	if existing.Source == OidcMappingSourceEnv {
		return nil, common.Classify(common.ErrOidcMappingEnvManaged, errors.New("OIDC role mapping is managed by ARCANE_OIDC_ROLE_MAPPINGS and cannot be edited at runtime"))
	}
	return &existing, nil
}

func (s *RoleService) UpdateOidcMapping(ctx context.Context, id, claimValue, roleID string, environmentID *string) (*OidcRoleMapping, error) {
	claimValue = strings.TrimSpace(claimValue)
	roleID = strings.TrimSpace(roleID)
	if claimValue == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("claim value is required"))
	}
	if roleID == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("role id is required"))
	}
	var out OidcRoleMapping
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		existing, err := loadEditableOidcMapping(tx, id)
		if err != nil {
			return err
		}
		if validateErr := validateAssignmentsExist(tx, []UserRoleAssignment{{RoleID: roleID, EnvironmentID: environmentID}}); validateErr != nil {
			return validateErr
		}
		existing.ClaimValue = claimValue
		existing.RoleID = roleID
		existing.EnvironmentID = environmentID
		if saveErr := tx.Save(existing).Error; saveErr != nil {
			return fmt.Errorf("failed to update mapping: %w", saveErr)
		}
		out = *existing
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *RoleService) DeleteOidcMapping(ctx context.Context, id string) error {
	return s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := loadEditableOidcMapping(tx, id); err != nil {
			return err
		}
		if err := tx.Delete(&OidcRoleMapping{}, "id = ?", id).Error; err != nil {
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
	for i, sp := range specs {
		if strings.TrimSpace(sp.ClaimValue) == "" {
			return fmt.Errorf("ARCANE_OIDC_ROLE_MAPPINGS[%d]: claimValue is required", i)
		}
		if strings.TrimSpace(sp.RoleID) == "" {
			return fmt.Errorf("ARCANE_OIDC_ROLE_MAPPINGS[%d]: roleId is required", i)
		}
	}

	return s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Verify roles inside the tx so a concurrent role delete cannot race past it.
		roleIDs := make([]string, 0, len(specs))
		for _, sp := range specs {
			roleIDs = append(roleIDs, sp.RoleID)
		}
		var existingIDs []string
		if err := tx.Model(&Role{}).Where("id IN ?", roleIDs).Pluck("id", &existingIDs).Error; err != nil {
			return fmt.Errorf("ARCANE_OIDC_ROLE_MAPPINGS: failed to verify roles: %w", err)
		}
		for i, sp := range specs {
			if !slices.Contains(existingIDs, sp.RoleID) {
				return fmt.Errorf("ARCANE_OIDC_ROLE_MAPPINGS[%d]: role %q does not exist", i, sp.RoleID)
			}
		}

		if err := tx.Where("source = ?", OidcMappingSourceEnv).Delete(&OidcRoleMapping{}).Error; err != nil {
			return fmt.Errorf("failed to clear env-managed mappings: %w", err)
		}
		if len(specs) == 0 {
			slog.InfoContext(ctx, "ARCANE_OIDC_ROLE_MAPPINGS reconciled (empty)", "envManagedCount", 0)
			return nil
		}
		rows := make([]OidcRoleMapping, len(specs))
		for i, sp := range specs {
			rows[i] = OidcRoleMapping{
				ClaimValue:    sp.ClaimValue,
				RoleID:        sp.RoleID,
				EnvironmentID: sp.EnvironmentID,
				Source:        OidcMappingSourceEnv,
			}
		}
		if err := tx.Create(&rows).Error; err != nil {
			return fmt.Errorf("failed to insert env-managed mappings: %w", err)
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

func (s *RoleService) ValidateRoleAssignmentAgainstCaller(ctx context.Context, caller *authz.PermissionSet, roleID string, environmentID *string) error {
	role, err := s.GetRole(ctx, roleID)
	if err != nil {
		return err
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
