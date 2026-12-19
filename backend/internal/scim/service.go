package scim

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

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
		baseURL:         p.Config.GetAppURL() + "/api/scim/v2",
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
	return types.ScimConfig{Token: token, BaseURL: s.baseURL}, nil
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
		query = query.Where("LOWER(username) = LOWER(?)", value)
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
	u, err := s.loadUser(ctx, id)
	if err != nil {
		return types.ScimUser{}, err
	}
	return toResource(u, s.baseURL), nil
}

func (s *ScimService) CreateUser(ctx context.Context, res types.ScimUser) (types.ScimUser, error) {
	desired, err := fromResource(res)
	if err != nil {
		return types.ScimUser{}, err
	}
	if availableErr := s.ensureUsernameAvailable(ctx, desired.Username, ""); availableErr != nil {
		return types.ScimUser{}, availableErr
	}
	created, err := s.userService.CreateUser(ctx, &desired)
	if err != nil {
		return types.ScimUser{}, err
	}
	slog.InfoContext(ctx, "SCIM user provisioned", "userId", created.ID, "username", created.Username)
	return toResource(created, s.baseURL), nil
}

// RFC 7644 §3.5.1: attributes missing from a PUT body are cleared and readOnly ones are ignored.
func (s *ScimService) ReplaceUser(ctx context.Context, id string, res types.ScimUser) (types.ScimUser, error) {
	current, err := s.loadUser(ctx, id)
	if err != nil {
		return types.ScimUser{}, err
	}
	return s.apply(ctx, current, res)
}

func (s *ScimService) PatchUser(ctx context.Context, id string, req types.ScimPatchRequest) (types.ScimUser, error) {
	current, err := s.loadUser(ctx, id)
	if err != nil {
		return types.ScimUser{}, err
	}
	res := toResource(current, s.baseURL)
	if patchErr := applyPatch(&res, req); patchErr != nil {
		return types.ScimUser{}, patchErr
	}
	return s.apply(ctx, current, res)
}

func (s *ScimService) DeleteUser(ctx context.Context, id string) error {
	if _, err := s.loadUser(ctx, id); err != nil {
		return err
	}
	if err := s.userService.DeleteUser(ctx, id, nil); err != nil {
		return err
	}
	s.invalidateUser(id)
	slog.InfoContext(ctx, "SCIM user deleted", "userId", id)
	return nil
}

func (s *ScimService) loadUser(ctx context.Context, id string) (*userInternal.User, error) {
	u, err := s.userService.GetUserByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if u.IsServiceAccount {
		return nil, common.ErrUserNotFound
	}
	return u, nil
}

// The username index is case-sensitive, but SCIM userName uniqueness is not.
func (s *ScimService) ensureUsernameAvailable(ctx context.Context, username, userID string) error {
	var ids []string
	if err := s.db.WithContext(ctx).Model(&userInternal.User{}).
		Where("LOWER(username) = LOWER(?) AND id <> ?", username, userID).
		Limit(1).
		Pluck("id", &ids).Error; err != nil {
		return fmt.Errorf("failed to check username availability: %w", err)
	}
	return kit.Ternary[error](len(ids) > 0, userInternal.ErrUsernameTaken, nil)
}

func (s *ScimService) apply(ctx context.Context, current *userInternal.User, res types.ScimUser) (types.ScimUser, error) {
	desired, err := fromResource(res)
	if err != nil {
		return types.ScimUser{}, err
	}
	if availableErr := s.ensureUsernameAvailable(ctx, desired.Username, current.ID); availableErr != nil {
		return types.ScimUser{}, availableErr
	}
	updated, err := s.userService.UpdateProvisionedUser(ctx, &userInternal.User{
		BaseModel:   current.BaseModel,
		Username:    desired.Username,
		DisplayName: desired.DisplayName,
		Email:       desired.Email,
		Locale:      current.Locale,
		TimeFormat:  current.TimeFormat,
		FontSize:    current.FontSize,
		Preferences: current.Preferences,
	}, userInternal.AccountState{
		ScimExternalID: desired.ScimExternalID,
		Disabled:       desired.Disabled,
	})
	if err != nil {
		return types.ScimUser{}, err
	}
	s.invalidateUser(current.ID)
	if desired.Disabled != current.Disabled {
		slog.InfoContext(ctx, "SCIM user active state changed", "userId", current.ID, "active", !desired.Disabled)
	}
	return toResource(updated, s.baseURL), nil
}
