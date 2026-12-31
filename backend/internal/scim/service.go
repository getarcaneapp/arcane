package scim

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"go.uber.org/fx"

	kit "kit.getarcane.app"

	apikeyInternal "getarcane.dev/arcane/v3/internal/apikey"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	groupInternal "getarcane.dev/arcane/v3/internal/group"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

type (
	ScimService struct {
		db              *database.DB
		userService     *userInternal.UserService
		groupService    *groupInternal.GroupService
		apiKeyService   *apikeyInternal.ApiKeyService
		settingsService *settingsInternal.SettingsService
		invalidateUser  environmentInternal.UserInvalidator
		baseURL         string
	}

	ScimServiceParams struct {
		fx.In

		DB              *database.DB
		UserService     *userInternal.UserService
		GroupService    *groupInternal.GroupService
		ApiKeyService   *apikeyInternal.ApiKeyService
		SettingsService *settingsInternal.SettingsService
		InvalidateUser  environmentInternal.UserInvalidator
		Config          *config.Config
	}

	ListOptions struct {
		Filter     string
		StartIndex int
		Count      int
	}
)

const (
	tokenManagedBy = "scim"
	tokenName      = "SCIM Provisioning Token"
)

var (
	ErrScimDisabled = common.Classify(common.ErrForbidden, errors.New("SCIM provisioning is disabled"))
	ErrInvalidToken = common.Classify(common.ErrUnauthorized, errors.New("invalid SCIM bearer token"))
)

func NewScimService(p ScimServiceParams) *ScimService {
	return &ScimService{
		db:              p.DB,
		userService:     p.UserService,
		groupService:    p.GroupService,
		apiKeyService:   p.ApiKeyService,
		settingsService: p.SettingsService,
		invalidateUser:  p.InvalidateUser,
		baseURL:         strings.TrimRight(p.Config.GetAppURL(), "/") + "/api/scim/v2",
	}
}

func (s *ScimService) BaseURL() string {
	return s.baseURL
}

// Only the SCIM-managed key passes, so user API keys cannot reach SCIM routes.
func (s *ScimService) Authenticate(ctx context.Context, rawToken string) error {
	if !s.settingsService.GetBoolSetting(ctx, "scimEnabled") {
		return ErrScimDisabled
	}
	key, err := s.apiKeyService.ValidateRawApiKey(ctx, rawToken)
	if err != nil || kit.FromPtr(key.ManagedBy) != tokenManagedBy {
		return ErrInvalidToken
	}
	return nil
}

func (s *ScimService) GetConfig(ctx context.Context) (types.ScimConfig, error) {
	token, err := s.apiKeyService.GetManagedApiKey(ctx, tokenManagedBy)
	if err != nil {
		return types.ScimConfig{}, err
	}
	return types.ScimConfig{ //exhaustruct:enforce
		Token:   token,
		BaseURL: s.baseURL,
	}, nil
}

func (s *ScimService) RotateToken(ctx context.Context) (*types.ApiKeyCreatedDto, error) {
	return s.apiKeyService.ReplaceManagedApiKey(ctx, apikeyInternal.ManagedApiKey{
		ManagedBy:   tokenManagedBy,
		Name:        tokenName,
		Permissions: []string{authz.PermUsersList, authz.PermUsersRead, authz.PermUsersCreate, authz.PermUsersUpdate, authz.PermUsersDelete},
	})
}

func (s *ScimService) RevokeToken(ctx context.Context) error {
	return s.apiKeyService.DeleteManagedApiKeys(ctx, tokenManagedBy)
}

// RFC 7644 §3.4.2.4: startIndex below 1 is treated as 1 and a negative count as 0.
func (s *ScimService) ListUsers(ctx context.Context, opts ListOptions) (types.ScimListResponse[types.ScimUser], error) {
	attribute, value, err := parseFilter(opts.Filter, "userName", "externalId")
	if err != nil {
		return types.ScimListResponse[types.ScimUser]{}, err
	}
	var username, externalID *string
	switch attribute {
	case "username":
		// RFC 7643 §4.1.1: userName is caseExact=false.
		username = &value
	case "externalid":
		externalID = &value
	}
	var users []database.User
	count := min(max(opts.Count, 0), maxResults)
	if count > 0 {
		users, err = s.db.ListScimUsers(ctx, database.ListScimUsersParams{ //exhaustruct:enforce
			Username:   username,
			ExternalID: externalID,
			PageSize:   int64(count),
			PageStart:  int64(max(opts.StartIndex, 1) - 1),
		})
		if err != nil {
			return types.ScimListResponse[types.ScimUser]{}, fmt.Errorf("failed to list SCIM resources: %w", err)
		}
	}
	total := int64(len(users))
	if opts.StartIndex > 1 || len(users) == count {
		total, err = s.db.CountScimUsers(ctx, database.CountScimUsersParams{Username: username, ExternalID: externalID})
		if err != nil {
			return types.ScimListResponse[types.ScimUser]{}, fmt.Errorf("failed to count SCIM resources: %w", err)
		}
	}
	resources := make([]types.ScimUser, len(users))
	for i := range users {
		resources[i] = toResource(&users[i], s.baseURL)
	}
	return listResponse(resources, int(total), max(opts.StartIndex, 1)), nil
}

func (s *ScimService) ListGroups(ctx context.Context, opts ListOptions) (types.ScimListResponse[types.ScimGroup], error) {
	attribute, value, err := parseFilter(opts.Filter, "displayName", "externalId")
	if err != nil {
		return types.ScimListResponse[types.ScimGroup]{}, err
	}
	var name, externalID *string
	switch attribute {
	case "displayname":
		name = &value
	case "externalid":
		externalID = &value
	}
	var groups []database.Group
	count := min(max(opts.Count, 0), maxResults)
	if count > 0 {
		groups, err = s.db.ListScimGroups(ctx, database.ListScimGroupsParams{ //exhaustruct:enforce
			Name:       name,
			ExternalID: externalID,
			PageSize:   int64(count),
			PageStart:  int64(max(opts.StartIndex, 1) - 1),
		})
		if err != nil {
			return types.ScimListResponse[types.ScimGroup]{}, fmt.Errorf("failed to list SCIM resources: %w", err)
		}
	}
	total := int64(len(groups))
	if opts.StartIndex > 1 || len(groups) == count {
		total, err = s.db.CountScimGroups(ctx, database.CountScimGroupsParams{Name: name, ExternalID: externalID})
		if err != nil {
			return types.ScimListResponse[types.ScimGroup]{}, fmt.Errorf("failed to count SCIM resources: %w", err)
		}
	}
	ids := make([]string, len(groups))
	for i := range groups {
		ids[i] = groups[i].ID
	}
	rows, err := s.db.ListMembersOfGroups(ctx, database.ListMembersOfGroupsParams{GroupIds: ids, Source: groupInternal.SourceScim})
	if err != nil {
		return types.ScimListResponse[types.ScimGroup]{}, fmt.Errorf("failed to list SCIM group members: %w", err)
	}
	members := make(map[string][]string, len(groups))
	for _, row := range rows {
		members[row.GroupID] = append(members[row.GroupID], row.UserID)
	}
	resources := make([]types.ScimGroup, len(groups))
	for i := range groups {
		resources[i] = toGroupResource(&groups[i], members[groups[i].ID], s.baseURL)
	}
	return listResponse(resources, int(total), max(opts.StartIndex, 1)), nil
}

func (s *ScimService) GetGroup(ctx context.Context, id string) (types.ScimGroup, error) {
	group, err := s.groupService.GetGroup(ctx, id)
	if err != nil {
		return types.ScimGroup{}, err
	}
	if group.ScimExternalID == nil {
		return types.ScimGroup{}, common.ErrGroupNotFound
	}
	memberIDs, err := s.db.ListGroupMemberIDs(ctx, database.ListGroupMemberIDsParams{GroupID: id, Source: groupInternal.SourceScim})
	if err != nil {
		return types.ScimGroup{}, fmt.Errorf("failed to list SCIM group members: %w", err)
	}
	return toGroupResource(group, memberIDs, s.baseURL), nil
}

func (s *ScimService) ProvisionGroup(ctx context.Context, id string, res types.ScimGroup) (types.ScimGroup, error) {
	return s.applyGroup(ctx, id, func(*database.Group, []string) (types.ScimGroup, error) {
		return res, nil
	})
}

func (s *ScimService) PatchGroup(ctx context.Context, id string, req types.ScimPatchRequest) (types.ScimGroup, error) {
	return s.applyGroup(ctx, id, func(current *database.Group, memberIDs []string) (types.ScimGroup, error) {
		res := toGroupResource(current, memberIDs, s.baseURL)
		if err := applyGroupPatch(&res, req); err != nil {
			return types.ScimGroup{}, err
		}
		return res, nil
	})
}

func (s *ScimService) applyGroup(ctx context.Context, id string, prepare func(*database.Group, []string) (types.ScimGroup, error)) (types.ScimGroup, error) {
	group, err := s.groupService.ProvisionGroup(ctx, id, func(current *database.Group, currentMemberIDs []string) (groupInternal.ProvisionedGroup, error) {
		res, prepareErr := prepare(current, currentMemberIDs)
		if prepareErr != nil {
			return groupInternal.ProvisionedGroup{}, prepareErr
		}
		if !containsFold(res.Schemas, types.ScimSchemaGroup) {
			return groupInternal.ProvisionedGroup{}, newScimError(http.StatusBadRequest, "invalidSyntax", "schemas must include "+types.ScimSchemaGroup)
		}
		memberIDs := make([]string, len(res.Members))
		for i, member := range res.Members {
			memberIDs[i] = member.Value
		}
		return groupInternal.ProvisionedGroup{
			ExternalID:    res.ExternalID,
			Name:          res.DisplayName,
			MemberUserIDs: memberIDs,
		}, nil
	})
	if err != nil {
		return types.ScimGroup{}, err
	}
	slog.InfoContext(ctx, "SCIM group provisioned", "groupId", group.ID, "name", group.Name)
	return s.GetGroup(ctx, group.ID)
}

func (s *ScimService) Search(ctx context.Context, opts ListOptions) (types.ScimListResponse[any], error) {
	attribute, _, err := parseFilter(opts.Filter, "userName", "displayName", "externalId")
	if err != nil {
		return types.ScimListResponse[any]{}, err
	}
	startIndex := max(opts.StartIndex, 1)
	count := min(max(opts.Count, 0), maxResults)
	resources := make([]any, 0, count)
	total := 0
	if attribute != "displayname" {
		users, usersErr := s.ListUsers(ctx, ListOptions{
			Filter:     opts.Filter,
			StartIndex: startIndex,
			Count:      count,
		})
		if usersErr != nil {
			return types.ScimListResponse[any]{}, usersErr
		}
		total = users.TotalResults
		for _, user := range users.Resources {
			resources = append(resources, user)
		}
	}
	if attribute != "username" {
		groups, groupsErr := s.ListGroups(ctx, ListOptions{
			Filter:     opts.Filter,
			StartIndex: max(startIndex-total, 1),
			Count:      count - len(resources),
		})
		if groupsErr != nil {
			return types.ScimListResponse[any]{}, groupsErr
		}
		total += groups.TotalResults
		for _, group := range groups.Resources {
			resources = append(resources, group)
		}
	}
	return listResponse(resources, total, startIndex), nil
}

func (s *ScimService) DeleteGroup(ctx context.Context, id string) error {
	if _, err := s.GetGroup(ctx, id); err != nil {
		return err
	}
	if err := s.groupService.DeleteGroup(ctx, id); err != nil {
		return err
	}
	slog.InfoContext(ctx, "SCIM group deleted", "groupId", id)
	return nil
}

func (s *ScimService) GetUser(ctx context.Context, id string) (types.ScimUser, error) {
	u, err := s.userService.GetUserByID(ctx, id)
	if err != nil {
		return types.ScimUser{}, err
	}
	if u.IsServiceAccount || u.ScimExternalID == nil {
		return types.ScimUser{}, common.ErrUserNotFound
	}
	return toResource(u, s.baseURL), nil
}

func (s *ScimService) CreateUser(ctx context.Context, res types.ScimUser) (types.ScimUser, error) {
	desired, err := fromResource(res, userDefaults{displayName: cmp.Or(nameFromParts(res.Name), strings.TrimSpace(res.UserName))})
	if err != nil {
		return types.ScimUser{}, err
	}
	created, err := s.userService.CreateUser(ctx, &desired)
	if errors.Is(err, userInternal.ErrUsernameTaken) || errors.Is(err, userInternal.ErrEmailTaken) {
		created, err = s.linkOidcUser(ctx, desired, err)
	}
	if err != nil {
		return types.ScimUser{}, err
	}
	slog.InfoContext(ctx, "SCIM user provisioned", "userId", created.ID, "username", created.Username)
	return toResource(created, s.baseURL), nil
}

func (s *ScimService) linkOidcUser(ctx context.Context, desired database.User, conflict error) (*database.User, error) {
	subject := kit.FromPtr(desired.ScimExternalID)
	if subject == "" {
		return nil, conflict
	}
	candidate, err := s.userService.GetUserByOidcSubjectId(ctx, subject)
	if errors.Is(err, common.ErrUserNotFound) {
		return nil, conflict
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up user to link: %w", err)
	}
	if candidate.IsServiceAccount || candidate.ScimExternalID != nil {
		return nil, conflict
	}
	linked, err := s.userService.UpdateProvisionedUser(ctx, candidate.ID, func(current *database.User) (database.User, error) {
		if current.ScimExternalID != nil || kit.FromPtr(current.OidcSubjectID) != subject {
			return database.User{}, conflict
		}
		return desired, nil
	})
	if err != nil {
		return nil, err
	}
	s.invalidateUser(linked.ID)
	return linked, nil
}

// An omitted active flag must not undo a prior deactivation.
func (s *ScimService) ReplaceUser(ctx context.Context, id string, res types.ScimUser) (types.ScimUser, error) {
	return s.apply(ctx, id, func(current *database.User) (database.User, error) {
		return fromResource(res, userDefaults{displayName: nameFromParts(res.Name), disabled: current.Disabled})
	})
}

func (s *ScimService) PatchUser(ctx context.Context, id string, req types.ScimPatchRequest) (types.ScimUser, error) {
	return s.apply(ctx, id, func(current *database.User) (database.User, error) {
		res := toResource(current, s.baseURL)
		if err := applyPatch(&res, req); err != nil {
			return database.User{}, err
		}
		return fromResource(res, userDefaults{disabled: current.Disabled})
	})
}

func (s *ScimService) DeleteUser(ctx context.Context, id string) error {
	if err := s.userService.DeleteUser(ctx, id, nil, userInternal.ScimProvisioning); err != nil {
		return err
	}
	s.invalidateUser(id)
	slog.InfoContext(ctx, "SCIM user deleted", "userId", id)
	return nil
}

func (s *ScimService) apply(ctx context.Context, id string, prepare func(*database.User) (database.User, error)) (types.ScimUser, error) {
	updated, err := s.userService.UpdateProvisionedUser(ctx, id, func(current *database.User) (database.User, error) {
		if current.ScimExternalID == nil {
			return database.User{}, common.ErrUserNotFound
		}
		return prepare(current)
	})
	if err != nil {
		return types.ScimUser{}, err
	}
	s.invalidateUser(id)
	return toResource(updated, s.baseURL), nil
}
