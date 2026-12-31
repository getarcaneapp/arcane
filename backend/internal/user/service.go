package user

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"golang.org/x/crypto/argon2"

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
		userCache            *cache.Cache[string, database.User]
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
		Username          string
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
	ErrOidcSubjectTaken       = common.Classify(common.ErrConflict, errors.New("oidc subject is already linked to another user"))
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
		userCache: &cache.Cache[string, database.User]{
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

func (s *UserService) cacheUser(gen uint64, u database.User) {
	s.cacheFillMu.Lock()
	defer s.cacheFillMu.Unlock()
	if s.cacheGen.Load() == gen {
		s.userCache.Set(cache.Entry[string, database.User]{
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

func (s *UserService) CreateUser(ctx context.Context, localUser *database.User) (*database.User, error) {
	username, err := normalizeUsername(localUser.Username)
	if err != nil {
		return nil, err
	}
	localUser.Username = username
	localUser.DisplayName = normalizeDisplayName(localUser.DisplayName)
	if localUser.OidcSubjectID == nil {
		email, emailErr := normalizeOptionalEmail(localUser.Email)
		if emailErr != nil {
			return nil, emailErr
		}
		localUser.Email = email
	}

	err = s.db.InTx(ctx, func(tx *database.Queries) error {
		return s.createUserInTx(ctx, tx, localUser)
	})
	if err != nil {
		return nil, err
	}
	return localUser, nil
}

func (s *UserService) createUserInTx(ctx context.Context, tx *database.Queries, localUser *database.User) error {
	now := time.Now()
	localUser.ID = cmp.Or(localUser.ID, uuid.New().String())
	localUser.CreatedAt = cmp.Or(localUser.CreatedAt, now)
	localUser.UpdatedAt = new(now.UTC())
	localUser.TimeFormat = cmp.Or(localUser.TimeFormat, types.TimeFormatAuto)
	if err := s.ClaimUsername(ctx, tx, localUser.Username, ""); err != nil {
		return err
	}
	if localUser.OidcSubjectID == nil {
		if err := s.ensureEmailAvailable(ctx, tx, localUser.ID, localUser.Email); err != nil {
			return err
		}
	}
	if err := tx.CreateUser(ctx, database.CreateUserParams(*localUser)); err != nil {
		return s.saveError(err, "failed to create user")
	}
	return nil
}

func foundUser(user database.User, err error) (*database.User, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return nil, common.ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load user: %w", err)
	}
	return &user, nil
}

func (s *UserService) GetUserByUsername(ctx context.Context, username string) (*database.User, error) {
	return foundUser(s.db.GetUserByUsername(ctx, username))
}

func (s *UserService) GetUserByID(ctx context.Context, id string) (*database.User, error) {
	if parent, ok := ctx.Value(httpx.EnvironmentParentUserKey{}).(*database.User); ok && parent.ID == id {
		return new(*parent), nil
	}
	return foundUser(s.db.GetUser(ctx, id))
}

func (s *UserService) GetUserByOidcSubjectId(ctx context.Context, subjectId string) (*database.User, error) {
	return foundUser(s.db.GetUserByOidcSubject(ctx, &subjectId))
}

func (s *UserService) GetUserByEmail(ctx context.Context, email string) (*database.User, error) {
	// Email addresses are matched case-insensitively; providers often return different casing.
	users, err := s.db.ListUsersByEmail(ctx, email)
	if err != nil {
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

func (s *UserService) lockTarget(ctx context.Context, tx *database.Queries, actorPerms *authz.PermissionSet, targetID string) (*database.User, error) {
	revalidateActor := actorPerms != nil && !actorPerms.Sudo && actorPerms.IsGlobalAdmin()
	actorID := ""
	if revalidateActor {
		actor, ok := handlerutil.CurrentUserFromContext(ctx)
		if !ok || actor == nil || actor.ID == "" {
			return nil, ErrInsufficientPrivilege
		}
		actorID = actor.ID
	}

	userIDs := []string{targetID}
	if actorID != "" && actorID != targetID {
		userIDs = append(userIDs, actorID)
	}
	lockedUsers, err := tx.ListUsersForUpdate(ctx, userIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to lock users: %w", err)
	}
	var target *database.User
	actorFound := actorID == ""
	for i := range lockedUsers {
		if lockedUsers[i].ID == targetID {
			target = &lockedUsers[i]
		}
		actorFound = actorFound || lockedUsers[i].ID == actorID
	}
	if target == nil {
		return nil, common.ErrUserNotFound
	}
	if !actorFound {
		return nil, ErrInsufficientPrivilege
	}

	if actorPerms == nil || actorPerms.Sudo {
		return target, nil
	}
	if revalidateActor {
		currentActorPerms, permsErr := roleInternal.ResolvePermissionsForUsersInDB(ctx, tx, []string{actorID})
		if permsErr != nil {
			return nil, fmt.Errorf("failed to resolve actor permissions: %w", permsErr)
		}
		if currentActorPerms[actorID].IsGlobalAdmin() {
			return target, nil
		}
	}
	targetPerms, err := roleInternal.ResolvePermissionsForUsersInDB(ctx, tx, []string{targetID})
	if err != nil {
		return nil, fmt.Errorf("failed to resolve target permissions: %w", err)
	}
	if targetPerms[targetID].IsGlobalAdmin() {
		return nil, ErrInsufficientPrivilege
	}
	return target, nil
}

func (s *UserService) UpdateProvisionedUser(ctx context.Context, id string, prepare func(*database.User) (database.User, error)) (*database.User, error) {
	var wasDisabled bool
	updated, err := s.updateUserInTx(ctx, id, nil, ScimProvisioning, true, func(current *database.User) (*database.User, error) {
		if targetErr := checkProvisioningTarget(current); targetErr != nil {
			return nil, targetErr
		}
		wasDisabled = current.Disabled
		desired, prepareErr := prepare(current)
		if prepareErr != nil {
			return nil, prepareErr
		}
		desired.DisplayName = normalizeDisplayName(desired.DisplayName)
		return &desired, nil
	})
	if err != nil {
		return nil, err
	}
	if updated.Disabled != wasDisabled {
		slog.InfoContext(ctx, "SCIM user active state changed", "userId", id, "active", !updated.Disabled)
	}
	return updated, nil
}

func checkProvisioningTarget(target *database.User) error {
	if target.IsServiceAccount {
		return common.ErrUserNotFound
	}
	if target.LdapID != nil {
		return ErrLdapManaged
	}
	return nil
}

// UpdateUser applies submitted profile fields and merges preferences against the locked DB row.
func (s *UserService) UpdateUser(ctx context.Context, userID string, patch ProfileUpdate, actorPerms *authz.PermissionSet) (*database.User, error) {
	return s.updateUserInTx(ctx, userID, actorPerms, localWrite, patch.Username != "", func(current *database.User) (*database.User, error) {
		preferences := types.UserPreferences(current.Preferences)
		if patch.Preferences != nil {
			preferences = mergeUserPreferences(preferences, *patch.Preferences)
		}
		if err := validateUserPreferences(&preferences); err != nil {
			return nil, err
		}
		return &database.User{
			Username:    cmp.Or(patch.Username, current.Username),
			DisplayName: normalizeDisplayName(kit.Ternary(patch.UpdateDisplayName, patch.DisplayName, current.DisplayName)),
			Email:       kit.Ternary(patch.UpdateEmail, patch.Email, current.Email),
			Locale:      kit.Ternary(patch.UpdateLocale, patch.Locale, current.Locale),
			TimeFormat:  kit.Ternary(patch.UpdateTimeFormat, patch.TimeFormat, current.TimeFormat),
			FontSize:    kit.Ternary(patch.UpdateFontSize, patch.FontSize, current.FontSize),
			Preferences: database.UserPreferences(preferences),
		}, nil
	})
}

func (s *UserService) updateUserInTx(
	ctx context.Context,
	userID string,
	actorPerms *authz.PermissionSet,
	source WriteSource,
	lockGlobalAdmins bool,
	prepare func(current *database.User) (*database.User, error),
) (*database.User, error) {
	var updated database.User
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if lockGlobalAdmins {
			if err := s.roleService.LockGlobalAdminGuard(ctx, tx); err != nil {
				return err
			}
		}
		current, err := s.lockTarget(ctx, tx, actorPerms, userID)
		if err != nil {
			return err
		}
		desired, err := prepare(current)
		if err != nil {
			return err
		}
		if source == ScimProvisioning && sameProvisionedUser(current, desired) {
			updated = *current
			return nil
		}
		email, err := s.validateProfileChange(ctx, tx, current, desired, source)
		if err != nil {
			return err
		}
		if source == ScimProvisioning {
			updated, err = tx.UpdateProvisionedUser(ctx, database.UpdateProvisionedUserParams{ //exhaustruct:enforce
				ID:             userID,
				Username:       desired.Username,
				DisplayName:    desired.DisplayName,
				Email:          email,
				ScimExternalID: desired.ScimExternalID,
				ScimEmailType:  desired.ScimEmailType,
				ScimGivenName:  desired.ScimGivenName,
				ScimFamilyName: desired.ScimFamilyName,
				Disabled:       desired.Disabled,
				UpdatedAt:      new(time.Now().UTC()),
			})
		} else {
			updated, err = tx.UpdateUserProfile(ctx, database.UpdateUserProfileParams{ //exhaustruct:enforce
				ID:          userID,
				Username:    desired.Username,
				DisplayName: desired.DisplayName,
				Email:       email,
				Locale:      desired.Locale,
				TimeFormat:  desired.TimeFormat,
				FontSize:    desired.FontSize,
				Preferences: desired.Preferences,
				UpdatedAt:   new(time.Now().UTC()),
			})
		}
		if err != nil {
			return s.saveError(err, "failed to update user")
		}
		if source == ScimProvisioning && updated.Disabled {
			if revokeErr := s.revokeSessionsExcept(ctx, tx, userID, ""); revokeErr != nil {
				return revokeErr
			}
			return s.roleService.AssertGlobalAdminExists(ctx, tx)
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

func sameProvisionedUser(current, desired *database.User) bool {
	return current.Username == desired.Username &&
		current.Disabled == desired.Disabled &&
		kit.FromPtr(current.DisplayName) == kit.FromPtr(desired.DisplayName) &&
		kit.FromPtr(current.Email) == kit.FromPtr(desired.Email) &&
		current.ScimExternalID != nil && *current.ScimExternalID == kit.FromPtr(desired.ScimExternalID) &&
		kit.FromPtr(current.ScimEmailType) == kit.FromPtr(desired.ScimEmailType) &&
		kit.FromPtr(current.ScimGivenName) == kit.FromPtr(desired.ScimGivenName) &&
		kit.FromPtr(current.ScimFamilyName) == kit.FromPtr(desired.ScimFamilyName)
}

func (s *UserService) validateProfileChange(ctx context.Context, tx *database.Queries, current, desired *database.User, source WriteSource) (*string, error) {
	trimmedEmail := strings.TrimSpace(kit.FromPtr(desired.Email))
	emailChanged := !strings.EqualFold(kit.FromPtr(current.Email), trimmedEmail)
	profileChanged := desired.Username != current.Username || kit.FromPtr(desired.DisplayName) != kit.FromPtr(current.DisplayName) || emailChanged
	if profileChanged && current.LdapID != nil && s.settingsService.GetBoolSetting(ctx, "ldapEnabled") {
		return nil, ErrLdapManaged
	}
	if desired.Username != current.Username {
		if err := s.ClaimUsername(ctx, tx, desired.Username, current.ID); err != nil {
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
	if ensureErr := s.ensureEmailAvailable(ctx, tx, current.ID, email); ensureErr != nil {
		return nil, ensureErr
	}
	return email, nil
}

func (s *UserService) saveError(err error, action string) error {
	if database.IsDuplicateKeyError(s.db.DB, err) {
		switch {
		case strings.Contains(err.Error(), "username"):
			return ErrUsernameTaken
		case strings.Contains(err.Error(), "oidc_subject_id"):
			return ErrOidcSubjectTaken
		}
	}
	return fmt.Errorf("%s: %w", action, err)
}

func normalizeDisplayName(name *string) *string {
	if name == nil {
		return nil
	}
	return new(normalization.Text(*name, normalization.TextOptions{Trim: true, NFC: true}))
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

func (s *UserService) ClaimUsername(ctx context.Context, tx *database.Queries, username, userID string) error {
	if s.db.Name() == "postgres" {
		if err := tx.LockUsername(ctx, username); err != nil {
			return fmt.Errorf("failed to lock username: %w", err)
		}
	}
	taken, err := tx.UsernameTaken(ctx, database.UsernameTakenParams{Username: username, ExceptID: userID})
	if err != nil {
		return fmt.Errorf("failed to check username availability: %w", err)
	}
	return kit.Ternary[error](taken, ErrUsernameTaken, nil)
}

func (s *UserService) ensureEmailAvailable(ctx context.Context, tx *database.Queries, userID string, email *string) error {
	if kit.FromPtr(email) == "" {
		return nil
	}
	// The email index is not unique, so serialize concurrent claims of the same address until commit.
	if s.db.Name() == "postgres" {
		if err := tx.LockUserEmail(ctx, *email); err != nil {
			return fmt.Errorf("failed to lock email: %w", err)
		}
	}
	taken, err := tx.UserEmailTaken(ctx, database.UserEmailTakenParams{Email: *email, ExceptID: userID})
	if err != nil {
		return fmt.Errorf("failed to check email availability: %w", err)
	}
	return kit.Ternary[error](taken, ErrEmailTaken, nil)
}

func (s *UserService) TouchLastLogin(ctx context.Context, userID string, at time.Time) error {
	//exhaustruct:enforce
	if err := s.db.SetUserLastLogin(ctx, database.SetUserLastLoginParams{
		ID:        userID,
		LastLogin: &at,
		UpdatedAt: new(time.Now().UTC()),
	}); err != nil {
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

func (s *UserService) SetPasswordAndRevokeSessionsExcept(ctx context.Context, localUser *database.User, password, exceptSessionID string, actorPerms *authz.PermissionSet) (*database.User, error) {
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

	var updatedUser database.User
	err = s.db.InTx(ctx, func(tx *database.Queries) error {
		current, lockErr := s.lockTarget(ctx, tx, actorPerms, localUser.ID)
		if lockErr != nil {
			return lockErr
		}
		if current.IsServiceAccount {
			return ErrServiceAccountPassword
		}
		if current.LdapID != nil && s.settingsService.GetBoolSetting(ctx, "ldapEnabled") {
			return ErrLdapManaged
		}
		var updateErr error
		//exhaustruct:enforce
		if updatedUser, updateErr = tx.SetUserPassword(ctx, database.SetUserPasswordParams{
			ID:           current.ID,
			PasswordHash: hashedPassword,
			UpdatedAt:    new(time.Now().UTC()),
		}); updateErr != nil {
			return fmt.Errorf("failed to update user password: %w", updateErr)
		}
		return s.revokeSessionsExcept(ctx, tx, updatedUser.ID, exceptSessionID)
	})
	if err != nil {
		return nil, err
	}
	s.InvalidateUser(updatedUser.ID)
	*localUser = updatedUser
	return localUser, nil
}

func (s *UserService) AttachOidcSubjectTransactional(ctx context.Context, userID, subject string, updateFn func(u *database.User)) (*database.User, error) {
	var out database.User
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		u, err := foundUser(tx.GetUserForUpdate(ctx, userID))
		if err != nil {
			return err
		}
		if u.Disabled {
			return common.ErrUserDisabled
		}
		if current := kit.FromPtr(u.OidcSubjectID); current != "" && current != subject {
			return common.Classify(common.ErrConflict, errors.New("user already linked to another OIDC subject"))
		}

		previousEmail := u.Email
		if updateFn != nil {
			updateFn(u)
		}

		if nextEmail := kit.FromPtr(u.Email); nextEmail != "" && !strings.EqualFold(kit.FromPtr(previousEmail), nextEmail) {
			if emailErr := s.ensureEmailAvailable(ctx, tx, u.ID, u.Email); errors.Is(emailErr, ErrEmailTaken) {
				slog.WarnContext(ctx, "Skipping OIDC email update because email is already used by another user", "userId", userID, "email", nextEmail)
				u.Email = previousEmail
			} else if emailErr != nil {
				return emailErr
			}
		}

		//exhaustruct:enforce
		if out, err = tx.LinkUserOidcSubject(ctx, database.LinkUserOidcSubjectParams{
			ID:                       u.ID,
			OidcSubjectID:            &subject,
			DisplayName:              normalizeDisplayName(u.DisplayName),
			Email:                    u.Email,
			LastLogin:                u.LastLogin,
			OidcAccessToken:          u.OidcAccessToken,
			OidcRefreshToken:         u.OidcRefreshToken,
			OidcAccessTokenExpiresAt: u.OidcAccessTokenExpiresAt,
			UpdatedAt:                new(time.Now().UTC()),
		}); err != nil {
			return s.saveError(err, "failed to persist OIDC merge")
		}
		return nil
	})
	if errors.Is(err, ErrOidcSubjectTaken) {
		slog.WarnContext(ctx, "OIDC subject link rejected by uniqueness constraint", "userId", userID)
	}
	if err != nil {
		return nil, err
	}
	s.InvalidateUser(out.ID)
	return &out, nil
}

func (s *UserService) CreateDefaultAdmin(ctx context.Context, opts DefaultAdminOptions) error {
	admins, err := roleInternal.GlobalAdminsInDB(ctx, s.db.Queries, database.ListGlobalGrantsParams{})
	if err != nil {
		return fmt.Errorf("failed to count global admins: %w", err)
	}
	if len(admins) > 0 {
		return nil
	}

	var adminUserID string
	err = s.db.InTx(ctx, func(tx *database.Queries) error {
		if lockErr := s.roleService.LockGlobalAdminGuard(ctx, tx); lockErr != nil {
			return lockErr
		}
		current, adminsErr := roleInternal.GlobalAdminsInDB(ctx, tx, database.ListGlobalGrantsParams{})
		if adminsErr != nil {
			return fmt.Errorf("failed to count global admins: %w", adminsErr)
		}
		if len(current) > 0 {
			return nil
		}
		hasUsers, usersErr := tx.HasUsers(ctx)
		if usersErr != nil {
			return fmt.Errorf("failed to count users: %w", usersErr)
		}

		if !hasUsers {
			if opts.Password != "" {
				if policyErr := opts.PasswordPolicy.Validate(opts.Password); policyErr != nil {
					return fmt.Errorf("invalid ARCANE_DEFAULT_ADMIN_PASSWORD: %w", policyErr)
				}
			}
			password := cmp.Or(opts.Password, rand.Text())
			if opts.Password == "" {
				if writeErr := writeInitialAdminPassword(ctx, opts.DataDirectory, password); writeErr != nil {
					return writeErr
				}
			}
			hashedPassword, hashErr := s.HashPassword(ctx, password)
			if hashErr != nil {
				return fmt.Errorf("failed to hash default admin password: %w", hashErr)
			}
			admin := &database.User{
				Username:               opts.Username,
				Email:                  new("admin@localhost"),
				DisplayName:            new("Arcane Admin"),
				PasswordHash:           hashedPassword,
				RequiresPasswordChange: opts.Password == "",
			}
			if createErr := s.createUserInTx(ctx, tx, admin); createErr != nil {
				return fmt.Errorf("failed to create default admin user: %w", createErr)
			}
			adminUserID = admin.ID
			slog.InfoContext(ctx, "👑 Default admin user created!")
			slog.InfoContext(ctx, "🔑 Default admin username", "username", opts.Username)
			if opts.Password == "" {
				slog.InfoContext(ctx, "🔑 Default admin password was generated and written to a file", "file", filepath.Join(opts.DataDirectory, InitialAdminPasswordFile))
				slog.InfoContext(ctx, "⚠️  User will be prompted to change password on first login")
			}
			return s.grantDefaultAdminRole(ctx, tx, adminUserID)
		}

		// Users exist but no global admin does (recovery only — the early
		// return above skips this path on healthy installs). See if the default
		// admin is present; if not, leave the install alone.
		existing, lookupErr := tx.GetUserByUsername(ctx, opts.Username)
		if errors.Is(lookupErr, sql.ErrNoRows) {
			return nil
		}
		if lookupErr != nil {
			return fmt.Errorf("failed to look up default admin user: %w", lookupErr)
		}
		adminUserID = existing.ID
		return s.grantDefaultAdminRole(ctx, tx, adminUserID)
	})
	if err != nil {
		return err
	}
	s.roleService.InvalidateUser(adminUserID)
	return nil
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

func (s *UserService) grantDefaultAdminRole(ctx context.Context, tx *database.Queries, adminUserID string) error {
	assignments, err := tx.ListUserAssignments(ctx, database.IDs{adminUserID})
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
	if err = s.roleService.ReplaceUserAssignmentsInDB(ctx, tx, adminUserID, roleInternal.RoleAssignmentSourceManual, manual); err != nil {
		return fmt.Errorf("failed to grant default admin global role: %w", err)
	}
	if err = s.roleService.AssertGlobalAdminExists(ctx, tx); err != nil {
		return fmt.Errorf("failed to grant default admin global role: %w", err)
	}
	slog.InfoContext(ctx, "Default admin granted global Admin role assignment", "userId", adminUserID)
	return nil
}

func (s *UserService) DeleteUser(ctx context.Context, id string, actorPerms *authz.PermissionSet, sources ...WriteSource) error {
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := s.roleService.LockGlobalAdminGuard(ctx, tx); err != nil {
			return err
		}
		target, err := s.lockTarget(ctx, tx, actorPerms, id)
		if err != nil {
			return err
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
		targetPerms, err := roleInternal.ResolvePermissionsForUsersInDB(ctx, tx, []string{id})
		if err != nil {
			return fmt.Errorf("failed to resolve target permissions: %w", err)
		}
		if deleteErr := tx.DeleteUser(ctx, id); deleteErr != nil {
			return fmt.Errorf("failed to delete user: %w", deleteErr)
		}
		if !targetPerms[id].IsGlobalAdmin() {
			return nil
		}
		return s.roleService.AssertGlobalAdminExists(ctx, tx)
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
	var search *string
	if term := strings.TrimSpace(params.Search); term != "" {
		search = new("%" + term + "%")
	}
	offset, limit := params.OffsetLimit()
	users, err := s.db.ListUsers(ctx, database.ListUsersParams{ //exhaustruct:enforce
		Search:    search,
		SortDesc:  kit.Ternary(params.Order == pagination.SortDesc, params.Sort, ""),
		SortAsc:   kit.Ternary(params.Order == pagination.SortDesc, "", params.Sort),
		PageSize:  kit.Ternary(limit < 0, math.MaxInt64, int64(limit)),
		PageStart: int64(offset),
	})
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to paginate users: %w", err)
	}
	totalItems := kit.FromPtr(params.KnownTotal)
	if params.NeedsCount() {
		totalItems = int64(len(users))
		if offset > 0 || len(users) == limit {
			if totalItems, err = s.db.CountUsers(ctx, search); err != nil {
				return nil, pagination.Response{}, fmt.Errorf("failed to paginate users: %w", err)
			}
		}
	}
	users, paginationResp := pagination.Page(params.Params, users, totalItems)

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

func (s *UserService) ToUserResponseDto(ctx context.Context, u database.User) (types.User, error) {
	dto := s.toUserResponseDtos(ctx, []database.User{u})[0]
	if dto.IsGlobalAdmin {
		remaining, err := roleInternal.GlobalAdminsInDB(ctx, s.db.Queries, database.ListGlobalGrantsParams{ExcludedUserID: u.ID})
		if err != nil {
			return types.User{}, fmt.Errorf("failed to check whether user can be deleted: %w", err)
		}
		dto.CanDelete = len(remaining) > 0
	}
	return dto, nil
}

func (s *UserService) toUserResponseDtos(ctx context.Context, users []database.User) []types.User {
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
	assignmentRows, err := s.db.ListUserGroupRoles(ctx, ids)
	if err != nil {
		slog.ErrorContext(ctx, "failed to load group role assignments", "error", err)
	}
	assignments := make(map[string][]types.RoleAssignmentSummary)
	for _, row := range assignmentRows {
		a := row.GroupRoleAssignment
		assignments[a.GroupID] = append(assignments[a.GroupID], types.RoleAssignmentSummary{ //exhaustruct:enforce
			RoleID:        a.RoleID,
			RoleName:      row.RoleName,
			EnvironmentID: a.EnvironmentID,
			ResourceType:  a.ResourceType,
			ResourceID:    a.ResourceID,
			Source:        a.Source,
		})
	}
	rows, err := s.db.ListUserGroups(ctx, ids)
	if err != nil {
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

func toUserResponseDto(u database.User, assignments []types.RoleAssignmentSummary, groups []types.UserGroupSummary, ps *authz.PermissionSet) types.User {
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
		OidcSubjectId:          u.OidcSubjectID,
		LdapID:                 u.LdapID,
		Locale:                 u.Locale,
		TimeFormat:             u.TimeFormat,
		FontSize:               u.FontSize,
		Preferences:            types.UserPreferences(u.Preferences),
		RequiresPasswordChange: u.RequiresPasswordChange,
		Disabled:               u.Disabled,
		CreatedAt:              u.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999Z"),
		UpdatedAt:              cmp.Or(kit.FromPtr(u.UpdatedAt), u.CreatedAt).UTC().Format("2006-01-02T15:04:05.999999Z"),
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

func (s *UserService) GetUser(ctx context.Context, userID string) (*database.User, error) {
	slog.DebugContext(ctx, "GetUser called", "userId", userID)
	if cached, ok, _ := s.userCache.Get(userID); ok {
		return new(cloneUser(cached)), nil
	}
	gen := s.cacheGen.Load()
	userRecord, err := s.db.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	s.cacheUser(gen, userRecord)
	return &userRecord, nil
}

func (s *UserService) UploadAvatar(ctx context.Context, userID string, data []byte, mimeType string) error {
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := setHasAvatar(ctx, tx, userID, true); err != nil {
			return err
		}
		//exhaustruct:enforce
		if err := tx.SaveUserAvatar(ctx, database.SaveUserAvatarParams{
			UserID:   userID,
			Data:     data,
			MimeType: mimeType,
		}); err != nil {
			return fmt.Errorf("failed to save avatar data: %w", err)
		}
		return nil
	})
	if err == nil {
		s.InvalidateUser(userID)
	}
	return err
}

func setHasAvatar(ctx context.Context, tx *database.Queries, userID string, hasAvatar bool) error {
	//exhaustruct:enforce
	updated, err := tx.SetUserHasAvatar(ctx, database.SetUserHasAvatarParams{
		ID:        userID,
		HasAvatar: hasAvatar,
		UpdatedAt: new(time.Now().UTC()),
	})
	if err != nil {
		return fmt.Errorf("failed to update user avatar flag: %w", err)
	}
	return kit.Ternary(updated == 0, common.ErrUserNotFound, nil)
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
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := setHasAvatar(ctx, tx, userID, false); err != nil {
			return err
		}
		if err := tx.DeleteUserAvatar(ctx, userID); err != nil {
			return fmt.Errorf("failed to delete avatar data: %w", err)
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
	avatar, err := s.db.GetUserAvatar(ctx, userID)
	if err != nil {
		return nil, "", kit.Ternary(errors.Is(err, sql.ErrNoRows), nil, err)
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

	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := setBackdropHash(ctx, tx, userID, new(hex.EncodeToString(sum[:8]))); err != nil {
			return err
		}
		//exhaustruct:enforce
		if err := tx.SaveUserBackdrop(ctx, database.SaveUserBackdropParams{
			UserID:   userID,
			Data:     data,
			MimeType: mimeType,
		}); err != nil {
			return fmt.Errorf("failed to save background image: %w", err)
		}
		return nil
	})
	if err == nil {
		s.InvalidateUser(userID)
	}
	return err
}

func setBackdropHash(ctx context.Context, tx *database.Queries, userID string, hash *string) error {
	//exhaustruct:enforce
	updated, err := tx.SetUserBackdropHash(ctx, database.SetUserBackdropHashParams{
		ID:           userID,
		BackdropHash: hash,
		UpdatedAt:    new(time.Now().UTC()),
	})
	if err != nil {
		return fmt.Errorf("failed to update user background image hash: %w", err)
	}
	return kit.Ternary(updated == 0, common.ErrUserNotFound, nil)
}

func (s *UserService) DeleteBackdrop(ctx context.Context, userID string) error {
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if err := setBackdropHash(ctx, tx, userID, nil); err != nil {
			return err
		}
		if err := tx.DeleteUserBackdrop(ctx, userID); err != nil {
			return fmt.Errorf("failed to delete background image: %w", err)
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
	backdrop, err := s.db.GetUserBackdrop(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", common.Classify(common.ErrNotFound, errors.New("no background image uploaded"))
	}
	if err != nil {
		return nil, "", fmt.Errorf("failed to load background image: %w", err)
	}
	return backdrop.Data, backdrop.MimeType, nil
}
