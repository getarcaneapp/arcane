package group

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	kit "kit.getarcane.app"
	"kit.getarcane.app/normalization"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/sqlite"
	"getarcane.dev/types/v3"
)

type (
	GroupService struct {
		db          *database.DB
		roleService *roleInternal.RoleService
	}

	GroupCounts struct {
		GroupID             string
		MemberCount         int
		RoleAssignmentCount int
	}

	GroupMemberDetail struct {
		CreatedAt   time.Time `gorm:"column:created_at"`
		DisplayName *string   `gorm:"column:display_name"`
		Email       *string   `gorm:"column:email"`
		ID          string    `gorm:"column:id"`
		GroupID     string    `gorm:"column:group_id"`
		UserID      string    `gorm:"column:user_id"`
		Username    string    `gorm:"column:username"`
		Source      string    `gorm:"column:source"`
	}

	GroupMutation struct {
		Description     *string
		MemberUserIDs   *[]string
		RoleAssignments *[]GroupRoleAssignment
		Name            string
	}

	ProvisionedGroup struct {
		ExternalID    string
		Name          string
		MemberUserIDs []string
	}

	MembershipSync struct {
		ClaimGroups map[string][]string
		UserID      string
		Source      string
		Claims      []string
	}
)

func NewGroupService(db *database.DB, roleService *roleInternal.RoleService) *GroupService {
	return &GroupService{
		db:          db,
		roleService: roleService,
	}
}

func (s *GroupService) ListGroups(ctx context.Context, params pagination.QueryParams) ([]Group, pagination.Response, error) {
	var groups []Group
	query := s.db.WithContext(ctx).Model(&Group{})

	if term := strings.TrimSpace(params.Search); term != "" {
		pattern := "%" + term + "%"
		query = query.Where("name LIKE ? OR COALESCE(description, '') LIKE ?", pattern, pattern)
	}

	resp, err := pagination.PaginateAndSortDB(params, query, &groups)
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to paginate groups: %w", err)
	}
	return groups, resp, nil
}

func (s *GroupService) GetGroup(ctx context.Context, id string) (*Group, error) {
	return sqlite.FirstWhere[Group](ctx, s.db.DB, common.Classify(common.ErrGroupNotFound, errors.New("Group not found")), "id = ?", id)
}

func (s *GroupService) CreateGroup(ctx context.Context, opts GroupMutation) (*Group, error) {
	input := types.Group{Name: opts.Name, Description: opts.Description}
	if err := normalization.Normalize(&input); err != nil {
		return nil, common.Classify(common.ErrValidation, err)
	}
	if input.Name == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("group name is required"))
	}

	group := &Group{
		Name:        input.Name,
		Description: input.Description,
	}
	var affected []string
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var conflict int64
		if err := tx.Model(&Group{}).Where("name = ?", input.Name).Count(&conflict).Error; err != nil {
			return fmt.Errorf("failed to check group name uniqueness: %w", err)
		}
		if conflict > 0 {
			return common.Classify(common.ErrGroupNameTaken, errors.New("Group name already in use"))
		}
		if err := tx.Create(group).Error; err != nil {
			return fmt.Errorf("failed to create group: %w", err)
		}
		if opts.MemberUserIDs != nil {
			ids, err := replaceMembersInTx(ctx, tx, group.ID, SourceManual, *opts.MemberUserIDs)
			if err != nil {
				return err
			}
			affected = append(affected, ids...)
		}
		if opts.RoleAssignments != nil {
			ids, err := replaceRoleAssignmentsInTx(ctx, tx, group.ID, SourceManual, *opts.RoleAssignments)
			if err != nil {
				return err
			}
			affected = append(affected, ids...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, userID := range kit.Unique(affected) {
		s.roleService.InvalidateUser(userID)
	}
	return group, nil
}

func (s *GroupService) UpdateGroup(ctx context.Context, id string, opts GroupMutation) (*Group, error) {
	input := types.Group{Name: opts.Name, Description: opts.Description}
	if err := normalization.Normalize(&input); err != nil {
		return nil, common.Classify(common.ErrValidation, err)
	}
	if input.Name == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("group name is required"))
	}

	var out Group
	var affected []string
	mutatesAccess := opts.MemberUserIDs != nil || opts.RoleAssignments != nil
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if mutatesAccess {
			if err := s.roleService.LockGlobalAdminGuard(ctx, database.New(tx.Statement.ConnPool)); err != nil {
				return err
			}
		}
		var existing Group
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.Classify(common.ErrGroupNotFound, errors.New("Group not found"))
			}
			return fmt.Errorf("failed to load group: %w", err)
		}
		if input.Name != existing.Name {
			var conflict int64
			if err := tx.Model(&Group{}).Where("name = ? AND id <> ?", input.Name, id).Count(&conflict).Error; err != nil {
				return fmt.Errorf("failed to check group name uniqueness: %w", err)
			}
			if conflict > 0 {
				return common.Classify(common.ErrGroupNameTaken, errors.New("Group name already in use"))
			}
		}
		//exhaustruct:enforce
		updated := Group{
			BaseModel:      existing.BaseModel,
			Name:           input.Name,
			Description:    input.Description,
			ScimExternalID: existing.ScimExternalID,
		}
		if err := tx.Save(&updated).Error; err != nil {
			return fmt.Errorf("failed to update group: %w", err)
		}
		if opts.MemberUserIDs != nil {
			ids, err := replaceMembersInTx(ctx, tx, id, SourceManual, *opts.MemberUserIDs)
			if err != nil {
				return err
			}
			affected = append(affected, ids...)
		}
		if opts.RoleAssignments != nil {
			ids, err := replaceRoleAssignmentsInTx(ctx, tx, id, SourceManual, *opts.RoleAssignments)
			if err != nil {
				return err
			}
			affected = append(affected, ids...)
		}
		if mutatesAccess {
			if err := s.roleService.AssertGlobalAdminExists(ctx, database.New(tx.Statement.ConnPool)); err != nil {
				return err
			}
		}
		out = updated
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, userID := range kit.Unique(affected) {
		s.roleService.InvalidateUser(userID)
	}
	return &out, nil
}

func (s *GroupService) ProvisionGroup(ctx context.Context, id string, prepare func(current *Group, memberUserIDs []string) (ProvisionedGroup, error)) (*Group, error) {
	var out Group
	var affected []string
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.roleService.LockGlobalAdminGuard(ctx, database.New(tx.Statement.ConnPool)); err != nil {
			return err
		}
		var target Group
		var memberIDs []string
		if id != "" {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND scim_external_id IS NOT NULL", id).First(&target).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return common.ErrGroupNotFound
				}
				return fmt.Errorf("failed to load group: %w", err)
			}
			if err := tx.Model(&GroupMember{}).
				Where("group_id = ? AND source = ?", id, SourceScim).
				Order("created_at ASC, id ASC").
				Pluck("user_id", &memberIDs).Error; err != nil {
				return fmt.Errorf("failed to load group members: %w", err)
			}
		}
		desired, prepareErr := prepare(&target, memberIDs)
		if prepareErr != nil {
			return prepareErr
		}
		name := strings.TrimSpace(desired.Name)
		if name == "" {
			return common.Classify(common.ErrValidation, errors.New("group name is required"))
		}
		var conflict int64
		if err := tx.Model(&Group{}).Where("name = ? AND id <> ?", name, id).Count(&conflict).Error; err != nil {
			return fmt.Errorf("failed to check group name uniqueness: %w", err)
		}
		if conflict > 0 {
			return common.ErrGroupNameTaken
		}
		//exhaustruct:enforce
		group := Group{
			BaseModel:      target.BaseModel,
			Name:           name,
			Description:    target.Description,
			ScimExternalID: new(strings.TrimSpace(desired.ExternalID)),
		}
		if err := tx.Save(&group).Error; err != nil {
			return fmt.Errorf("failed to save group: %w", err)
		}
		ids, err := replaceMembersInTx(ctx, tx, group.ID, SourceScim, desired.MemberUserIDs)
		if err != nil {
			return err
		}
		affected = ids
		out = group
		return s.roleService.AssertGlobalAdminExists(ctx, database.New(tx.Statement.ConnPool))
	})
	if err != nil {
		return nil, err
	}
	for _, userID := range affected {
		s.roleService.InvalidateUser(userID)
	}
	return &out, nil
}

func (s *GroupService) DeleteGroup(ctx context.Context, id string) error {
	var affected []string
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.roleService.LockGlobalAdminGuard(ctx, database.New(tx.Statement.ConnPool)); err != nil {
			return err
		}
		var existing Group
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.Classify(common.ErrGroupNotFound, errors.New("Group not found"))
			}
			return fmt.Errorf("failed to load group: %w", err)
		}
		ids, err := lockGroupMemberUserRows(tx, id)
		if err != nil {
			return err
		}
		affected = ids
		if deleteErr := tx.Delete(&Group{}, "id = ?", id).Error; deleteErr != nil {
			return fmt.Errorf("failed to delete group: %w", deleteErr)
		}
		if len(ids) == 0 {
			return nil
		}
		return s.roleService.AssertGlobalAdminExists(ctx, database.New(tx.Statement.ConnPool))
	})
	if err != nil {
		return err
	}
	for _, userID := range affected {
		s.roleService.InvalidateUser(userID)
	}
	return nil
}

func (s *GroupService) Counts(ctx context.Context, groupIDs ...string) (map[string]GroupCounts, error) {
	if len(groupIDs) == 0 {
		return nil, nil
	}
	var rows []GroupCounts
	if err := s.db.WithContext(ctx).Raw(`
		SELECT group_id, COUNT(DISTINCT user_id) AS member_count, COUNT(role_id) AS role_assignment_count
		FROM (
			SELECT group_id, user_id, NULL AS role_id FROM group_members WHERE group_id IN ?
			UNION ALL
			SELECT group_id, NULL, role_id FROM group_role_assignments WHERE group_id IN ?
		) AS assignments
		GROUP BY group_id`, groupIDs, groupIDs).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to count group members and role assignments: %w", err)
	}
	counts := make(map[string]GroupCounts, len(rows))
	for _, row := range rows {
		counts[row.GroupID] = row
	}
	return counts, nil
}

func (s *GroupService) ListMembers(ctx context.Context, groupID string) ([]GroupMemberDetail, error) {
	if _, err := s.GetGroup(ctx, groupID); err != nil {
		return nil, err
	}
	var out []GroupMemberDetail
	if err := s.db.WithContext(ctx).
		Table("group_members AS gm").
		Select("gm.id, gm.group_id, gm.user_id, gm.source, gm.created_at, u.username, u.display_name, u.email").
		Joins("INNER JOIN users u ON u.id = gm.user_id").
		Where("gm.group_id = ?", groupID).
		Order("u.username ASC, gm.source ASC").
		Scan(&out).Error; err != nil {
		return nil, fmt.Errorf("failed to list group members: %w", err)
	}
	return out, nil
}

func (s *GroupService) ReplaceMembers(ctx context.Context, groupID, source string, userIDs []string) error {
	var affected []string
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.roleService.LockGlobalAdminGuard(ctx, database.New(tx.Statement.ConnPool)); err != nil {
			return err
		}
		var existing Group
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", groupID).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.Classify(common.ErrGroupNotFound, errors.New("Group not found"))
			}
			return fmt.Errorf("failed to load group: %w", err)
		}
		ids, err := replaceMembersInTx(ctx, tx, groupID, source, userIDs)
		if err != nil {
			return err
		}
		affected = ids
		return s.roleService.AssertGlobalAdminExists(ctx, database.New(tx.Statement.ConnPool))
	})
	if err != nil {
		return err
	}
	for _, userID := range affected {
		s.roleService.InvalidateUser(userID)
	}
	return nil
}

func (s *GroupService) ListRoleAssignments(ctx context.Context, groupID string) ([]GroupRoleAssignment, error) {
	if _, err := s.GetGroup(ctx, groupID); err != nil {
		return nil, err
	}
	var out []GroupRoleAssignment
	if err := s.db.WithContext(ctx).
		Where("group_id = ?", groupID).
		Order("source ASC, role_id ASC").
		Find(&out).Error; err != nil {
		return nil, fmt.Errorf("failed to list group role assignments: %w", err)
	}
	return out, nil
}

func (s *GroupService) ReplaceRoleAssignments(ctx context.Context, groupID, source string, desired []GroupRoleAssignment) error {
	var affected []string
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.roleService.LockGlobalAdminGuard(ctx, database.New(tx.Statement.ConnPool)); err != nil {
			return err
		}
		var existing Group
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", groupID).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.Classify(common.ErrGroupNotFound, errors.New("Group not found"))
			}
			return fmt.Errorf("failed to load group: %w", err)
		}
		ids, err := replaceRoleAssignmentsInTx(ctx, tx, groupID, source, desired)
		if err != nil {
			return err
		}
		affected = ids
		return s.roleService.AssertGlobalAdminExists(ctx, database.New(tx.Statement.ConnPool))
	})
	if err != nil {
		return err
	}
	for _, userID := range affected {
		s.roleService.InvalidateUser(userID)
	}
	return nil
}

func replaceMembersInTx(ctx context.Context, tx *gorm.DB, groupID, source string, userIDs []string) ([]string, error) {
	seen := make(map[string]struct{}, len(userIDs))
	deduped := make([]string, 0, len(userIDs))
	for _, id := range userIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		deduped = append(deduped, id)
	}

	if err := roleInternal.VerifyIDsExist(ctx, database.New(tx.Statement.ConnPool).FindUserIDs, seen, "user"); err != nil {
		return nil, err
	}
	currentIDs, err := lockGroupMemberUserRows(tx, groupID)
	if err != nil {
		return nil, err
	}
	if clearErr := tx.Where("group_id = ? AND source = ?", groupID, source).Delete(&GroupMember{}).Error; clearErr != nil {
		return nil, fmt.Errorf("failed to clear %s group members: %w", source, clearErr)
	}
	if len(deduped) > 0 {
		rows := make([]GroupMember, len(deduped))
		for i, uid := range deduped {
			rows[i] = GroupMember{
				GroupID: groupID,
				UserID:  uid,
				Source:  source,
			}
		}
		if insertErr := tx.CreateInBatches(&rows, 500).Error; insertErr != nil {
			return nil, fmt.Errorf("failed to insert %s group members: %w", source, insertErr)
		}
	}
	return kit.Unique(slices.Concat(currentIDs, deduped)), nil
}

func replaceRoleAssignmentsInTx(ctx context.Context, tx *gorm.DB, groupID, source string, desired []GroupRoleAssignment) ([]string, error) {
	seen := make(map[string]struct{}, len(desired))
	rows := make([]GroupRoleAssignment, 0, len(desired))
	for _, a := range desired {
		key := a.RoleID + "\x00" + kit.FromPtr(a.EnvironmentID) + "\x00" + kit.FromPtr(a.ResourceType) + "\x00" + kit.FromPtr(a.ResourceID)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		rows = append(rows, GroupRoleAssignment{
			GroupID:       groupID,
			RoleID:        a.RoleID,
			EnvironmentID: a.EnvironmentID,
			ResourceType:  a.ResourceType,
			ResourceID:    a.ResourceID,
			Source:        source,
		})
	}
	if err := validateGroupAssignmentsExist(ctx, tx, rows); err != nil {
		return nil, err
	}
	ids, err := lockGroupMemberUserRows(tx, groupID)
	if err != nil {
		return nil, err
	}
	if clearErr := tx.Where("group_id = ? AND source = ?", groupID, source).Delete(&GroupRoleAssignment{}).Error; clearErr != nil {
		return nil, fmt.Errorf("failed to clear %s group role assignments: %w", source, clearErr)
	}
	if len(rows) > 0 {
		if insertErr := tx.CreateInBatches(&rows, 500).Error; insertErr != nil {
			return nil, fmt.Errorf("failed to insert %s group role assignments: %w", source, insertErr)
		}
	}
	return ids, nil
}

func lockGroupMemberUserRows(tx *gorm.DB, groupID string) ([]string, error) {
	var ids []string
	if err := tx.Model(&GroupMember{}).
		Where("group_id = ?", groupID).
		Distinct("user_id").
		Pluck("user_id", &ids).Error; err != nil {
		return nil, fmt.Errorf("failed to list group members: %w", err)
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
		return nil, fmt.Errorf("failed to lock group member users: %w", err)
	}
	return ids, nil
}

func validateGroupAssignmentsExist(ctx context.Context, tx *gorm.DB, desired []GroupRoleAssignment) error {
	roleIDSet := make(map[string]struct{}, len(desired))
	envIDSet := make(map[string]struct{}, len(desired))
	for _, a := range desired {
		if err := roleInternal.ValidateResourceScope(a.EnvironmentID, a.ResourceType, a.ResourceID); err != nil {
			return err
		}
		roleIDSet[a.RoleID] = struct{}{}
		if a.EnvironmentID != nil {
			envIDSet[*a.EnvironmentID] = struct{}{}
		}
	}
	return roleInternal.ValidateRoleAndEnvIDsExist(ctx, database.New(tx.Statement.ConnPool), roleIDSet, envIDSet)
}

func (s *GroupService) ListIdpMappings(ctx context.Context, groupID string) ([]GroupIdpMapping, error) {
	var out []GroupIdpMapping
	query := s.db.WithContext(ctx).Model(&GroupIdpMapping{})
	if trimmed := strings.TrimSpace(groupID); trimmed != "" {
		query = query.Where("group_id = ?", trimmed)
	}
	if err := query.Order("claim_value ASC, group_id ASC").Find(&out).Error; err != nil {
		return nil, fmt.Errorf("failed to list group IdP mappings: %w", err)
	}
	return out, nil
}

func (s *GroupService) CreateIdpMapping(ctx context.Context, claimValue, groupID string) (*GroupIdpMapping, error) {
	claimValue = strings.TrimSpace(claimValue)
	groupID = strings.TrimSpace(groupID)
	if claimValue == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("claim value is required"))
	}
	if groupID == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("group id is required"))
	}
	var mapping GroupIdpMapping
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := roleInternal.VerifyIDsExist(ctx, database.New(tx.Statement.ConnPool).FindGroupIDs, map[string]struct{}{groupID: {}}, "group"); err != nil {
			return err
		}
		mapping = GroupIdpMapping{
			ClaimValue: claimValue,
			GroupID:    groupID,
			Source:     SourceManual,
		}
		if err := tx.Create(&mapping).Error; err != nil {
			if database.IsDuplicateKeyError(tx, err) {
				return common.Classify(common.ErrConflict, errors.New("Group IdP mapping already exists"))
			}
			return fmt.Errorf("failed to create group IdP mapping: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &mapping, nil
}

func (s *GroupService) DeleteIdpMapping(ctx context.Context, id string) error {
	return s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing GroupIdpMapping
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.Classify(common.ErrNotFound, errors.New("Group IdP mapping not found"))
			}
			return fmt.Errorf("failed to load group IdP mapping: %w", err)
		}
		if existing.Source == SourceEnv {
			return common.Classify(common.ErrConflict, errors.New("Group IdP mapping is environment-managed and cannot be deleted"))
		}
		if err := tx.Delete(&GroupIdpMapping{}, "id = ?", id).Error; err != nil {
			return fmt.Errorf("failed to delete group IdP mapping: %w", err)
		}
		return nil
	})
}

func LoadClaimGroupsInDB(ctx context.Context, tx *gorm.DB) (map[string][]string, error) {
	if !tx.WithContext(ctx).Migrator().HasTable("group_idp_mappings") {
		return nil, nil
	}
	var mappings []GroupIdpMapping
	if err := tx.WithContext(ctx).Select("group_id", "claim_value").Find(&mappings).Error; err != nil {
		return nil, fmt.Errorf("failed to resolve group IdP mappings: %w", err)
	}
	claimGroups := make(map[string][]string, len(mappings))
	for _, mapping := range mappings {
		key := strings.ToLower(strings.TrimSpace(mapping.ClaimValue))
		if key != "" && !slices.Contains(claimGroups[key], mapping.GroupID) {
			claimGroups[key] = append(claimGroups[key], mapping.GroupID)
		}
	}
	return claimGroups, nil
}

// SyncUserMembershipsInDB replaces a user's synced group memberships for source
// ('oidc' or 'ldap') based on group_idp_mappings matching the provided IdP claim values.
// Manual memberships are never touched.
func SyncUserMembershipsInDB(ctx context.Context, tx *gorm.DB, opts MembershipSync) error {
	if !tx.WithContext(ctx).Migrator().HasTable("group_members") {
		return nil
	}
	var matchedGroupIDs []string
	for _, claim := range opts.Claims {
		for _, groupID := range opts.ClaimGroups[strings.ToLower(strings.TrimSpace(claim))] {
			if !slices.Contains(matchedGroupIDs, groupID) {
				matchedGroupIDs = append(matchedGroupIDs, groupID)
			}
		}
	}
	if err := tx.WithContext(ctx).
		Where("user_id = ? AND source = ?", opts.UserID, opts.Source).
		Delete(&GroupMember{}).Error; err != nil {
		return fmt.Errorf("failed to clear %s group memberships: %w", opts.Source, err)
	}
	if len(matchedGroupIDs) == 0 {
		return nil
	}
	rows := make([]GroupMember, len(matchedGroupIDs))
	for i, gid := range matchedGroupIDs {
		rows[i] = GroupMember{
			GroupID: gid,
			UserID:  opts.UserID,
			Source:  opts.Source,
		}
	}
	if err := tx.WithContext(ctx).Create(&rows).Error; err != nil {
		return fmt.Errorf("failed to insert %s group memberships: %w", opts.Source, err)
	}
	return nil
}
