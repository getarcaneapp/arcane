package scim

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"go.uber.org/fx"
	"gorm.io/gorm"

	kit "kit.getarcane.app"

	apikeyInternal "getarcane.dev/arcane/v3/internal/apikey"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
)

type (
	ScimService struct {
		db              *database.DB
		userService     *userInternal.UserService
		apiKeyService   *apikeyInternal.ApiKeyService
		settingsService *settingsInternal.SettingsService
		invalidateUser  environmentInternal.UserInvalidator
		baseURL         string
	}

	ScimServiceParams struct {
		fx.In

		DB              *database.DB
		UserService     *userInternal.UserService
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
	attribute, value, err := parseFilter(opts.Filter)
	if err != nil {
		return types.ScimListResponse[types.ScimUser]{}, err
	}
	startIndex := max(opts.StartIndex, 1)
	count := min(max(opts.Count, 0), maxResults)

	query := s.db.WithContext(ctx).Model(&userInternal.User{}).Where("is_service_account = ?", false)
	switch attribute {
	case "username":
		// RFC 7643 §4.1.1: userName is caseExact=false.
		query = userInternal.WhereUsernameEqualFold(query, value)
	case "externalid":
		query = query.Where("scim_external_id = ?", value)
	}
	query = query.Session(&gorm.Session{})

	var total int64
	if countErr := query.Count(&total).Error; countErr != nil {
		return types.ScimListResponse[types.ScimUser]{}, fmt.Errorf("failed to count users: %w", countErr)
	}
	var users []userInternal.User
	if count > 0 {
		if findErr := query.Order("created_at ASC, id ASC").Offset(startIndex - 1).Limit(count).Find(&users).Error; findErr != nil {
			return types.ScimListResponse[types.ScimUser]{}, fmt.Errorf("failed to list users: %w", findErr)
		}
	}
	resources := make([]types.ScimUser, len(users))
	for i := range users {
		resources[i] = toResource(&users[i], s.baseURL)
	}
	return listResponse(resources, int(total), startIndex), nil
}

func (s *ScimService) GetUser(ctx context.Context, id string) (types.ScimUser, error) {
	u, err := s.userService.GetUserByID(ctx, id)
	if err != nil {
		return types.ScimUser{}, err
	}
	if u.IsServiceAccount {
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
	if err != nil {
		return types.ScimUser{}, err
	}
	slog.InfoContext(ctx, "SCIM user provisioned", "userId", created.ID, "username", created.Username)
	return toResource(created, s.baseURL), nil
}

// An omitted active flag must not undo a prior deactivation.
func (s *ScimService) ReplaceUser(ctx context.Context, id string, res types.ScimUser) (types.ScimUser, error) {
	return s.apply(ctx, id, func(current *userInternal.User) (userInternal.User, error) {
		return fromResource(res, userDefaults{displayName: nameFromParts(res.Name), disabled: current.Disabled})
	})
}

func (s *ScimService) PatchUser(ctx context.Context, id string, req types.ScimPatchRequest) (types.ScimUser, error) {
	return s.apply(ctx, id, func(current *userInternal.User) (userInternal.User, error) {
		res := toResource(current, s.baseURL)
		if err := applyPatch(&res, req); err != nil {
			return userInternal.User{}, err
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

func (s *ScimService) apply(ctx context.Context, id string, prepare func(*userInternal.User) (userInternal.User, error)) (types.ScimUser, error) {
	updated, err := s.userService.UpdateProvisionedUser(ctx, id, prepare)
	if err != nil {
		return types.ScimUser{}, err
	}
	s.invalidateUser(id)
	return toResource(updated, s.baseURL), nil
}
