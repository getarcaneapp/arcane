package group

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"uuid"

	kit "kit.getarcane.app"
	"kit.getarcane.app/normalization"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/types/v3"
)

type (
	GroupService struct {
		db          *database.DB
		roleService *roleInternal.RoleService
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

const (
	SourceManual = "manual"
	SourceOidc   = "oidc"
	SourceLdap   = "ldap"
	SourceEnv    = "env"
	SourceScim   = "scim"
)

func NewGroupService(db *database.DB, roleService *roleInternal.RoleService) *GroupService {
	return &GroupService{
		db:          db,
		roleService: roleService,
	}
}

func (s *GroupService) ListGroups(ctx context.Context, params pagination.QueryParams) ([]database.Group, pagination.Response, error) {
	var search *string
	if term := strings.TrimSpace(params.Search); term != "" {
		search = new("%" + term + "%")
	}
	offset, limit := params.OffsetLimit()
	groups, err := s.db.ListGroups(ctx, database.ListGroupsParams{
		Search:    search,
		SortDesc:  kit.Ternary(params.Order == pagination.SortDesc, params.Sort, ""),
		SortAsc:   kit.Ternary(params.Order == pagination.SortDesc, "", params.Sort),
		PageSize:  kit.Ternary(limit < 0, math.MaxInt64, int64(limit)),
		PageStart: int64(offset),
	})
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to paginate groups: %w", err)
	}
	totalItems := kit.FromPtr(params.KnownTotal)
	if params.NeedsCount() {
		totalItems = int64(len(groups))
		if offset > 0 || len(groups) == limit {
			if totalItems, err = s.db.CountGroups(ctx, search); err != nil {
				return nil, pagination.Response{}, fmt.Errorf("failed to paginate groups: %w", err)
			}
		}
	}
	groups, response := pagination.Page(params.Params, groups, totalItems)
	return groups, response, nil
}

func (s *GroupService) GetGroup(ctx context.Context, id string) (*database.Group, error) {
	group, err := s.db.GetGroup(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, common.ErrGroupNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load group: %w", err)
	}
	return &group, nil
}

func lockGroup(ctx context.Context, tx *database.Queries, id string) (database.Group, error) {
	group, err := tx.GetGroupForUpdate(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return group, common.ErrGroupNotFound
	}
	if err != nil {
		return group, fmt.Errorf("failed to load group: %w", err)
	}
	return group, nil
}

func (s *GroupService) saveError(err error) error {
	if database.IsDuplicateKeyError(s.db.DB, err) {
		return common.ErrGroupNameTaken
	}
	return fmt.Errorf("failed to save group: %w", err)
}

func (s *GroupService) CreateGroup(ctx context.Context, group types.Group) (*database.Group, error) {
	input := types.Group{Name: group.Name, Description: group.Description}
	if err := normalization.Normalize(&input); err != nil {
		return nil, common.Classify(common.ErrValidation, err)
	}
	if input.Name == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("group name is required"))
	}
	now := time.Now()
	//exhaustruct:enforce
	out := database.Group{
		ID:             uuid.New().String(),
		Name:           input.Name,
		Description:    input.Description,
		CreatedAt:      now,
		UpdatedAt:      new(now.UTC()),
		ScimExternalID: nil,
	}
	var affected []string
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := s.roleService.LockGlobalAdminGuard(ctx, tx); err != nil {
			return err
		}
		if err := tx.CreateGroup(ctx, database.CreateGroupParams(out)); err != nil {
			return s.saveError(err)
		}
		if len(group.MemberUserIDs) > 0 {
			ids, err := replaceMembersInTx(ctx, tx, out.ID, SourceManual, group.MemberUserIDs)
			if err != nil {
				return err
			}
			affected = ids
		}
		if len(group.RoleAssignments) > 0 {
			if _, err := replaceRoleAssignmentsInTx(ctx, tx, out.ID, SourceManual, group.RoleAssignments); err != nil {
				return err
			}
		}
		return nil
	})
	for _, userID := range affected {
		s.roleService.InvalidateUser(userID)
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *GroupService) UpdateGroup(ctx context.Context, id string, update types.Group, submitted map[string]bool) (*database.Group, error) {
	var out database.Group
	var affected []string
	mutatesAccess := submitted["memberUserIds"] || submitted["roleAssignments"]
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if mutatesAccess {
			if err := s.roleService.LockGlobalAdminGuard(ctx, tx); err != nil {
				return err
			}
		}
		existing, err := lockGroup(ctx, tx, id)
		if err != nil {
			return err
		}
		input := types.Group{
			Name:        kit.Ternary(submitted["name"], update.Name, existing.Name),
			Description: kit.Ternary(submitted["description"], update.Description, existing.Description),
		}
		if normalizeErr := normalization.Normalize(&input); normalizeErr != nil {
			return common.Classify(common.ErrValidation, normalizeErr)
		}
		if input.Name == "" {
			return common.Classify(common.ErrValidation, errors.New("group name is required"))
		}
		//exhaustruct:enforce
		out = database.Group{
			ID:             existing.ID,
			Name:           input.Name,
			Description:    input.Description,
			CreatedAt:      existing.CreatedAt,
			UpdatedAt:      new(time.Now().UTC()),
			ScimExternalID: existing.ScimExternalID,
		}
		//exhaustruct:enforce
		if updateErr := tx.UpdateGroup(ctx, database.UpdateGroupParams{
			ID:             out.ID,
			Name:           out.Name,
			Description:    out.Description,
			UpdatedAt:      out.UpdatedAt,
			ScimExternalID: out.ScimExternalID,
		}); updateErr != nil {
			return s.saveError(updateErr)
		}
		if submitted["memberUserIds"] {
			ids, replaceErr := replaceMembersInTx(ctx, tx, id, SourceManual, update.MemberUserIDs)
			if replaceErr != nil {
				return replaceErr
			}
			affected = append(affected, ids...)
		}
		if submitted["roleAssignments"] {
			ids, replaceErr := replaceRoleAssignmentsInTx(ctx, tx, id, SourceManual, update.RoleAssignments)
			if replaceErr != nil {
				return replaceErr
			}
			affected = append(affected, ids...)
		}
		if mutatesAccess {
			return s.roleService.AssertGlobalAdminExists(ctx, tx)
		}
		return nil
	})
	for _, userID := range kit.Unique(affected) {
		s.roleService.InvalidateUser(userID)
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *GroupService) ProvisionGroup(ctx context.Context, id string, prepare func(current *database.Group, memberUserIDs []string) (ProvisionedGroup, error)) (*database.Group, error) {
	var out database.Group
	var affected []string
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := s.roleService.LockGlobalAdminGuard(ctx, tx); err != nil {
			return err
		}
		var target database.Group
		var memberIDs []string
		if id != "" {
			var err error
			if target, err = lockGroup(ctx, tx, id); err != nil {
				return err
			}
			if target.ScimExternalID == nil {
				return common.ErrGroupNotFound
			}
			if memberIDs, err = tx.ListGroupMemberIDs(ctx, database.ListGroupMemberIDsParams{GroupID: id, Source: SourceScim}); err != nil {
				return fmt.Errorf("failed to load group members: %w", err)
			}
		}
		desired, err := prepare(&target, memberIDs)
		if err != nil {
			return err
		}
		name := strings.TrimSpace(desired.Name)
		if name == "" {
			return common.Classify(common.ErrValidation, errors.New("group name is required"))
		}
		now := time.Now()
		//exhaustruct:enforce
		out = database.Group{
			ID:             cmp.Or(target.ID, uuid.New().String()),
			Name:           name,
			Description:    target.Description,
			CreatedAt:      cmp.Or(target.CreatedAt, now),
			UpdatedAt:      new(now.UTC()),
			ScimExternalID: new(strings.TrimSpace(desired.ExternalID)),
		}
		if id == "" {
			err = tx.CreateGroup(ctx, database.CreateGroupParams(out))
		} else {
			//exhaustruct:enforce
			err = tx.UpdateGroup(ctx, database.UpdateGroupParams{
				ID:             out.ID,
				Name:           out.Name,
				Description:    out.Description,
				UpdatedAt:      out.UpdatedAt,
				ScimExternalID: out.ScimExternalID,
			})
		}
		if err != nil {
			return s.saveError(err)
		}
		if affected, err = replaceMembersInTx(ctx, tx, out.ID, SourceScim, desired.MemberUserIDs); err != nil {
			return err
		}
		return s.roleService.AssertGlobalAdminExists(ctx, tx)
	})
	for _, userID := range affected {
		s.roleService.InvalidateUser(userID)
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *GroupService) DeleteGroup(ctx context.Context, id string) error {
	var affected []string
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := s.roleService.LockGlobalAdminGuard(ctx, tx); err != nil {
			return err
		}
		_, err := lockGroup(ctx, tx, id)
		if err != nil {
			return err
		}
		if affected, err = tx.ListGroupUsersForUpdate(ctx, id); err != nil {
			return fmt.Errorf("failed to lock group members: %w", err)
		}
		if deleteErr := tx.DeleteGroup(ctx, id); deleteErr != nil {
			return fmt.Errorf("failed to delete group: %w", deleteErr)
		}
		if len(affected) == 0 {
			return nil
		}
		return s.roleService.AssertGlobalAdminExists(ctx, tx)
	})
	for _, userID := range affected {
		s.roleService.InvalidateUser(userID)
	}
	return err
}

func (s *GroupService) Counts(ctx context.Context, groupIDs ...string) (map[string]database.CountGroupAccessRow, error) {
	if len(groupIDs) == 0 {
		return nil, nil
	}
	rows, err := s.db.CountGroupAccess(ctx, groupIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to count group members and role assignments: %w", err)
	}
	counts := make(map[string]database.CountGroupAccessRow, len(rows))
	for _, row := range rows {
		counts[row.ID] = row
	}
	return counts, nil
}

func (s *GroupService) ListMembers(ctx context.Context, groupID string) ([]database.ListGroupMembersRow, error) {
	if _, err := s.GetGroup(ctx, groupID); err != nil {
		return nil, err
	}
	members, err := s.db.ListGroupMembers(ctx, groupID)
	if err != nil {
		return nil, fmt.Errorf("failed to list group members: %w", err)
	}
	return members, nil
}

func (s *GroupService) ReplaceMembers(ctx context.Context, groupID, source string, userIDs []string) error {
	var affected []string
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := s.roleService.LockGlobalAdminGuard(ctx, tx); err != nil {
			return err
		}
		_, err := lockGroup(ctx, tx, groupID)
		if err != nil {
			return err
		}
		if affected, err = replaceMembersInTx(ctx, tx, groupID, source, userIDs); err != nil {
			return err
		}
		return s.roleService.AssertGlobalAdminExists(ctx, tx)
	})
	for _, userID := range affected {
		s.roleService.InvalidateUser(userID)
	}
	return err
}

func (s *GroupService) ListRoleAssignments(ctx context.Context, groupID string) ([]database.GroupRoleAssignment, error) {
	if _, err := s.GetGroup(ctx, groupID); err != nil {
		return nil, err
	}
	assignments, err := s.db.ListGroupRoleAssignments(ctx, groupID)
	if err != nil {
		return nil, fmt.Errorf("failed to list group role assignments: %w", err)
	}
	return assignments, nil
}

func (s *GroupService) ReplaceRoleAssignments(ctx context.Context, groupID, source string, desired []types.UserRoleAssignmentInput) error {
	var affected []string
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := s.roleService.LockGlobalAdminGuard(ctx, tx); err != nil {
			return err
		}
		_, err := lockGroup(ctx, tx, groupID)
		if err != nil {
			return err
		}
		if affected, err = replaceRoleAssignmentsInTx(ctx, tx, groupID, source, desired); err != nil {
			return err
		}
		return s.roleService.AssertGlobalAdminExists(ctx, tx)
	})
	for _, userID := range affected {
		s.roleService.InvalidateUser(userID)
	}
	return err
}

func replaceMembersInTx(ctx context.Context, tx *database.Queries, groupID, source string, userIDs []string) ([]string, error) {
	userIDs = kit.Unique(kit.TrimNonEmpty(userIDs))
	now := time.Now()
	idSet := make(map[string]struct{}, len(userIDs))
	rows := make([]database.CreateGroupMemberParams, len(userIDs))
	for i, userID := range userIDs {
		idSet[userID] = struct{}{}
		//exhaustruct:enforce
		rows[i] = database.CreateGroupMemberParams{
			ID:        uuid.New().String(),
			GroupID:   groupID,
			UserID:    userID,
			Source:    source,
			CreatedAt: now.Add(time.Duration(i) * time.Microsecond),
			UpdatedAt: new(now.UTC()),
		}
	}
	if err := roleInternal.VerifyIDsExist(ctx, tx.FindUserIDs, idSet, "user"); err != nil {
		return nil, err
	}
	currentIDs, err := tx.ListGroupUsersForUpdate(ctx, groupID)
	if err != nil {
		return nil, fmt.Errorf("failed to lock group members: %w", err)
	}
	if clearErr := tx.DeleteGroupMembers(ctx, database.DeleteGroupMembersParams{GroupID: groupID, Source: source}); clearErr != nil {
		return nil, fmt.Errorf("failed to clear %s group members: %w", source, clearErr)
	}
	if insertErr := tx.InsertRows(ctx, (*database.Queries).CreateGroupMember, rows); insertErr != nil {
		return nil, fmt.Errorf("failed to insert %s group members: %w", source, insertErr)
	}
	return kit.Unique(slices.Concat(currentIDs, userIDs)), nil
}

func replaceRoleAssignmentsInTx(ctx context.Context, tx *database.Queries, groupID, source string, desired []types.UserRoleAssignmentInput) ([]string, error) {
	now := time.Now()
	seen := make(map[string]struct{}, len(desired))
	roleIDSet := make(map[string]struct{}, len(desired))
	envIDSet := make(map[string]struct{}, len(desired))
	rows := make([]database.CreateGroupRoleAssignmentParams, 0, len(desired))
	for _, a := range desired {
		key := a.RoleID + "\x00" + kit.FromPtr(a.EnvironmentID) + "\x00" + kit.FromPtr(a.ResourceType) + "\x00" + kit.FromPtr(a.ResourceID)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		if err := roleInternal.ValidateResourceScope(a.EnvironmentID, a.ResourceType, a.ResourceID); err != nil {
			return nil, err
		}
		roleIDSet[a.RoleID] = struct{}{}
		if a.EnvironmentID != nil {
			envIDSet[*a.EnvironmentID] = struct{}{}
		}
		//exhaustruct:enforce
		rows = append(rows, database.CreateGroupRoleAssignmentParams{
			ID:            uuid.New().String(),
			GroupID:       groupID,
			RoleID:        a.RoleID,
			EnvironmentID: a.EnvironmentID,
			Source:        source,
			CreatedAt:     now,
			UpdatedAt:     new(now.UTC()),
			ResourceType:  a.ResourceType,
			ResourceID:    a.ResourceID,
		})
	}
	if err := roleInternal.ValidateRoleAndEnvIDsExist(ctx, tx, roleIDSet, envIDSet); err != nil {
		return nil, err
	}
	ids, err := tx.ListGroupUsersForUpdate(ctx, groupID)
	if err != nil {
		return nil, fmt.Errorf("failed to lock group members: %w", err)
	}
	if clearErr := tx.DeleteGroupRoleAssignments(ctx, database.DeleteGroupRoleAssignmentsParams{GroupID: groupID, Source: source}); clearErr != nil {
		return nil, fmt.Errorf("failed to clear %s group role assignments: %w", source, clearErr)
	}
	if insertErr := tx.InsertRows(ctx, (*database.Queries).CreateGroupRoleAssignment, rows); insertErr != nil {
		return nil, fmt.Errorf("failed to insert %s group role assignments: %w", source, insertErr)
	}
	return ids, nil
}

func (s *GroupService) ListIdpMappings(ctx context.Context, groupID string) ([]database.GroupIdpMapping, error) {
	mappings, err := s.db.ListGroupIdpMappings(ctx, kit.NonZeroPtr(strings.TrimSpace(groupID)))
	if err != nil {
		return nil, fmt.Errorf("failed to list group IdP mappings: %w", err)
	}
	return mappings, nil
}

func (s *GroupService) CreateIdpMapping(ctx context.Context, claimValue, groupID string) (*database.GroupIdpMapping, error) {
	claimValue = strings.TrimSpace(claimValue)
	groupID = strings.TrimSpace(groupID)
	if claimValue == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("claim value is required"))
	}
	if groupID == "" {
		return nil, common.Classify(common.ErrValidation, errors.New("group id is required"))
	}
	now := time.Now()
	//exhaustruct:enforce
	mapping := database.GroupIdpMapping{
		ID:         uuid.New().String(),
		ClaimValue: claimValue,
		GroupID:    groupID,
		Source:     SourceManual,
		CreatedAt:  now,
		UpdatedAt:  new(now.UTC()),
	}
	if err := s.db.CreateGroupIdpMapping(ctx, database.CreateGroupIdpMappingParams(mapping)); err != nil {
		switch {
		case database.IsForeignKeyError(s.db.DB, err):
			return nil, common.Classify(common.ErrInvalidRoleAssignment, fmt.Errorf("invalid role assignment: group %q does not exist", groupID))
		case database.IsDuplicateKeyError(s.db.DB, err):
			return nil, common.ErrGroupIdpMappingExists
		}
		return nil, fmt.Errorf("failed to create group IdP mapping: %w", err)
	}
	return &mapping, nil
}

func (s *GroupService) DeleteIdpMapping(ctx context.Context, id string) error {
	return s.db.InTx(ctx, func(tx *database.Queries) error {
		existing, err := tx.GetGroupIdpMappingForUpdate(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return common.ErrGroupIdpMappingNotFound
		}
		if err != nil {
			return fmt.Errorf("failed to load group IdP mapping: %w", err)
		}
		if existing.Source == SourceEnv {
			return common.ErrGroupIdpMappingEnvManaged
		}
		if deleteErr := tx.DeleteGroupIdpMapping(ctx, id); deleteErr != nil {
			return fmt.Errorf("failed to delete group IdP mapping: %w", deleteErr)
		}
		return nil
	})
}

func LoadClaimGroupsInDB(ctx context.Context, tx *database.Queries) (map[string][]string, error) {
	mappings, err := tx.ListGroupClaims(ctx)
	if err != nil {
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
func SyncUserMembershipsInDB(ctx context.Context, tx *database.Queries, opts MembershipSync) error {
	now := time.Now()
	var matchedGroupIDs []string
	for _, claim := range opts.Claims {
		matchedGroupIDs = append(matchedGroupIDs, opts.ClaimGroups[strings.ToLower(strings.TrimSpace(claim))]...)
	}
	matchedGroupIDs = kit.Unique(matchedGroupIDs)
	rows := make([]database.CreateGroupMemberParams, len(matchedGroupIDs))
	for i, groupID := range matchedGroupIDs {
		//exhaustruct:enforce
		rows[i] = database.CreateGroupMemberParams{
			ID:        uuid.New().String(),
			GroupID:   groupID,
			UserID:    opts.UserID,
			Source:    opts.Source,
			CreatedAt: now,
			UpdatedAt: new(now.UTC()),
		}
	}
	if err := tx.DeleteUserGroupMemberships(ctx, database.DeleteUserGroupMembershipsParams{UserID: opts.UserID, Source: opts.Source}); err != nil {
		return fmt.Errorf("failed to clear %s group memberships: %w", opts.Source, err)
	}
	if err := tx.InsertRows(ctx, (*database.Queries).CreateGroupMember, rows); err != nil {
		return fmt.Errorf("failed to insert %s group memberships: %w", opts.Source, err)
	}
	return nil
}
