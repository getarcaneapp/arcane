package user

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/cache"
	kitfs "kit.getarcane.app/fs"
	"kit.getarcane.app/normalization"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/sqlite"
	"getarcane.dev/arcane/v3/pkg/validation"
	"getarcane.dev/types/v3"
)

type (
	Argon2Params struct {
		memory      uint32
		iterations  uint32
		parallelism uint8
		saltLength  uint32
		keyLength   uint32
	}

	UserService struct {
		db                   *database.DB
		roleService          *roleInternal.RoleService
		argon2Params         *Argon2Params
		argon2Slots          chan struct{}
		revokeSessionsExcept func(context.Context, *database.Queries, string, string) error
		settingsService      *settingsInternal.SettingsService
		userCache            *cache.Cache[string, User]
		cacheGen             atomic.Uint64
		cacheFillMu          sync.Mutex
	}

	UserServiceParams struct {
		DB                   *database.DB
		RoleService          *roleInternal.RoleService
		SettingsService      *settingsInternal.SettingsService
		RevokeSessionsExcept func(context.Context, *database.Queries, string, string) error
	}

	DefaultAdminOptions struct {
		Username       string
		Password       string
		DataDirectory  string
		PasswordPolicy validation.PasswordPolicy
	}

	ProfileUpdate struct {
		DisplayName       *string
		Email             *string
		Locale            *string
		FontSize          *int
		Preferences       *types.UserPreferences
		TimeFormat        types.TimeFormat
		UpdateDisplayName bool
		UpdateEmail       bool
		UpdateLocale      bool
		UpdateTimeFormat  bool
		UpdateFontSize    bool
	}

	WriteSource uint8
)

const (
	localWrite WriteSource = iota
	ScimProvisioning

	BackdropMaxBytes         = 10 << 20
	pictureTimeout           = 15 * time.Second
	InitialAdminPasswordFile = "initial-admin-password"
)

var (
	ErrCannotRemoveLastAdmin  = errors.New("cannot remove the last admin user")
	ErrUsernameRequired       = errors.New("username is required")
	ErrUsernameTaken          = errors.New("username already in use")
	ErrEmailTaken             = common.Classify(common.ErrConflict, errors.New("email already in use"))
	ErrEmailChangeBlocked     = common.Classify(common.ErrForbidden, errors.New("email cannot be changed while OIDC account merging is enabled"))
	ErrInsufficientPrivilege  = errors.New("insufficient privilege to modify this user")
	ErrLdapManaged            = common.Classify(common.ErrForbidden, errors.New("this account is managed by LDAP; change it in the directory"))
	ErrServiceAccountPassword = common.Classify(common.ErrForbidden, errors.New("service accounts cannot have local passwords"))
	ErrLdapUserNotDisabled    = common.Classify(common.ErrForbidden, errors.New("LDAP users must be disabled before they can be deleted"))
	ErrBackdropTooLarge       = common.Classify(common.ErrValidation, fmt.Errorf("background image must be %d MB or smaller", BackdropMaxBytes>>20))
	ErrBackdropUnsupported    = common.Classify(common.ErrValidation, errors.New("unsupported image format: only PNG, JPEG and WebP are accepted"))

	pictureMimeTypes = []string{"image/png", "image/jpeg", "image/webp"}
)

func DefaultArgon2Params() *Argon2Params {
	memory := uint32(64 * 1024)
	if testing.Testing() {
		// Exercise real Argon2 hashes without allocating 64 MiB per fixture.
		memory = 1024
	}
	return &Argon2Params{
		memory:      memory,
		iterations:  3,
		parallelism: 2,
		saltLength:  16,
		keyLength:   32,
	}
}

func NewUserService(p UserServiceParams) *UserService {
	return &UserService{
		db:                   p.DB,
		roleService:          p.RoleService,
		argon2Params:         DefaultArgon2Params(),
		argon2Slots:          make(chan struct{}, 4),
		revokeSessionsExcept: p.RevokeSessionsExcept,
		settingsService:      p.SettingsService,
		userCache: &cache.Cache[string, User]{
			Capacity:        1024,
			TTL:             5 * time.Minute,
			JanitorInterval: time.Minute,
		},
	}
}

func (s *UserService) Stop() {
	s.userCache.Close()
}

func (s *UserService) InvalidateUser(userID string) {
	if strings.TrimSpace(userID) == "" {
		return
	}
	s.cacheFillMu.Lock()
	defer s.cacheFillMu.Unlock()
	s.cacheGen.Add(1)
	s.userCache.Delete(userID)
}

func (s *UserService) cacheUser(gen uint64, u User) {
	s.cacheFillMu.Lock()
	defer s.cacheFillMu.Unlock()
	if s.cacheGen.Load() == gen {
		s.userCache.Set(cache.Entry[string, User]{
			Key:   u.ID,
			Value: cloneUser(u),
		})
	}
}

func (s *UserService) HashPassword(ctx context.Context, password string) (string, error) {
	salt := make([]byte, s.argon2Params.saltLength)
	_, err := rand.Read(salt)
	if err != nil {
		return "", err
	}

	select {
	case s.argon2Slots <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	hash := argon2.IDKey([]byte(password), salt, s.argon2Params.iterations, s.argon2Params.memory, s.argon2Params.parallelism, s.argon2Params.keyLength)
	<-s.argon2Slots

	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(hash)

	encodedHash := fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, s.argon2Params.memory, s.argon2Params.iterations, s.argon2Params.parallelism, b64Salt, b64Hash)

	return encodedHash, nil
}

func (s *UserService) ValidatePassword(ctx context.Context, encodedHash, password string) error {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 {
		return errors.New("invalid hash format")
	}

	var version int
	_, err := fmt.Sscanf(parts[2], "v=%d", &version)
	if err != nil {
		return err
	}
	if version != argon2.Version {
		return errors.New("incompatible version of argon2")
	}

	var memory, iterations uint32
	var parallelism uint8
	_, err = fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &parallelism)
	if err != nil {
		return err
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return err
	}

	decodedHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return err
	}

	hashLen := len(decodedHash)
	if hashLen < 0 || hashLen > 0x7fffffff {
		return errors.New("invalid hash length")
	}

	select {
	case s.argon2Slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	comparisonHash := argon2.IDKey([]byte(password), salt, iterations, memory, parallelism, uint32(hashLen))
	<-s.argon2Slots

	// constant-time compare
	if subtle.ConstantTimeCompare(comparisonHash, decodedHash) != 1 {
		return errors.New("invalid password")
	}

	return nil
}

func (s *UserService) CreateUser(ctx context.Context, localUser *User) (*User, error) {
	if err := normalization.Normalize(localUser); err != nil {
		return nil, err
	}
	username, err := normalizeUsername(localUser.Username)
	if err != nil {
		return nil, err
	}
	localUser.Username = username
	if localUser.OidcSubjectId == nil {
		email, emailErr := normalizeOptionalEmail(localUser.Email)
		if emailErr != nil {
			return nil, emailErr
		}
		localUser.Email = email
	}

	err = s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if claimErr := ClaimUsername(tx, username, ""); claimErr != nil {
			return claimErr
		}
		if localUser.OidcSubjectId == nil {
			if ensureEmailErr := ensureEmailAvailable(tx, localUser.ID, localUser.Email); ensureEmailErr != nil {
				return ensureEmailErr
			}
		}
		if createUserErr := tx.Create(localUser).Error; createUserErr != nil {
			return duplicateUserError(tx, createUserErr, "failed to create user")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return localUser, nil
}

func (s *UserService) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	return sqlite.FirstWhere[User](ctx, s.db.DB, common.ErrUserNotFound, "username = ?", username)
}

func (s *UserService) GetUserByID(ctx context.Context, id string) (*User, error) {
	if parent, ok := ctx.Value(httpx.EnvironmentParentUserKey{}).(*User); ok && parent.ID == id {
		return new(*parent), nil
	}
	return sqlite.FirstWhere[User](ctx, s.db.DB, common.ErrUserNotFound, "id = ?", id)
}

func (s *UserService) GetUserByOidcSubjectId(ctx context.Context, subjectId string) (*User, error) {
	return sqlite.FirstWhere[User](ctx, s.db.DB, common.ErrUserNotFound, "oidc_subject_id = ?", subjectId)
}

func (s *UserService) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	var users []User
	// Email addresses are matched case-insensitively; providers often return different casing.
	if err := s.db.DB.WithContext(ctx).Where("LOWER(email) = LOWER(?)", email).Limit(2).Find(&users).Error; err != nil {
		return nil, fmt.Errorf("failed to query users by email: %w", err)
	}
	switch len(users) {
	case 0:
		return nil, common.ErrUserNotFound
	case 1:
		return &users[0], nil
	default:
		return nil, common.ErrAmbiguousUserEmail
	}
}

func (s *UserService) checkTargetPrivilege(ctx context.Context, tx *gorm.DB, actorPerms *authz.PermissionSet, targetID string) error {
	revalidateActor := actorPerms != nil && !actorPerms.Sudo && actorPerms.IsGlobalAdmin()
	actorID := ""
	if revalidateActor {
		actor, ok := handlerutil.CurrentUserFromContext(ctx)
		if !ok || actor == nil || actor.ID == "" {
			return ErrInsufficientPrivilege
		}
		actorID = actor.ID
	}

	userIDs := []string{targetID}
	if actorID != "" && actorID != targetID {
		userIDs = append(userIDs, actorID)
	}
	var lockedUsers []User
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id IN ?", userIDs).
		Order("id ASC").
		Find(&lockedUsers).Error; err != nil {
		return fmt.Errorf("failed to lock users: %w", err)
	}
	targetFound := false
	actorFound := actorID == ""
	for i := range lockedUsers {
		targetFound = targetFound || lockedUsers[i].ID == targetID
		actorFound = actorFound || lockedUsers[i].ID == actorID
	}
	if !targetFound {
		return common.ErrUserNotFound
	}
	if !actorFound {
		return ErrInsufficientPrivilege
	}

	if actorPerms == nil || actorPerms.Sudo {
		return nil
	}
	if revalidateActor {
		currentActorPerms, err := roleInternal.ResolvePermissionsForUsersInDB(ctx, database.New(tx.Statement.ConnPool), []string{actorID})
		if err != nil {
			return fmt.Errorf("failed to resolve actor permissions: %w", err)
		}
		if currentActorPerms[actorID].IsGlobalAdmin() {
			return nil
		}
	}
	targetPerms, err := roleInternal.ResolvePermissionsForUsersInDB(ctx, database.New(tx.Statement.ConnPool), []string{targetID})
	if err != nil {
		return fmt.Errorf("failed to resolve target permissions: %w", err)
	}
	return kit.Ternary[error](targetPerms[targetID].IsGlobalAdmin(), ErrInsufficientPrivilege, nil)
}

func (s *UserService) UpdateUser(ctx context.Context, localUser *User, actorPerms *authz.PermissionSet) (*User, error) {
	if err := normalization.Normalize(localUser); err != nil {
		return nil, err
	}
	if err := validateUserPreferences(&localUser.Preferences); err != nil {
		return nil, err
	}
	updated, err := s.updateUserInTx(ctx, localUser.ID, actorPerms, func(_ *User) (*User, error) {
		return localUser, nil
	}, localWrite)
	if err != nil {
		return nil, err
	}
	*localUser = *updated
	return localUser, nil
}

func (s *UserService) UpdateProvisionedUser(ctx context.Context, id string, prepare func(*User) (User, error)) (*User, error) {
	var wasDisabled bool
	updated, err := s.updateUserInTx(ctx, id, nil, func(current *User) (*User, error) {
		if targetErr := checkProvisioningTarget(current); targetErr != nil {
			return nil, targetErr
		}
		wasDisabled = current.Disabled
		desired, prepareErr := prepare(current)
		if prepareErr != nil {
			return nil, prepareErr
		}
		if normalizeErr := normalization.Normalize(&desired); normalizeErr != nil {
			return nil, normalizeErr
		}
		return &desired, nil
	}, ScimProvisioning)
	if err != nil {
		return nil, err
	}
	if updated.Disabled != wasDisabled {
		slog.InfoContext(ctx, "SCIM user active state changed", "userId", id, "active", !updated.Disabled)
	}
	return updated, nil
}

func checkProvisioningTarget(target *User) error {
	if target.IsServiceAccount {
		return common.ErrUserNotFound
	}
	if target.LdapID != nil {
		return ErrLdapManaged
	}
	return nil
}

// UpdateProfile applies submitted profile fields and merges preferences against the locked DB row.
func (s *UserService) UpdateProfile(ctx context.Context, userID string, patch ProfileUpdate) (*User, error) {
	return s.updateUserInTx(ctx, userID, nil, func(current *User) (*User, error) {
		preferences := current.Preferences
		if patch.Preferences != nil {
			preferences = mergeUserPreferences(current.Preferences, *patch.Preferences)
		}
		next := &User{
			BaseModel:   current.BaseModel,
			Username:    current.Username,
			DisplayName: kit.Ternary(patch.UpdateDisplayName, patch.DisplayName, current.DisplayName),
			Email:       kit.Ternary(patch.UpdateEmail, patch.Email, current.Email),
			Locale:      kit.Ternary(patch.UpdateLocale, patch.Locale, current.Locale),
			TimeFormat:  kit.Ternary(patch.UpdateTimeFormat, patch.TimeFormat, current.TimeFormat),
			FontSize:    kit.Ternary(patch.UpdateFontSize, patch.FontSize, current.FontSize),
			Preferences: preferences,
		}
		if err := normalization.Normalize(next); err != nil {
			return nil, err
		}
		if err := validateUserPreferences(&next.Preferences); err != nil {
			return nil, err
		}
		return next, nil
	}, localWrite)
}

func (s *UserService) updateUserInTx(ctx context.Context, userID string, actorPerms *authz.PermissionSet, prepare func(current *User) (*User, error), source WriteSource) (*User, error) {
	columns := []string{"username", "display_name", "email", "updated_at"}
	if source == ScimProvisioning {
		columns = append(columns, "scim_external_id", "scim_email_type", "scim_given_name", "scim_family_name", "disabled")
	} else {
		columns = append(columns, "locale", "time_format", "font_size", "preferences")
	}
	var updated User
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if source == ScimProvisioning {
			if err := s.roleService.LockGlobalAdminGuard(ctx, database.New(tx.Statement.ConnPool)); err != nil {
				return err
			}
		}
		if err := s.checkTargetPrivilege(ctx, tx, actorPerms, userID); err != nil {
			return err
		}
		var current User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", userID).First(&current).Error; err != nil {
			return fmt.Errorf("failed to load user: %w", err)
		}
		localUser, err := prepare(&current)
		if err != nil {
			return err
		}
		if source == ScimProvisioning && sameProvisionedUser(&current, localUser) {
			updated = current
			return nil
		}
		email, profileErr := s.validateProfileChange(ctx, tx, &current, localUser, source)
		if profileErr != nil {
			return profileErr
		}
		if updateErr := tx.Model(&User{}).
			Where("id = ?", userID).
			Select(columns).
			Updates(&User{
				BaseModel: database.BaseModel{
					UpdatedAt: new(time.Now()),
				},
				Username:       localUser.Username,
				DisplayName:    localUser.DisplayName,
				Email:          email,
				Locale:         localUser.Locale,
				TimeFormat:     localUser.TimeFormat,
				FontSize:       localUser.FontSize,
				Preferences:    localUser.Preferences,
				ScimExternalID: localUser.ScimExternalID,
				ScimEmailType:  localUser.ScimEmailType,
				ScimGivenName:  localUser.ScimGivenName,
				ScimFamilyName: localUser.ScimFamilyName,
				Disabled:       localUser.Disabled,
			}).Error; updateErr != nil {
			return duplicateUserError(tx, updateErr, "failed to update user")
		}
		if source == ScimProvisioning && localUser.Disabled {
			if revokeErr := s.revokeSessionsExcept(ctx, database.New(tx.Statement.ConnPool), userID, ""); revokeErr != nil {
				return revokeErr
			}
			if adminErr := s.roleService.AssertGlobalAdminExists(ctx, database.New(tx.Statement.ConnPool)); adminErr != nil {
				return adminErr
			}
		}
		if reloadErr := tx.Where("id = ?", userID).First(&updated).Error; reloadErr != nil {
			return fmt.Errorf("failed to reload user: %w", reloadErr)
		}
		return nil
	})
	if errors.Is(err, common.ErrNoGlobalAdminRemains) {
		return nil, ErrCannotRemoveLastAdmin
	}
	if err != nil {
		return nil, err
	}
	s.InvalidateUser(updated.ID)
	return &updated, nil
}

func sameProvisionedUser(current, desired *User) bool {
	return current.Username == desired.Username &&
		current.Disabled == desired.Disabled &&
		kit.FromPtr(current.DisplayName) == kit.FromPtr(desired.DisplayName) &&
		kit.FromPtr(current.Email) == kit.FromPtr(desired.Email) &&
		current.ScimExternalID != nil && *current.ScimExternalID == kit.FromPtr(desired.ScimExternalID) &&
		current.ScimEmailType == desired.ScimEmailType &&
		current.ScimGivenName == desired.ScimGivenName &&
		current.ScimFamilyName == desired.ScimFamilyName
}

func (s *UserService) validateProfileChange(ctx context.Context, tx *gorm.DB, current, desired *User, source WriteSource) (*string, error) {
	trimmedEmail := strings.TrimSpace(kit.FromPtr(desired.Email))
	emailChanged := !strings.EqualFold(kit.FromPtr(current.Email), trimmedEmail)
	profileChanged := desired.Username != current.Username || kit.FromPtr(desired.DisplayName) != kit.FromPtr(current.DisplayName) || emailChanged
	if profileChanged && current.LdapID != nil && s.settingsService.GetBoolSetting(ctx, "ldapEnabled") {
		return nil, ErrLdapManaged
	}
	if desired.Username != current.Username {
		if err := ClaimUsername(tx, desired.Username, current.ID); err != nil {
			return nil, err
		}
	}
	if !emailChanged {
		return kit.NonZeroPtr(trimmedEmail), nil
	}
	if source == localWrite && s.settingsService.GetBoolSetting(ctx, "oidcMergeAccounts") {
		return nil, ErrEmailChangeBlocked
	}
	email, err := normalizeOptionalEmail(desired.Email)
	if err != nil {
		return nil, err
	}
	if ensureErr := ensureEmailAvailable(tx, current.ID, email); ensureErr != nil {
		return nil, ensureErr
	}
	return email, nil
}

func duplicateUserError(tx *gorm.DB, err error, action string) error {
	if database.IsDuplicateKeyError(tx, err) {
		return ErrUsernameTaken
	}
	return fmt.Errorf("%s: %w", action, err)
}

func normalizeOptionalEmail(email *string) (*string, error) {
	trimmedEmail := strings.TrimSpace(kit.FromPtr(email))
	if trimmedEmail == "" {
		return nil, nil
	}
	if !validation.IsValidUserEmail(trimmedEmail) {
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "email", Err: errors.New("email must be a valid email address")})
	}
	return &trimmedEmail, nil
}

func WhereUsernameEqualFold(query *gorm.DB, username string) *gorm.DB {
	if query.Name() == "sqlite" {
		return query.Where("casefold(username) = casefold(?)", username)
	}
	return query.Where("LOWER(username) = LOWER(?)", username)
}

func ClaimUsername(tx *gorm.DB, username, userID string) error {
	if tx.Name() == "postgres" {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext('users.username'), hashtext(LOWER(?)))", username).Error; err != nil {
			return fmt.Errorf("failed to lock username: %w", err)
		}
	}
	var ids []string
	if err := WhereUsernameEqualFold(tx.Model(&User{}), username).Where("id <> ?", userID).Limit(1).Pluck("id", &ids).Error; err != nil {
		return fmt.Errorf("failed to check username availability: %w", err)
	}
	return kit.Ternary[error](len(ids) > 0, ErrUsernameTaken, nil)
}

func ensureEmailAvailable(tx *gorm.DB, userID string, email *string) error {
	if kit.FromPtr(email) == "" {
		return nil
	}
	// The email index is not unique, so serialize concurrent claims of the same address until commit.
	if tx.Name() == "postgres" {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(LOWER(?)))", *email).Error; err != nil {
			return fmt.Errorf("failed to lock email: %w", err)
		}
	}
	var ids []string
	if err := tx.Model(&User{}).
		Where("LOWER(email) = LOWER(?) AND id <> ?", *email, userID).
		Limit(1).
		Pluck("id", &ids).Error; err != nil {
		return fmt.Errorf("failed to check email availability: %w", err)
	}
	return kit.Ternary[error](len(ids) > 0, ErrEmailTaken, nil)
}

func (s *UserService) TouchLastLogin(ctx context.Context, userID string, at time.Time) error {
	err := s.db.DB.WithContext(ctx).
		Model(&User{}).
		Where("id = ?", userID).
		Updates(map[string]any{
			"last_login": at,
		}).Error
	if err != nil {
		return fmt.Errorf("failed to update user last login: %w", err)
	}
	s.InvalidateUser(userID)
	return nil
}

func normalizeUsername(username string) (string, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return "", ErrUsernameRequired
	}
	return username, nil
}

func (s *UserService) SetPasswordAndRevokeSessionsExcept(ctx context.Context, localUser *User, password, exceptSessionID string, actorPerms *authz.PermissionSet) (*User, error) {
	if localUser == nil {
		return nil, errors.New("user is nil")
	}
	if strings.TrimSpace(localUser.ID) == "" {
		return nil, common.ErrUserNotFound
	}

	hashedPassword, err := s.HashPassword(ctx, password)
	if err != nil {
		return nil, fmt.Errorf("failed to hash password: %w", err)
	}

	var updatedUser User
	err = s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if privilegeErr := s.checkTargetPrivilege(ctx, tx, actorPerms, localUser.ID); privilegeErr != nil {
			return privilegeErr
		}
		if loadPasswordResetUserErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", localUser.ID).
			First(&updatedUser).Error; loadPasswordResetUserErr != nil {
			if errors.Is(loadPasswordResetUserErr, gorm.ErrRecordNotFound) {
				return common.ErrUserNotFound
			}
			return fmt.Errorf("failed to load user for password reset: %w", loadPasswordResetUserErr)
		}
		if updatedUser.IsServiceAccount {
			return ErrServiceAccountPassword
		}
		if updatedUser.LdapID != nil && s.settingsService.GetBoolSetting(ctx, "ldapEnabled") {
			return ErrLdapManaged
		}

		updatedUser.PasswordHash = hashedPassword
		updatedUser.RequiresPasswordChange = false
		if updatePasswordErr := tx.Save(&updatedUser).Error; updatePasswordErr != nil {
			return fmt.Errorf("failed to update user password: %w", updatePasswordErr)
		}
		return s.revokeSessionsExcept(ctx, database.New(tx.Statement.ConnPool), updatedUser.ID, exceptSessionID)
	})
	if err != nil {
		return nil, err
	}
	s.InvalidateUser(updatedUser.ID)
	*localUser = updatedUser
	return localUser, nil
}

func (s *UserService) AttachOidcSubjectTransactional(ctx context.Context, userID, subject string, updateFn func(u *User)) (*User, error) {
	var out *User
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var u User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", userID).
			First(&u).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.ErrUserNotFound
			}
			return fmt.Errorf("failed to load user for OIDC merge: %w", err)
		}

		if u.Disabled {
			return common.ErrUserDisabled
		}

		if current := kit.FromPtr(u.OidcSubjectId); current != "" && current != subject {
			return common.Classify(common.ErrConflict, errors.New("user already linked to another OIDC subject"))
		}

		u.OidcSubjectId = new(subject)

		previousEmail := u.Email
		if updateFn != nil {
			updateFn(&u)
		}

		if nextEmail := kit.FromPtr(u.Email); nextEmail != "" && !strings.EqualFold(kit.FromPtr(previousEmail), nextEmail) {
			if emailErr := ensureEmailAvailable(tx, u.ID, u.Email); errors.Is(emailErr, ErrEmailTaken) {
				slog.WarnContext(ctx, "Skipping OIDC email update because email is already used by another user", "userId", userID, "email", nextEmail)
				u.Email = previousEmail
			} else if emailErr != nil {
				return emailErr
			}
		}

		if err := normalization.Normalize(&u); err != nil {
			return err
		}
		if err := tx.Save(&u).Error; err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") || strings.Contains(strings.ToLower(err.Error()), "duplicate key") {
				slog.WarnContext(ctx, "OIDC subject link rejected by uniqueness constraint", "userId", userID, "error", err)
				return common.Classify(common.ErrConflict, errors.New("oidc subject is already linked to another user"))
			}
			return fmt.Errorf("failed to persist OIDC merge: %w", err)
		}
		out = &u
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.InvalidateUser(out.ID)
	return out, nil
}

func (s *UserService) CreateDefaultAdmin(ctx context.Context, opts DefaultAdminOptions) error {
	var count int64
	if err := s.db.WithContext(ctx).Model(&User{}).Count(&count).Error; err != nil {
		return fmt.Errorf("failed to count users: %w", err)
	}
	if count > 0 {
		admins, err := roleInternal.GlobalAdminsInDB(ctx, s.db.Queries, database.ListGlobalGrantsParams{})
		if err != nil {
			return fmt.Errorf("failed to count global admins: %w", err)
		}
		if len(admins) > 0 {
			return nil
		}
	}

	var adminUserID string
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var userCount int64
		if err := tx.Model(&User{}).Count(&userCount).Error; err != nil {
			return fmt.Errorf("failed to count users: %w", err)
		}

		if userCount == 0 {
			if opts.Password != "" {
				if err := opts.PasswordPolicy.Validate(opts.Password); err != nil {
					return fmt.Errorf("invalid ARCANE_DEFAULT_ADMIN_PASSWORD: %w", err)
				}
			}
			password := cmp.Or(opts.Password, rand.Text())
			if opts.Password == "" {
				if err := writeInitialAdminPassword(ctx, opts.DataDirectory, password); err != nil {
					return err
				}
			}
			hashedPassword, err := s.HashPassword(ctx, password)
			if err != nil {
				return fmt.Errorf("failed to hash default admin password: %w", err)
			}
			email := "admin@localhost"
			displayName := "Arcane Admin"
			userModel := &User{
				Username:               opts.Username,
				Email:                  new(email),
				DisplayName:            new(displayName),
				PasswordHash:           hashedPassword,
				RequiresPasswordChange: opts.Password == "",
			}
			if claimErr := ClaimUsername(tx, opts.Username, ""); claimErr != nil {
				return claimErr
			}
			if createAdminUserErr := tx.Create(userModel).Error; createAdminUserErr != nil {
				return fmt.Errorf("failed to create default admin user: %w", createAdminUserErr)
			}
			adminUserID = userModel.ID
			slog.InfoContext(ctx, "👑 Default admin user created!")
			slog.InfoContext(ctx, "🔑 Default admin username", "username", opts.Username)
			if opts.Password == "" {
				slog.InfoContext(ctx, "🔑 Default admin password was generated and written to a file", "file", filepath.Join(opts.DataDirectory, InitialAdminPasswordFile))
				slog.InfoContext(ctx, "⚠️  User will be prompted to change password on first login")
			}
			return nil
		}

		// Users exist but no global admin does (recovery only — the early
		// return above skips this path on healthy installs). See if the default
		// admin is present; if not, leave the install alone.
		var existing User
		err := tx.Where("username = ?", opts.Username).First(&existing).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return fmt.Errorf("failed to look up default admin user: %w", err)
		}
		adminUserID = existing.ID
		return nil
	})
	if err != nil {
		return err
	}

	if adminUserID == "" {
		return nil
	}
	return s.grantDefaultAdminRole(ctx, adminUserID)
}

func writeInitialAdminPassword(ctx context.Context, dataDirectory, password string) error {
	absolute, err := filepath.Abs(dataDirectory)
	if err != nil {
		return fmt.Errorf("failed to resolve the data directory: %w", err)
	}
	if mkdirAllErr := (acfs.Host{}).MkdirAll(ctx, absolute, kitfs.DirPerm); mkdirAllErr != nil {
		return fmt.Errorf("failed to create the data directory: %w", mkdirAllErr)
	}
	if writeErr := (acfs.Root{Path: absolute}).Write(ctx, "/"+InitialAdminPasswordFile, []byte(password+"\n"), acfs.WriteOptions{Mode: 0o600}); writeErr != nil {
		return fmt.Errorf("failed to write the generated default admin password: %w", writeErr)
	}
	return nil
}

func (s *UserService) grantDefaultAdminRole(ctx context.Context, adminUserID string) error {
	assignments, err := s.roleService.ListUserAssignments(ctx, adminUserID)
	if err != nil {
		return fmt.Errorf("failed to list default admin assignments: %w", err)
	}
	for _, row := range assignments {
		a := row.UserRoleAssignment
		if a.RoleID == authz.BuiltInRoleAdmin && a.EnvironmentID == nil {
			return nil
		}
	}
	manual := make([]database.UserRoleAssignment, 0, len(assignments)+1)
	for _, row := range assignments {
		if row.UserRoleAssignment.Source == roleInternal.RoleAssignmentSourceManual {
			manual = append(manual, row.UserRoleAssignment)
		}
	}
	manual = append(manual, database.UserRoleAssignment{
		RoleID:        authz.BuiltInRoleAdmin,
		EnvironmentID: nil,
	})
	if setUserAssignmentsErr := s.roleService.ReplaceUserAssignments(ctx, adminUserID, roleInternal.RoleAssignmentSourceManual, manual); setUserAssignmentsErr != nil {
		return fmt.Errorf("failed to grant default admin global role: %w", setUserAssignmentsErr)
	}
	slog.InfoContext(ctx, "Default admin granted global Admin role assignment", "userId", adminUserID)
	return nil
}

func (s *UserService) DeleteUser(ctx context.Context, id string, actorPerms *authz.PermissionSet, sources ...WriteSource) error {
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.roleService.LockGlobalAdminGuard(ctx, database.New(tx.Statement.ConnPool)); err != nil {
			return err
		}
		if err := s.checkTargetPrivilege(ctx, tx, actorPerms, id); err != nil {
			return err
		}
		target, err := s.getUser(ctx, id, tx)
		if err != nil {
			return fmt.Errorf("failed to load user: %w", err)
		}
		if slices.Contains(sources, ScimProvisioning) {
			if targetErr := checkProvisioningTarget(target); targetErr != nil {
				return targetErr
			}
			if target.ScimExternalID == nil {
				return common.ErrUserNotFound
			}
		}
		if target.LdapID != nil && !target.Disabled && s.settingsService.GetBoolSetting(ctx, "ldapEnabled") {
			return ErrLdapUserNotDisabled
		}
		targetPerms, err := roleInternal.ResolvePermissionsForUsersInDB(ctx, database.New(tx.Statement.ConnPool), []string{id})
		if err != nil {
			return fmt.Errorf("failed to resolve target permissions: %w", err)
		}
		if deleteErr := tx.Delete(&User{}, "id = ?", id).Error; deleteErr != nil {
			return fmt.Errorf("failed to delete user: %w", deleteErr)
		}
		if !targetPerms[id].IsGlobalAdmin() {
			return nil
		}
		return s.roleService.AssertGlobalAdminExists(ctx, database.New(tx.Statement.ConnPool))
	})
	if errors.Is(err, common.ErrNoGlobalAdminRemains) {
		return ErrCannotRemoveLastAdmin
	}
	if err == nil {
		s.InvalidateUser(id)
	}
	return err
}

func (s *UserService) ListUsersPaginated(ctx context.Context, params pagination.QueryParams) ([]types.User, pagination.Response, error) {
	var users []User
	query := s.db.WithContext(ctx).
		Model(&User{}).
		Where("is_service_account = ?", false)

	if term := strings.TrimSpace(params.Search); term != "" {
		searchPattern := "%" + term + "%"
		query = query.Where(
			"username LIKE ? OR COALESCE(email, '') LIKE ? OR COALESCE(display_name, '') LIKE ?",
			searchPattern, searchPattern, searchPattern,
		)
	}

	paginationResp, err := pagination.PaginateAndSortDB(params, query, &users)
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to paginate users: %w", err)
	}

	result := s.toUserResponseDtos(ctx, users)
	if admins, adminsErr := roleInternal.GlobalAdminsInDB(ctx, s.db.Queries, database.ListGlobalGrantsParams{}); adminsErr == nil && len(admins) == 1 {
		for i := range result {
			if result[i].IsGlobalAdmin {
				result[i].CanDelete = false
			}
		}
	}
	return result, paginationResp, nil
}

func (s *UserService) ToUserResponseDto(ctx context.Context, u User) (types.User, error) {
	dto := s.toUserResponseDtos(ctx, []User{u})[0]
	if dto.IsGlobalAdmin {
		remaining, err := roleInternal.GlobalAdminsInDB(ctx, s.db.Queries, database.ListGlobalGrantsParams{ExcludedUserID: u.ID})
		if err != nil {
			return types.User{}, fmt.Errorf("failed to check whether user can be deleted: %w", err)
		}
		dto.CanDelete = len(remaining) > 0
	}
	return dto, nil
}

func (s *UserService) toUserResponseDtos(ctx context.Context, users []User) []types.User {
	result := make([]types.User, len(users))
	if len(users) == 0 {
		return result
	}
	ids := make([]string, len(users))
	for i := range users {
		ids[i] = users[i].ID
	}
	assignments := make(map[string][]types.RoleAssignmentSummary)
	rows, err := s.roleService.ListUserAssignments(ctx, ids...)
	if err != nil {
		slog.ErrorContext(ctx, "failed to load user assignments", "error", err)
	}
	for _, r := range rows {
		a := r.UserRoleAssignment
		assignments[a.UserID] = append(assignments[a.UserID], types.RoleAssignmentSummary{ //exhaustruct:enforce
			RoleID:        a.RoleID,
			RoleName:      r.RoleName,
			EnvironmentID: a.EnvironmentID,
			ResourceType:  a.ResourceType,
			ResourceID:    a.ResourceID,
			Source:        a.Source,
		})
	}
	groups := s.userGroups(ctx, ids)
	permissions, err := s.roleService.ResolvePermissionsForUsers(ctx, ids)
	if err != nil {
		slog.ErrorContext(ctx, "failed to resolve user permissions", "error", err)
	}
	for i, u := range users {
		result[i] = toUserResponseDto(u, assignments[u.ID], groups[u.ID], permissions[u.ID])
	}
	return result
}

func (s *UserService) userGroups(ctx context.Context, ids []string) map[string][]types.UserGroupSummary {
	var assignmentRows []struct {
		GroupID string
		types.RoleAssignmentSummary
	}
	if err := s.db.WithContext(ctx).Table("group_role_assignments AS gra").
		Select("gra.group_id, gra.role_id, r.name AS role_name, gra.environment_id, gra.resource_type, gra.resource_id, gra.source").
		Joins("INNER JOIN roles r ON r.id = gra.role_id").
		Where("gra.group_id IN (?)", s.db.WithContext(ctx).Table("group_members").Select("group_id").Where("user_id IN ?", ids)).
		Order("gra.source ASC, gra.role_id ASC").
		Scan(&assignmentRows).Error; err != nil {
		slog.ErrorContext(ctx, "failed to load group role assignments", "error", err)
	}
	assignments := make(map[string][]types.RoleAssignmentSummary)
	for _, row := range assignmentRows {
		assignments[row.GroupID] = append(assignments[row.GroupID], row.RoleAssignmentSummary)
	}
	var rows []struct {
		UserID string
		ID     string
		Name   string
		Source string
	}
	if err := s.db.WithContext(ctx).Table("group_members AS gm").
		Select("gm.user_id, g.id, g.name, gm.source").
		Joins("INNER JOIN groups g ON g.id = gm.group_id").
		Where("gm.user_id IN ?", ids).
		Order("g.name ASC, gm.source ASC").
		Scan(&rows).Error; err != nil {
		slog.ErrorContext(ctx, "failed to load user group memberships", "error", err)
		return nil
	}
	groups := make(map[string][]types.UserGroupSummary)
	for _, row := range rows {
		groups[row.UserID] = append(groups[row.UserID], types.UserGroupSummary{ //exhaustruct:enforce
			ID:              row.ID,
			Name:            row.Name,
			Source:          row.Source,
			RoleAssignments: assignments[row.ID],
		})
	}
	return groups
}

func toUserResponseDto(u User, assignments []types.RoleAssignmentSummary, groups []types.UserGroupSummary, ps *authz.PermissionSet) types.User {
	var lastLogin, avatarURL, backdropURL *string
	if u.LastLogin != nil {
		lastLogin = new(u.LastLogin.UTC().Format("2006-01-02T15:04:05.999999Z"))
	}
	if u.HasAvatar {
		avatarURL = new(fmt.Sprintf("/api/users/%s/avatar", u.ID))
	}
	if u.BackdropHash != nil {
		// The content hash makes the URL change on every upload, so it can be cached as immutable.
		backdropURL = new("/api/auth/me/backdrop?v=" + *u.BackdropHash)
	}
	return types.User{ //exhaustruct:enforce
		ID:                     u.ID,
		Username:               u.Username,
		DisplayName:            u.DisplayName,
		Email:                  u.Email,
		CanDelete:              true,
		OidcSubjectId:          u.OidcSubjectId,
		LdapID:                 u.LdapID,
		Locale:                 u.Locale,
		TimeFormat:             u.TimeFormat,
		FontSize:               u.FontSize,
		Preferences:            u.Preferences,
		RequiresPasswordChange: u.RequiresPasswordChange,
		Disabled:               u.Disabled,
		CreatedAt:              u.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999Z"),
		UpdatedAt:              u.UpdatedAt.UTC().Format("2006-01-02T15:04:05.999999Z"),
		RoleAssignments:        assignments,
		Groups:                 groups,
		IsGlobalAdmin:          ps.IsGlobalAdmin(),
		PermissionsByEnv:       permissionSetToMap(ps),
		ResourcePermissions:    resourcePermissionsToMap(ps),
		Password:               "",
		LastLogin:              lastLogin,
		AvatarURL:              avatarURL,
		BackdropURL:            backdropURL,
	}
}

func resourcePermissionsToMap(ps *authz.PermissionSet) map[string][]types.ResourceGrant {
	if ps == nil || len(ps.PerResource) == 0 {
		return nil
	}
	out := make(map[string][]types.ResourceGrant, len(ps.PerResource))
	for envID, resources := range ps.PerResource {
		grants := make([]types.ResourceGrant, 0, len(resources))
		for key, perms := range resources {
			list := slices.Collect(maps.Keys(perms))
			slices.Sort(list)
			grants = append(grants, types.ResourceGrant{ //exhaustruct:enforce
				Type:        key.Type,
				ID:          key.ID,
				Permissions: list,
			})
		}
		if len(grants) > 0 {
			out[envID] = grants
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func permissionSetToMap(ps *authz.PermissionSet) map[string][]string {
	out := map[string][]string{}
	if ps == nil {
		return out
	}
	if ps.Sudo {
		out["global"] = []string{"*"}
		return out
	}
	if len(ps.Global) > 0 {
		globals := slices.Collect(maps.Keys(ps.Global))
		out["global"] = globals
	}
	for envID, perms := range ps.PerEnv {
		list := slices.Collect(maps.Keys(perms))
		out[envID] = list
	}
	return out
}

func (s *UserService) GetUser(ctx context.Context, userID string) (*User, error) {
	slog.DebugContext(ctx, "GetUser called", "userId", userID)
	if cached, ok, _ := s.userCache.Get(userID); ok {
		return new(cloneUser(cached)), nil
	}
	gen := s.cacheGen.Load()
	userRecord, err := s.getUser(ctx, userID, s.db.DB)
	if err != nil {
		return nil, err
	}
	s.cacheUser(gen, *userRecord)
	return userRecord, nil
}

func (s *UserService) getUser(ctx context.Context, userID string, tx *gorm.DB) (*User, error) {
	var userRecord User
	err := tx.WithContext(ctx).
		Where("id = ?", userID).
		First(&userRecord).
		Error
	return &userRecord, err
}

func (s *UserService) UploadAvatar(ctx context.Context, userID string, data []byte, mimeType string) error {
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		avatar := UserAvatar{
			UserID:   userID,
			Data:     data,
			MimeType: mimeType,
		}
		if err := tx.Save(&avatar).Error; err != nil {
			return fmt.Errorf("failed to save avatar data: %w", err)
		}

		err := tx.Model(&User{}).
			Where("id = ?", userID).
			Updates(map[string]any{
				"has_avatar": true,
			}).Error
		if err != nil {
			return fmt.Errorf("failed to update user avatar flag: %w", err)
		}
		return nil
	})
	if err == nil {
		s.InvalidateUser(userID)
	}
	return err
}

func (s *UserService) SyncAvatar(ctx context.Context, client *http.Client, userID, picture string) error {
	maxSizeMb := s.settingsService.GetIntSetting(ctx, "avatarMaxUploadSizeMb")
	data, decodeErr := base64.StdEncoding.DecodeString(picture)
	if decodeErr != nil {
		data = []byte(picture)
	}
	if parsed, parseErr := url.Parse(picture); parseErr == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") {
		requestCtx, cancel := context.WithTimeout(ctx, pictureTimeout)
		defer cancel()
		req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, picture, http.NoBody)
		if err != nil {
			return fmt.Errorf("failed to create profile picture request: %w", err)
		}
		res, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("failed to download profile picture: %w", err)
		}
		defer func() {
			_ = res.Body.Close()
		}()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("failed to download profile picture: unexpected status %d", res.StatusCode)
		}
		if data, err = io.ReadAll(io.LimitReader(res.Body, int64(maxSizeMb)<<20+1)); err != nil {
			return fmt.Errorf("failed to read profile picture: %w", err)
		}
	}
	if len(data) > maxSizeMb<<20 {
		return fmt.Errorf("profile picture must not exceed %d MB", maxSizeMb)
	}
	mimeType := http.DetectContentType(data)
	if !slices.Contains(pictureMimeTypes, mimeType) {
		return fmt.Errorf("unsupported profile picture format %s", mimeType)
	}
	stored, storedType, readErr := s.GetAvatar(ctx, userID)
	if readErr == nil && storedType == mimeType && bytes.Equal(stored, data) {
		return nil
	}
	return s.UploadAvatar(ctx, userID, data, mimeType)
}

func (s *UserService) DeleteAvatar(ctx context.Context, userID string) error {
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&UserAvatar{}).Error; err != nil {
			return fmt.Errorf("failed to delete avatar data: %w", err)
		}

		err := tx.Model(&User{}).
			Where("id = ?", userID).
			Updates(map[string]any{
				"has_avatar": false,
			}).Error
		if err != nil {
			return fmt.Errorf("failed to update user avatar flag: %w", err)
		}
		return nil
	})
	if err == nil {
		s.InvalidateUser(userID)
	}
	return err
}

// Returns (nil, "", nil) when the user has no custom avatar.
func (s *UserService) GetAvatar(ctx context.Context, userID string) ([]byte, string, error) {
	u, err := s.GetUserByID(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	if !u.HasAvatar {
		return nil, "", nil
	}
	var avatar UserAvatar
	if loadAvatarErr := s.db.DB.WithContext(ctx).Where("user_id = ?", userID).First(&avatar).Error; loadAvatarErr != nil {
		return nil, "", kit.Ternary(errors.Is(loadAvatarErr, gorm.ErrRecordNotFound), nil, loadAvatarErr)
	}
	return avatar.Data, avatar.MimeType, nil
}

// UploadBackdrop stores the user's background image, replacing any previous upload.
func (s *UserService) UploadBackdrop(ctx context.Context, userID string, r io.Reader) error {
	// Read one byte past the limit so oversized files are rejected without buffering them fully.
	data, readErr := io.ReadAll(io.LimitReader(r, BackdropMaxBytes+1))
	if readErr != nil {
		return fmt.Errorf("failed to read background image: %w", readErr)
	}
	if len(data) > BackdropMaxBytes {
		return ErrBackdropTooLarge
	}
	mimeType := http.DetectContentType(data)
	if !slices.Contains(pictureMimeTypes, mimeType) {
		return ErrBackdropUnsupported
	}
	sum := sha256.Sum256(data)

	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&UserBackdrop{UserID: userID, Data: data, MimeType: mimeType}).Error; err != nil {
			return fmt.Errorf("failed to save background image: %w", err)
		}
		if err := tx.Model(&User{}).Where("id = ?", userID).Update("backdrop_hash", hex.EncodeToString(sum[:8])).Error; err != nil {
			return fmt.Errorf("failed to update user background image hash: %w", err)
		}
		return nil
	})
	if err == nil {
		s.InvalidateUser(userID)
	}
	return err
}

func (s *UserService) DeleteBackdrop(ctx context.Context, userID string) error {
	err := s.db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&UserBackdrop{}).Error; err != nil {
			return fmt.Errorf("failed to delete background image: %w", err)
		}
		if err := tx.Model(&User{}).Where("id = ?", userID).Update("backdrop_hash", nil).Error; err != nil {
			return fmt.Errorf("failed to clear user background image hash: %w", err)
		}
		return nil
	})
	if err == nil {
		s.InvalidateUser(userID)
	}
	return err
}

// GetBackdrop returns the user's uploaded background image, or common.ErrNotFound when none is uploaded.
func (s *UserService) GetBackdrop(ctx context.Context, userID string) ([]byte, string, error) {
	var backdrop UserBackdrop
	if err := s.db.DB.WithContext(ctx).Where("user_id = ?", userID).First(&backdrop).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", common.Classify(common.ErrNotFound, errors.New("no background image uploaded"))
		}
		return nil, "", fmt.Errorf("failed to load background image: %w", err)
	}
	return backdrop.Data, backdrop.MimeType, nil
}
