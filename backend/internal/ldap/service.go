package ldap

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/go-ldap/ldap/v3"
	"github.com/jackc/pgx/v5/pgconn"
	"go.uber.org/fx"

	kit "kit.getarcane.app"
	"kit.getarcane.app/normalization"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	groupInternal "getarcane.dev/arcane/v3/internal/group"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	sessionInternal "getarcane.dev/arcane/v3/internal/session"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	userInternal "getarcane.dev/arcane/v3/internal/user"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/validation"
	"getarcane.dev/types/v3"
)

type (
	directory interface {
		Search(searchRequest *ldap.SearchRequest) (*ldap.SearchResult, error)
		SearchWithPaging(searchRequest *ldap.SearchRequest, pagingSize uint32) (*ldap.SearchResult, error)
		Bind(username, password string) error
		Close() error
	}

	LdapService struct {
		db              *database.DB
		settingsService *settingsInternal.SettingsService
		userService     *userInternal.UserService
		roleService     *roleInternal.RoleService
		httpClient      *http.Client
		invalidateUser  environmentInternal.UserInvalidator
		connect         func(*settingsInternal.Settings) (directory, error)
		// syncMu keeps the directory read and its reconciliation together across scheduled and manual syncs.
		syncMu sync.Mutex
	}

	LdapServiceParams struct {
		fx.In

		DB              *database.DB
		SettingsService *settingsInternal.SettingsService
		UserService     *userInternal.UserService
		RoleService     *roleInternal.RoleService
		HTTPClient      *http.Client
		InvalidateUser  environmentInternal.UserInvalidator
	}

	desiredUser struct {
		ldapID      string
		username    string
		email       *string
		displayName *string
		picture     string
		dn          string
	}

	directorySnapshot struct {
		// present holds the ID of every entry read, including entries skipped as unusable.
		present     map[string]struct{}
		memberships map[string][]string
		users       []desiredUser
	}

	syncedUser struct {
		id       string
		username string
		picture  string
		groups   []string
	}

	accessChange struct {
		syncedUser

		assigned []database.UserRoleAssignment
		groupIDs []string
	}
)

const (
	directoryTimeout = 30 * time.Second
	searchPageSize   = 500
	claimAttempts    = 50
	claimRetryDelay  = 10 * time.Millisecond
	uniqueViolation  = "23505"
	deadlockDetected = "40P01"
	skippedChange    = "Skipping LDAP change that would leave no global admin or references a missing role"
)

var (
	errClaimConflict      = errors.New("a username or email was claimed during the LDAP sync")
	ErrLdapDisabled       = common.Classify(common.ErrBadRequest, errors.New("LDAP is not enabled"))
	ErrInvalidCredentials = errors.New("invalid LDAP credentials")
	ErrMissingAttributes  = common.Classify(common.ErrBadRequest, errors.New("LDAP unique identifier and username attributes must be configured"))
	ErrNoDirectoryUsers   = common.Classify(common.ErrConflict, errors.New("LDAP directory returned no usable users while LDAP-managed users exist; refusing to remove them"))
)

func NewLdapService(p LdapServiceParams) (*LdapService, error) {
	httpClient, err := httpx.NewSafeOutboundHTTPClient(p.HTTPClient, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to configure LDAP profile picture client: %w", err)
	}
	return &LdapService{
		db:              p.DB,
		settingsService: p.SettingsService,
		userService:     p.UserService,
		roleService:     p.RoleService,
		httpClient:      httpClient,
		invalidateUser:  p.InvalidateUser,
		connect:         connectDirectory,
	}, nil
}

func connectDirectory(cfg *settingsInternal.Settings) (directory, error) {
	target, err := url.Parse(cfg.LdapUrl.Value)
	if err != nil {
		return nil, common.Classify(common.ErrBadRequest, fmt.Errorf("invalid LDAP URL: %w", err))
	}
	tlsConfig := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: cfg.LdapSkipCertVerify.IsTrue(),
		ServerName:         target.Hostname(),
	}
	conn, err := ldap.DialURL(cfg.LdapUrl.Value, ldap.DialWithTLSConfig(tlsConfig))
	if err != nil {
		return nil, common.Classify(common.ErrUnavailable, fmt.Errorf("failed to connect to LDAP: %w", err))
	}
	conn.SetTimeout(directoryTimeout)
	if target.Scheme == "ldap" && cfg.LdapStartTls.IsTrue() {
		if tlsErr := conn.StartTLS(tlsConfig); tlsErr != nil {
			_ = conn.Close()
			return nil, common.Classify(common.ErrUnavailable, fmt.Errorf("failed to start TLS with LDAP; use ldaps:// or turn off StartTLS: %w", tlsErr))
		}
	}
	if bindErr := conn.Bind(cfg.LdapBindDn.Value, cfg.LdapBindPassword.Value); bindErr != nil {
		_ = conn.Close()
		return nil, common.Classify(common.ErrUnavailable, fmt.Errorf("failed to bind to LDAP as the service account: %w", bindErr))
	}
	return conn, nil
}

func (s *LdapService) SyncAll(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	cfg := s.settingsService.GetSettingsConfig()
	if !cfg.LdapEnabled.IsTrue() {
		return ErrLdapDisabled
	}
	if strings.TrimSpace(cfg.LdapAttributeUserUniqueIdentifier.Value) == "" || strings.TrimSpace(cfg.LdapAttributeUserUsername.Value) == "" {
		return ErrMissingAttributes
	}
	conn, err := s.connect(cfg)
	if err != nil {
		return err
	}
	defer func() {
		_ = conn.Close()
	}()

	snapshot, err := fetchDirectory(ctx, conn, cfg)
	if err != nil {
		return err
	}

	var synced []syncedUser
	var removed []string
	for _, lockFirst := range []bool{false, false, true} {
		err = s.db.InTx(ctx, func(tx *database.Queries) error {
			var txErr error
			synced, removed, txErr = s.reconcile(ctx, tx, snapshot, cfg.LdapSoftDeleteUsers.IsTrue(), lockFirst)
			return txErr
		})
		pgErr, isPgErr := errors.AsType[*pgconn.PgError](err)
		if !errors.Is(err, errClaimConflict) && (!isPgErr || (pgErr.Code != uniqueViolation && pgErr.Code != deadlockDetected)) {
			break
		}
	}
	for _, u := range synced {
		s.userService.InvalidateUser(u.id)
		s.invalidateUser(u.id)
	}
	for _, id := range removed {
		s.userService.InvalidateUser(id)
		s.invalidateUser(id)
	}
	if errors.Is(err, ErrNoDirectoryUsers) {
		return ErrNoDirectoryUsers
	}
	if err != nil {
		return fmt.Errorf("failed to reconcile LDAP users: %w", err)
	}

	for _, u := range synced {
		if u.picture == "" {
			continue
		}
		if pictureErr := s.userService.SyncAvatar(ctx, s.httpClient, u.id, u.picture); pictureErr != nil {
			slog.WarnContext(ctx, "Failed to save LDAP profile picture", "username", u.username, "error", pictureErr)
		}
	}

	slog.InfoContext(ctx, "LDAP sync completed", "users", len(synced), "removed", len(removed))
	return nil
}

func (s *LdapService) Authenticate(ctx context.Context, ldapID, password string) error {
	if password == "" {
		return ErrInvalidCredentials
	}
	cfg := s.settingsService.GetSettingsConfig()
	conn, err := s.connect(cfg)
	if err != nil {
		return err
	}
	defer func() {
		_ = conn.Close()
	}()

	values := []string{ldap.EscapeFilter(ldapID)}
	parsed, parseErr := uuid.Parse(ldapID)
	decoded, decodeErr := base64.StdEncoding.DecodeString(ldapID)
	switch {
	case parseErr == nil && !isTextID(string(parsed[:])):
		values = append(values, ldap.EscapeFilter(string(parsed[:])))
	case decodeErr == nil && len(decoded) != len(uuid.UUID{}) && !isTextID(string(decoded)):
		values = append(values, ldap.EscapeFilter(string(decoded)))
	}
	var alternatives strings.Builder
	for _, value := range values {
		fmt.Fprintf(&alternatives, "(%s=%s)", cfg.LdapAttributeUserUniqueIdentifier.Value, value)
	}

	result, err := conn.Search(&ldap.SearchRequest{
		BaseDN:     cfg.LdapBase.Value,
		Scope:      ldap.ScopeWholeSubtree,
		Filter:     fmt.Sprintf("(&%s(|%s))", cfg.LdapUserSearchFilter.Value, alternatives.String()),
		Attributes: []string{"dn"},
	})
	if err != nil {
		return common.Classify(common.ErrUnavailable, fmt.Errorf("failed to look up LDAP user: %w", err))
	}
	if len(result.Entries) != 1 {
		slog.DebugContext(ctx, "LDAP login lookup did not match exactly one entry", "matches", len(result.Entries))
		return ErrInvalidCredentials
	}

	bindErr := conn.Bind(result.Entries[0].DN, password)
	switch {
	case ldap.IsErrorWithCode(bindErr, ldap.LDAPResultInvalidCredentials):
		return ErrInvalidCredentials
	case bindErr != nil:
		return common.Classify(common.ErrUnavailable, fmt.Errorf("failed to bind as LDAP user: %w", bindErr))
	default:
		return nil
	}
}

func fetchDirectory(ctx context.Context, conn directory, cfg *settingsInternal.Settings) (directorySnapshot, error) {
	idAttr := cfg.LdapAttributeUserUniqueIdentifier.Value
	usernameAttr := cfg.LdapAttributeUserUsername.Value
	result, err := conn.SearchWithPaging(&ldap.SearchRequest{
		BaseDN: cfg.LdapBase.Value,
		Scope:  ldap.ScopeWholeSubtree,
		Filter: cfg.LdapUserSearchFilter.Value,
		Attributes: kit.TrimNonEmpty([]string{
			idAttr,
			usernameAttr,
			cfg.LdapAttributeUserEmail.Value,
			cfg.LdapAttributeUserDisplayName.Value,
			cfg.LdapAttributeUserProfilePicture.Value,
		}),
	}, searchPageSize)
	if err != nil {
		return directorySnapshot{}, common.Classify(common.ErrUnavailable, fmt.Errorf("failed to query LDAP users: %w", err))
	}

	desired := make([]desiredUser, 0, len(result.Entries))
	present := make(map[string]struct{}, len(result.Entries))
	positions := make(map[string]int, len(result.Entries))
	for _, entry := range result.Entries {
		rawID := entry.GetAttributeValue(idAttr)
		if rawID == "" {
			slog.WarnContext(ctx, "Skipping LDAP user without a unique identifier", "dn", entry.DN)
			continue
		}
		ldapID := base64.StdEncoding.EncodeToString([]byte(rawID))
		switch {
		case isTextID(rawID):
			ldapID = rawID
		case len(rawID) == len(uuid.UUID{}):
			ldapID = uuid.UUID([]byte(rawID)).String()
		}
		present[ldapID] = struct{}{}
		username := strings.TrimSpace(entry.GetAttributeValue(usernameAttr))
		if username == "" {
			slog.WarnContext(ctx, "Skipping LDAP user without a username", "dn", entry.DN)
			continue
		}
		email := strings.TrimSpace(entry.GetAttributeValue(cfg.LdapAttributeUserEmail.Value))
		if email != "" && !validation.IsValidUserEmail(email) {
			slog.WarnContext(ctx, "Ignoring invalid LDAP email address", "username", username, "email", email)
		}
		user := desiredUser{
			ldapID:      ldapID,
			username:    username,
			email:       kit.Ternary(validation.IsValidUserEmail(email), &email, nil),
			displayName: new(normalization.Text(cmp.Or(strings.TrimSpace(entry.GetAttributeValue(cfg.LdapAttributeUserDisplayName.Value)), username), normalization.TextOptions{Trim: true, NFC: true})),
			picture:     entry.GetAttributeValue(cfg.LdapAttributeUserProfilePicture.Value),
			dn:          normalizeDN(entry.DN),
		}
		if position, duplicate := positions[ldapID]; duplicate {
			slog.WarnContext(ctx, "LDAP users share a unique identifier; keeping the last one", "dn", entry.DN, "ignoredDn", desired[position].dn)
			desired[position] = user
			continue
		}
		positions[ldapID] = len(desired)
		desired = append(desired, user)
	}

	if strings.TrimSpace(cfg.LdapAttributeGroupName.Value) == "" || strings.TrimSpace(cfg.LdapAttributeGroupMember.Value) == "" {
		return directorySnapshot{users: desired, present: present}, nil
	}
	memberships, err := fetchMemberships(ctx, conn, cfg, desired)
	if err != nil {
		return directorySnapshot{}, err
	}
	return directorySnapshot{users: desired, present: present, memberships: memberships}, nil
}

func fetchMemberships(ctx context.Context, conn directory, cfg *settingsInternal.Settings, desired []desiredUser) (map[string][]string, error) {
	nameAttr := cfg.LdapAttributeGroupName.Value
	memberAttr := cfg.LdapAttributeGroupMember.Value
	result, err := conn.SearchWithPaging(&ldap.SearchRequest{
		BaseDN:     cfg.LdapBase.Value,
		Scope:      ldap.ScopeWholeSubtree,
		Filter:     cfg.LdapUserGroupSearchFilter.Value,
		Attributes: []string{nameAttr, memberAttr},
	}, searchPageSize)
	if err != nil {
		return nil, common.Classify(common.ErrUnavailable, fmt.Errorf("failed to query LDAP groups: %w", err))
	}

	synced := make(map[string]struct{}, len(desired))
	dnsByUsername := make(map[string][]string, len(desired))
	for _, d := range desired {
		synced[d.dn] = struct{}{}
		dnsByUsername[d.username] = append(dnsByUsername[d.username], d.dn)
	}

	matchedMembers := make(map[string][]string, len(desired))
	memberships := make(map[string][]string, len(desired))
	for _, entry := range result.Entries {
		name := strings.TrimSpace(entry.GetAttributeValue(nameAttr))
		if name == "" {
			slog.WarnContext(ctx, "Skipping LDAP group without a name", "dn", entry.DN)
			continue
		}
		for _, member := range entry.GetAttributeValues(memberAttr) {
			matches, matched := matchedMembers[member]
			if !matched {
				matches = dnsByUsername[strings.TrimSpace(member)]
				if _, parseErr := ldap.ParseDN(member); parseErr == nil {
					matches = []string{normalizeDN(member)}
				}
				matchedMembers[member] = matches
			}
			if len(matches) != 1 {
				slog.DebugContext(ctx, "Skipping LDAP group member that does not match exactly one synced user", "group", name, "member", member)
				continue
			}
			if _, found := synced[matches[0]]; !found || slices.Contains(memberships[matches[0]], name) {
				continue
			}
			memberships[matches[0]] = append(memberships[matches[0]], name)
		}
	}
	return memberships, nil
}

func (s *LdapService) reconcile(ctx context.Context, tx *database.Queries, snapshot directorySnapshot, softDelete, lockFirst bool) ([]syncedUser, []string, error) {
	if err := s.roleService.LockGlobalAdminGuard(ctx, tx); err != nil {
		return nil, nil, err
	}
	existing, err := tx.ListLdapUsers(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to load LDAP users: %w", err)
	}
	if len(snapshot.users) == 0 && len(existing) > 0 {
		return nil, nil, ErrNoDirectoryUsers
	}
	byLdapID := make(map[string]database.User, len(existing))
	var missing []database.User
	var writeIDs []string
	for _, u := range existing {
		byLdapID[kit.FromPtr(u.LdapID)] = u
		if _, present := snapshot.present[kit.FromPtr(u.LdapID)]; !present && (!softDelete || !u.Disabled) {
			missing = append(missing, u)
			writeIDs = append(writeIDs, u.ID)
		}
	}
	changed := make([]bool, len(snapshot.users))
	for i, d := range snapshot.users {
		current := byLdapID[d.ldapID]
		changed[i] = current.ID == "" || current.Disabled || current.Username != d.username ||
			kit.FromPtr(current.Email) != kit.FromPtr(d.email) || kit.FromPtr(current.DisplayName) != kit.FromPtr(d.displayName)
		if changed[i] && current.ID != "" {
			writeIDs = append(writeIDs, current.ID)
		}
	}
	claiming := s.db.Provider == "postgres" && slices.Contains(changed, true)
	switch {
	case claiming && lockFirst:
		if err = tx.LockLdapUsers(ctx); err == nil {
			err = tx.LockAllUserClaims(ctx)
		}
	case s.db.Provider == "postgres" && len(writeIDs) > 0:
		_, err = tx.ListUsersForUpdate(ctx, writeIDs)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("failed to lock LDAP users: %w", err)
	}

	writtenAt := time.Now().UTC()
	synced, err := s.upsertUsers(ctx, tx, snapshot, byLdapID, changed, writtenAt)
	if err != nil {
		return nil, nil, err
	}
	var removed []string
	syncRoles := snapshot.memberships != nil && len(synced) > 0
	if syncRoles || len(missing) > 0 {
		admins, adminsErr := roleInternal.GlobalAdminsInDB(ctx, tx, database.ListGlobalGrantsParams{})
		if adminsErr != nil {
			return nil, nil, adminsErr
		}
		if syncRoles {
			if rolesErr := s.assignRoles(ctx, tx, synced, admins); rolesErr != nil {
				return nil, nil, rolesErr
			}
		}
		if removed, err = s.deprovisionUsers(ctx, tx, missing, softDelete, admins); err != nil {
			return nil, nil, err
		}
	}
	if claiming && !lockFirst {
		if claimErr := confirmClaims(ctx, tx, writtenAt); claimErr != nil {
			return nil, nil, claimErr
		}
	}
	return synced, removed, nil
}

func confirmClaims(ctx context.Context, tx *database.Queries, writtenAt time.Time) error {
	for range claimAttempts {
		locked, err := tx.TryLockAllUserClaims(ctx)
		if err != nil {
			return fmt.Errorf("failed to lock usernames and emails: %w", err)
		}
		if locked {
			conflict, conflictErr := tx.HasLdapConflict(ctx, &writtenAt)
			if conflictErr != nil {
				return fmt.Errorf("failed to check LDAP users for conflicts: %w", conflictErr)
			}
			return kit.Ternary[error](conflict, errClaimConflict, nil)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(claimRetryDelay):
		}
	}
	return errClaimConflict
}

func (s *LdapService) upsertUsers(ctx context.Context, tx *database.Queries, snapshot directorySnapshot, byLdapID map[string]database.User, changed []bool, writtenAt time.Time) ([]syncedUser, error) {
	synced := make([]syncedUser, 0, len(snapshot.users))
	for i, d := range snapshot.users {
		current := byLdapID[d.ldapID]
		var taken bool
		var err error
		conflict := "username"
		if current.Username != d.username {
			taken, err = tx.UsernameTaken(ctx, database.UsernameTakenParams{Username: d.username, ExceptID: current.ID})
		}
		if err == nil && !taken && d.email != nil {
			conflict = "email"
			taken, err = tx.UserEmailTaken(ctx, database.UserEmailTakenParams{Email: *d.email, ExceptID: current.ID})
		}
		if err != nil {
			return nil, fmt.Errorf("failed to check LDAP user %s for conflicts: %w", d.username, err)
		}
		if taken && (current.ID == "" || current.Disabled) {
			slog.WarnContext(ctx, "Skipping LDAP user whose username or email is already used by another account", "username", d.username, "conflict", conflict)
			continue
		}

		id := cmp.Or(current.ID, uuid.New().String())
		switch {
		case taken:
			slog.WarnContext(ctx, "Keeping the old profile of LDAP user whose new username or email is already used by another account", "username", d.username, "conflict", conflict)
		case current.ID == "":
			if createErr := tx.CreateUser(ctx, database.CreateUserParams{
				ID:          id,
				Username:    d.username,
				DisplayName: d.displayName,
				Email:       d.email,
				CreatedAt:   time.Now(),
				UpdatedAt:   &writtenAt,
				TimeFormat:  types.TimeFormatAuto,
				LdapID:      new(d.ldapID),
			}); createErr != nil {
				return nil, fmt.Errorf("failed to create LDAP user %s: %w", d.username, createErr)
			}
		case changed[i]:
			//exhaustruct:enforce
			if updateErr := tx.UpdateLdapUser(ctx, database.UpdateLdapUserParams{
				ID:          id,
				Username:    d.username,
				DisplayName: d.displayName,
				Email:       d.email,
				UpdatedAt:   &writtenAt,
			}); updateErr != nil {
				return nil, fmt.Errorf("failed to update LDAP user %s: %w", d.username, updateErr)
			}
		}
		if current.Disabled {
			slog.InfoContext(ctx, "Re-enabled LDAP user found in the directory again", "username", d.username)
		}
		synced = append(synced, syncedUser{
			id:       id,
			username: d.username,
			picture:  d.picture,
			groups:   snapshot.memberships[d.dn],
		})
	}
	return synced, nil
}

func (s *LdapService) deprovisionUsers(ctx context.Context, tx *database.Queries, missing []database.User, softDelete bool, admins roleInternal.GlobalAdminSet) ([]string, error) {
	removed := make([]string, 0, len(missing))
	for _, u := range missing {
		if err := admins.Remove(u.ID); err != nil {
			slog.WarnContext(ctx, skippedChange, "username", u.Username, "error", err)
			continue
		}
		if softDelete {
			//exhaustruct:enforce
			if err := tx.DisableUser(ctx, database.DisableUserParams{ID: u.ID, UpdatedAt: new(time.Now().UTC())}); err != nil {
				return nil, fmt.Errorf("failed to disable LDAP user %s: %w", u.Username, err)
			}
			if err := sessionInternal.RevokeAllUserSessionsExceptInDB(ctx, tx, u.ID, ""); err != nil {
				return nil, fmt.Errorf("failed to revoke sessions of LDAP user %s: %w", u.Username, err)
			}
			if err := s.roleService.ReplaceUserAssignmentsInDB(ctx, tx, u.ID, roleInternal.RoleAssignmentSourceLdap, nil); err != nil {
				return nil, fmt.Errorf("failed to clear roles of LDAP user %s: %w", u.Username, err)
			}
			if err := groupInternal.SyncUserMembershipsInDB(ctx, tx, groupInternal.MembershipSync{UserID: u.ID, Source: groupInternal.SourceLdap}); err != nil {
				return nil, fmt.Errorf("failed to clear group memberships of LDAP user %s: %w", u.Username, err)
			}
		} else if err := tx.DeleteUser(ctx, u.ID); err != nil {
			return nil, fmt.Errorf("failed to delete LDAP user %s: %w", u.Username, err)
		}
		slog.InfoContext(ctx, "Removed LDAP user missing from the directory", "username", u.Username, "action", kit.Ternary(softDelete, "disabled", "deleted"))
		removed = append(removed, u.ID)
	}
	return removed, nil
}

func (s *LdapService) assignRoles(ctx context.Context, tx *database.Queries, synced []syncedUser, admins roleInternal.GlobalAdminSet) error {
	claimGroups, err := groupInternal.LoadClaimGroupsInDB(ctx, tx)
	if err != nil {
		return err
	}
	changes, err := findAccessChanges(ctx, tx, synced, claimGroups)
	if err != nil || len(changes) == 0 {
		return err
	}
	becomesAdmin, err := findNextAdmins(ctx, tx, changes)
	if err != nil {
		return err
	}
	// Grant new global admins before revoking old ones so a handoff passes the last-admin guard.
	slices.SortStableFunc(changes, func(a, b accessChange) int {
		return kit.Ternary(becomesAdmin[a.id], 0, 1) - kit.Ternary(becomesAdmin[b.id], 0, 1)
	})

	for _, change := range changes {
		_, wasAdmin := admins[change.id]
		var changeErr error
		if !becomesAdmin[change.id] {
			changeErr = admins.Remove(change.id)
		}
		if changeErr == nil {
			changeErr = s.roleService.ReplaceUserAssignmentsInDB(ctx, tx, change.id, roleInternal.RoleAssignmentSourceLdap, change.assigned)
			if changeErr != nil && wasAdmin {
				admins[change.id] = struct{}{}
			}
		}
		if errors.Is(changeErr, common.ErrNoGlobalAdminRemains) || errors.Is(changeErr, common.ErrInvalidRoleAssignment) {
			slog.WarnContext(ctx, skippedChange, "username", change.username, "error", changeErr)
			continue
		}
		if changeErr == nil {
			changeErr = groupInternal.SyncUserMembershipsInDB(ctx, tx, groupInternal.MembershipSync{
				ClaimGroups: claimGroups,
				UserID:      change.id,
				Source:      groupInternal.SourceLdap,
				Claims:      change.groups,
			})
		}
		if changeErr != nil {
			return fmt.Errorf("failed to sync roles for LDAP user %s: %w", change.username, changeErr)
		}
		if becomesAdmin[change.id] {
			admins[change.id] = struct{}{}
		}
	}
	return nil
}

func findAccessChanges(ctx context.Context, tx *database.Queries, synced []syncedUser, claimGroups map[string][]string) ([]accessChange, error) {
	mappings, err := tx.ListOidcRoleMappings(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list role mappings: %w", err)
	}
	access, err := tx.ListSyncedAccess(ctx, roleInternal.RoleAssignmentSourceLdap)
	if err != nil {
		return nil, fmt.Errorf("failed to load current LDAP roles and groups: %w", err)
	}
	current := make(map[string]map[database.ListSyncedAccessRow]struct{}, len(synced))
	for _, row := range access {
		if current[row.UserID] == nil {
			current[row.UserID] = make(map[database.ListSyncedAccessRow]struct{})
		}
		current[row.UserID][row] = struct{}{}
	}

	var changes []accessChange
	for _, u := range synced {
		assigned := roleInternal.MappedAssignments(mappings, u.groups)
		var groupIDs []string
		wanted := make(map[database.ListSyncedAccessRow]struct{}, len(current[u.id]))
		for _, a := range assigned {
			wanted[database.ListSyncedAccessRow{UserID: u.id, RoleID: a.RoleID, EnvironmentID: kit.FromPtr(a.EnvironmentID)}] = struct{}{}
		}
		for _, claim := range u.groups {
			for _, groupID := range claimGroups[strings.ToLower(strings.TrimSpace(claim))] {
				wanted[database.ListSyncedAccessRow{UserID: u.id, GroupID: groupID}] = struct{}{}
				groupIDs = append(groupIDs, groupID)
			}
		}
		if !maps.Equal(current[u.id], wanted) {
			changes = append(changes, accessChange{syncedUser: u, assigned: assigned, groupIDs: groupIDs})
		}
	}
	return changes, nil
}

func findNextAdmins(ctx context.Context, tx *database.Queries, changes []accessChange) (map[string]bool, error) {
	roles, err := tx.ListAllRoles(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list roles: %w", err)
	}
	permissions := make(map[string][]string, len(roles))
	for _, r := range roles {
		permissions[r.ID] = r.Permissions
	}
	groupRoles, err := tx.ListGlobalGroupRoles(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to load group global role mappings: %w", err)
	}
	rolesByGroup := make(map[string][]string)
	for _, row := range groupRoles {
		rolesByGroup[row.GroupID] = append(rolesByGroup[row.GroupID], row.RoleID)
	}
	kept, err := tx.ListGlobalGrants(ctx, database.ListGlobalGrantsParams{ExcludedSource: new(roleInternal.RoleAssignmentSourceLdap)})
	if err != nil {
		return nil, fmt.Errorf("failed to load the other roles of LDAP users: %w", err)
	}
	globalRoles := make(map[string][]string, len(kept))
	for _, grant := range kept {
		globalRoles[grant.UserID] = append(globalRoles[grant.UserID], grant.RoleID)
	}

	becomesAdmin := make(map[string]bool, len(changes))
	for _, change := range changes {
		roleIDs := globalRoles[change.id]
		for _, a := range change.assigned {
			if a.EnvironmentID == nil {
				roleIDs = append(roleIDs, a.RoleID)
			}
		}
		for _, groupID := range change.groupIDs {
			roleIDs = append(roleIDs, rolesByGroup[groupID]...)
		}
		granted := authz.NewPermissionSet()
		for _, roleID := range kit.Unique(roleIDs) {
			granted.AddGlobal(permissions[roleID]...)
		}
		becomesAdmin[change.id] = granted.IsGlobalAdmin()
	}
	return becomesAdmin, nil
}
