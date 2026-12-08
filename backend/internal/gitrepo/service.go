package gitrepo

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/samber/mo"

	kit "kit.getarcane.app"
	"kit.getarcane.app/builds/pkg/contextsource"
	"kit.getarcane.app/normalization"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/gitutil"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/sqlite"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/arcane/v3/pkg/update"
	"getarcane.dev/arcane/v3/pkg/validation"
	"getarcane.dev/types/v3"
)

type (
	GitRepositoryService struct {
		*git.Client

		db              *database.DB
		eventService    *event.EventService
		settingsService *settings.SettingsService
	}

	RepositoryUpdate struct {
		Submitted map[string]bool
		Actor     types.Actor
		Request   types.GitRepository
	}
)

const (
	defaultCommitAuthorName  = "Arcane"
	defaultCommitAuthorEmail = "arcane@localhost"
)

func NewGitRepositoryService(db *database.DB, workDir string, eventService *event.EventService, settingsService *settings.SettingsService) *GitRepositoryService {
	return &GitRepositoryService{
		Client:          git.NewClient(workDir),
		db:              db,
		eventService:    eventService,
		settingsService: settingsService,
	}
}

func (s *GitRepositoryService) GetRepositoriesPaginated(ctx context.Context, params pagination.QueryParams) ([]types.GitRepository, pagination.Response, error) {
	var repositories []GitRepository
	q := s.db.WithContext(ctx).Model(&GitRepository{})

	q = pagination.ApplyLikeSearch(q, params.Search, "name LIKE ? OR url LIKE ? OR COALESCE(description, '') LIKE ?")

	q = pagination.ApplyBooleanFilter(q, "enabled", params.Filters["enabled"])
	q = pagination.ApplyFilter(q, "auth_type", params.Filters["authType"])

	out, paginationResp, err := params.PaginateSortAndMapDB[GitRepository, types.GitRepository](q, &repositories)
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to list git repositories: %w", err)
	}

	return out, paginationResp, nil
}

func (s *GitRepositoryService) GetRepositoryByID(ctx context.Context, id string) (*GitRepository, error) {
	return sqlite.FirstWhere[GitRepository](ctx, s.db.DB, common.Classify(common.ErrNotFound, errors.New("repository not found")), "id = ?", id)
}

func (s *GitRepositoryService) GetRepositoryByName(ctx context.Context, name string) (*GitRepository, error) {
	return sqlite.FirstWhere[GitRepository](ctx, s.db.DB, common.Classify(common.ErrNotFound, errors.New("repository not found")), "name = ?", name)
}

func (s *GitRepositoryService) logRepositoryEvent(
	ctx context.Context,
	repository *GitRepository,
	actor types.Actor,
	eventType event.EventType,
	severity event.EventSeverity,
	title, description string,
) {
	_, _ = s.eventService.CreateEvent(ctx, event.CreateEventRequest{
		Type:         eventType,
		Severity:     severity,
		Title:        title,
		Description:  description,
		ResourceType: new("git_repository"),
		ResourceID:   new(repository.ID),
		ResourceName: new(repository.Name),
		UserID:       new(actor.ID),
		Username:     new(actor.Username),
	})
}

func (s *GitRepositoryService) FindEnabledRepositoryByURL(ctx context.Context, rawURL string) (*GitRepository, error) {
	normalizedURL := contextsource.NormalizeGitBuildContextSourceForMatch(rawURL)
	if normalizedURL == "" {
		return nil, nil
	}

	likePrefix := normalizedURL
	if idx := strings.Index(likePrefix, "#"); idx >= 0 {
		likePrefix = likePrefix[:idx]
	}
	likePrefix = strings.TrimSuffix(likePrefix, "/")

	var repositories []GitRepository
	query := s.db.WithContext(ctx).Where("enabled = ?", true)
	if likePrefix != "" {
		query = query.Where("url = ? OR url = ? OR url LIKE ? OR url LIKE ?", rawURL, normalizedURL, likePrefix+"%", likePrefix+"/%")
	}
	if err := query.Find(&repositories).Error; err != nil {
		return nil, fmt.Errorf("failed to list repositories: %w", err)
	}

	for i := range repositories {
		if contextsource.NormalizeGitBuildContextSourceForMatch(repositories[i].URL) == normalizedURL {
			return new(repositories[i]), nil
		}
	}

	return nil, nil
}

// The URL is stored and shown in plain text, so it must not carry a secret.
func validateURLHasNoPassword(rawURL string) error {
	if git.URLHasPassword(rawURL) {
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "url", Err: errors.New("repository URL must not contain a password or token; use the token field instead")})
	}
	return nil
}

func validateAuthSettings(authType, sshHostKeyVerification *string) error {
	if authType != nil && !slices.Contains([]string{"none", "http", "ssh"}, *authType) {
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "authType", Err: fmt.Errorf("unsupported authentication type %q", *authType)})
	}
	if sshHostKeyVerification != nil && !slices.Contains([]string{"", git.SSHHostKeyVerificationStrict, git.SSHHostKeyVerificationAcceptNew, git.SSHHostKeyVerificationSkip}, *sshHostKeyVerification) {
		return common.Classify(common.ErrValidation, &types.FieldError{Field: "sshHostKeyVerification", Err: fmt.Errorf("unsupported SSH host key verification %q", *sshHostKeyVerification)})
	}
	return nil
}

func (s *GitRepositoryService) CreateRepository(ctx context.Context, req types.GitRepository, submitted map[string]bool, actor types.Actor) (*GitRepository, error) {
	if err := normalization.Normalize(&req); err != nil {
		return nil, err
	}
	switch {
	case req.Name == "":
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "name", Err: errors.New("repository name is required")})
	case req.URL == "":
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "url", Err: errors.New("repository URL is required")})
	case req.AuthType == "":
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "authType", Err: errors.New("authentication type is required")})
	}
	if err := validateURLHasNoPassword(req.URL); err != nil {
		return nil, err
	}
	if err := validateAuthSettings(&req.AuthType, &req.SSHHostKeyVerification); err != nil {
		return nil, err
	}
	var encryptedToken, encryptedSSHKey, encryptedSigningKey, encryptedPassphrase string
	if req.Token != "" {
		encrypted, err := crypto.Encrypt(req.Token)
		if err != nil {
			return nil, fmt.Errorf("failed to encrypt token: %w", err)
		}
		encryptedToken = encrypted
	}
	if req.SSHKey != "" {
		encrypted, err := crypto.Encrypt(req.SSHKey)
		if err != nil {
			return nil, fmt.Errorf("failed to encrypt SSH key: %w", err)
		}
		encryptedSSHKey = encrypted
	}
	if req.SigningKey != "" {
		var err error
		encryptedSigningKey, encryptedPassphrase, err = encryptSigningKey(req.SigningKey, req.SigningKeyPassphrase)
		if err != nil {
			return nil, err
		}
	}

	repository := GitRepository{
		Name:                   req.Name,
		URL:                    req.URL,
		Provider:               req.Provider,
		AuthType:               req.AuthType,
		Username:               req.Username,
		Token:                  encryptedToken,
		SSHKey:                 encryptedSSHKey,
		SSHHostKeyVerification: cmp.Or(req.SSHHostKeyVerification, "accept_new"),
		CommitAuthorName:       req.CommitAuthorName,
		CommitAuthorEmail:      req.CommitAuthorEmail,
		SigningKey:             encryptedSigningKey,
		SigningKeyPassphrase:   encryptedPassphrase,
		Description:            req.Description,
		Enabled:                kit.Ternary(submitted["enabled"], req.Enabled, true),
	}

	if err := s.db.WithContext(ctx).Create(&repository).Error; err != nil {
		return nil, fmt.Errorf("failed to create repository: %w", err)
	}

	s.logRepositoryEvent(ctx, &repository, actor, event.EventTypeGitRepositoryCreate, event.EventSeveritySuccess,
		"Git repository created", fmt.Sprintf("Created git repository '%s' (%s)", repository.Name, repository.URL))

	return &repository, nil
}

func (s *GitRepositoryService) UpdateRepository(ctx context.Context, id string, change RepositoryUpdate) (*GitRepository, error) {
	if err := normalization.Normalize(&change.Request); err != nil {
		return nil, err
	}
	repository, err := s.GetRepositoryByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if change.Submitted["url"] {
		if validateURLErr := validateURLHasNoPassword(change.Request.URL); validateURLErr != nil {
			return nil, validateURLErr
		}
	}

	if validateAuthErr := validateAuthSettings(
		kit.Ternary(change.Submitted["authType"], &change.Request.AuthType, nil),
		kit.Ternary(change.Submitted["sshHostKeyVerification"], &change.Request.SSHHostKeyVerification, nil),
	); validateAuthErr != nil {
		return nil, validateAuthErr
	}

	if validateCredentialTargetChangeErr := validation.ValidateCredentialTargetChange(
		"repository URL",
		repository.URL,
		kit.Ternary(change.Submitted["url"], &change.Request.URL, nil),
		nil,
		map[string]bool{
			"sshKey": repository.SSHKey != "",
			"token":  repository.Token != "",
		},
		map[string]bool{
			"sshKey": change.Submitted["sshKey"],
			"token":  change.Submitted["token"],
		},
	); validateCredentialTargetChangeErr != nil {
		return nil, validateCredentialTargetChangeErr
	}

	updates := make(map[string]any)
	for field, update := range map[string]struct {
		value  any
		column string
	}{
		"name":                   {column: "name", value: change.Request.Name},
		"url":                    {column: "url", value: change.Request.URL},
		"provider":               {column: "provider", value: change.Request.Provider},
		"authType":               {column: "auth_type", value: change.Request.AuthType},
		"username":               {column: "username", value: change.Request.Username},
		"description":            {column: "description", value: change.Request.Description},
		"enabled":                {column: "enabled", value: change.Request.Enabled},
		"sshHostKeyVerification": {column: "ssh_host_key_verification", value: change.Request.SSHHostKeyVerification},
		"commitAuthorName":       {column: "commit_author_name", value: change.Request.CommitAuthorName},
		"commitAuthorEmail":      {column: "commit_author_email", value: change.Request.CommitAuthorEmail},
	} {
		if change.Submitted[field] {
			updates[update.column] = update.value
		}
	}

	if change.Submitted["token"] {
		if change.Request.Token == "" {
			updates["token"] = ""
		} else {
			encrypted, encryptErr := crypto.Encrypt(change.Request.Token)
			if encryptErr != nil {
				return nil, fmt.Errorf("failed to encrypt token: %w", encryptErr)
			}
			updates["token"] = encrypted
		}
	}

	if change.Submitted["sshKey"] {
		if change.Request.SSHKey == "" {
			updates["ssh_key"] = ""
		} else {
			encrypted, encryptSSHKeyErr := crypto.Encrypt(change.Request.SSHKey)
			if encryptSSHKeyErr != nil {
				return nil, fmt.Errorf("failed to encrypt SSH key: %w", encryptSSHKeyErr)
			}
			updates["ssh_key"] = encrypted
		}
	}

	if applySigningKeyUpdateErr := applySigningKeyUpdate(repository, change.Request, change.Submitted, updates); applySigningKeyUpdateErr != nil {
		return nil, applySigningKeyUpdateErr
	}

	if len(updates) > 0 {
		if updateRepositoryErr := s.db.WithContext(ctx).Model(repository).Updates(updates).Error; updateRepositoryErr != nil {
			return nil, fmt.Errorf("failed to update repository: %w", updateRepositoryErr)
		}

		s.logRepositoryEvent(ctx, repository, change.Actor, event.EventTypeGitRepositoryUpdate, event.EventSeveritySuccess,
			"Git repository updated", fmt.Sprintf("Updated git repository '%s'", repository.Name))
	}

	return s.GetRepositoryByID(ctx, id)
}

func (s *GitRepositoryService) DeleteRepository(ctx context.Context, id string, actor types.Actor) error {
	var count int64
	if err := s.db.WithContext(ctx).Table("gitops_syncs").Where("repository_id = ?", id).Count(&count).Error; err != nil {
		return fmt.Errorf("failed to check repository usage: %w", err)
	}

	if count > 0 {
		return common.Classify(common.ErrConflict, fmt.Errorf("repository is used by %d sync configuration(s)", count))
	}

	repository, err := s.GetRepositoryByID(ctx, id)
	if err != nil {
		return err
	}

	if deleteRepositoryErr := s.db.WithContext(ctx).Where("id = ?", id).Delete(&GitRepository{}).Error; deleteRepositoryErr != nil {
		return fmt.Errorf("failed to delete repository: %w", deleteRepositoryErr)
	}

	s.logRepositoryEvent(ctx, repository, actor, event.EventTypeGitRepositoryDelete, event.EventSeverityInfo,
		"Git repository deleted", fmt.Sprintf("Deleted git repository '%s'", repository.Name))

	return nil
}

func (s *GitRepositoryService) TestConnection(ctx context.Context, id, branch string, actor types.Actor) error {
	localSettings := s.settingsService.GetSettingsConfig()
	ctx, cancel := context.WithTimeout(ctx, timeouts.GetDuration(localSettings.GitOperationTimeout.AsInt(), timeouts.DefaultGitOperation))
	defer cancel()

	repository, err := s.GetRepositoryByID(ctx, id)
	if err != nil {
		return err
	}

	authConfig, err := s.GetAuthConfig(ctx, repository)
	if err != nil {
		return err
	}

	err = s.Client.TestConnection(ctx, repository.URL, branch, authConfig)
	if err != nil {
		s.logRepositoryEvent(ctx, repository, actor, event.EventTypeGitRepositoryError, event.EventSeverityError,
			"Git repository connection test failed", fmt.Sprintf("Failed to connect to repository '%s': %s", repository.Name, err.Error()))
		return err
	}

	s.logRepositoryEvent(ctx, repository, actor, event.EventTypeGitRepositoryTest, event.EventSeveritySuccess,
		"Git repository connection successful", fmt.Sprintf("Successfully connected to repository '%s'", repository.Name))

	return nil
}

func (s *GitRepositoryService) GetAuthConfig(ctx context.Context, repository *GitRepository) (git.AuthConfig, error) {
	var token, sshKey string
	if repository.Token != "" {
		decrypted, err := crypto.Decrypt(repository.Token)
		if err != nil {
			return git.AuthConfig{}, fmt.Errorf("failed to decrypt token: %w", err)
		}
		token = decrypted
	}
	if repository.SSHKey != "" {
		decrypted, err := crypto.Decrypt(repository.SSHKey)
		if err != nil {
			return git.AuthConfig{}, fmt.Errorf("failed to decrypt SSH key: %w", err)
		}
		sshKey = decrypted
	}

	return git.AuthConfig{
		AuthType:               repository.AuthType,
		Username:               repository.Username,
		Token:                  token,
		SSHKey:                 sshKey,
		SSHHostKeyVerification: repository.SSHHostKeyVerification,
	}, nil
}

func (s *GitRepositoryService) GetCommitIdentity(ctx context.Context, repository *GitRepository) (git.CommitIdentity, error) {
	name := cmp.Or(repository.CommitAuthorName, defaultCommitAuthorName)
	email := cmp.Or(repository.CommitAuthorEmail, defaultCommitAuthorEmail)
	if repository.SigningKey == "" {
		return git.CommitIdentity{Name: name, Email: email}, nil
	}
	armored, err := crypto.Decrypt(repository.SigningKey)
	if err != nil {
		return git.CommitIdentity{}, fmt.Errorf("failed to decrypt signing key: %w", err)
	}
	passphrase := ""
	if repository.SigningKeyPassphrase != "" {
		if passphrase, err = crypto.Decrypt(repository.SigningKeyPassphrase); err != nil {
			return git.CommitIdentity{}, fmt.Errorf("failed to decrypt signing key passphrase: %w", err)
		}
	}
	signKey, err := git.ParseSigningKey(armored, passphrase)
	if err != nil {
		return git.CommitIdentity{}, err
	}
	return git.CommitIdentity{
		Name:    name,
		Email:   email,
		SignKey: signKey,
	}, nil
}

func encryptSigningKey(armored, passphrase string) (string, string, error) {
	if _, err := git.ParseSigningKey(armored, passphrase); err != nil {
		return "", "", common.Classify(common.ErrValidation, &types.FieldError{Field: "signingKey", Err: err})
	}
	encryptedKey, err := crypto.Encrypt(armored)
	if err != nil {
		return "", "", fmt.Errorf("failed to encrypt signing key: %w", err)
	}
	encryptedPassphrase := ""
	if passphrase != "" {
		if encryptedPassphrase, err = crypto.Encrypt(passphrase); err != nil {
			return "", "", fmt.Errorf("failed to encrypt signing key passphrase: %w", err)
		}
	}
	return encryptedKey, encryptedPassphrase, nil
}

func applySigningKeyUpdate(current *GitRepository, req types.GitRepository, submitted map[string]bool, updates map[string]any) error {
	if !submitted["signingKey"] && !submitted["signingKeyPassphrase"] {
		return nil
	}
	if submitted["signingKey"] && req.SigningKey == "" {
		updates["signing_key"] = ""
		updates["signing_key_passphrase"] = ""
		return nil
	}
	armored := req.SigningKey
	if !submitted["signingKey"] && current.SigningKey != "" {
		decrypted, err := crypto.Decrypt(current.SigningKey)
		if err != nil {
			return fmt.Errorf("failed to decrypt signing key: %w", err)
		}
		armored = decrypted
	}
	if armored == "" {
		return nil
	}
	passphrase := req.SigningKeyPassphrase
	if !submitted["signingKeyPassphrase"] && current.SigningKeyPassphrase != "" {
		decrypted, err := crypto.Decrypt(current.SigningKeyPassphrase)
		if err != nil {
			return fmt.Errorf("failed to decrypt signing key passphrase: %w", err)
		}
		passphrase = decrypted
	}
	encryptedKey, encryptedPassphrase, err := encryptSigningKey(armored, passphrase)
	if err != nil {
		return err
	}
	updates["signing_key"] = encryptedKey
	updates["signing_key_passphrase"] = encryptedPassphrase
	return nil
}

func (s *GitRepositoryService) ListBranches(ctx context.Context, id string) ([]types.GitBranchInfo, error) {
	localSettings := s.settingsService.GetSettingsConfig()
	listCtx, cancel := context.WithTimeout(ctx, timeouts.GetDuration(localSettings.GitOperationTimeout.AsInt(), timeouts.DefaultGitOperation))
	defer cancel()

	repository, err := s.GetRepositoryByID(listCtx, id)
	if err != nil {
		return nil, err
	}

	authConfig, err := s.GetAuthConfig(listCtx, repository)
	if err != nil {
		return nil, err
	}

	branches, err := s.Client.ListBranches(listCtx, repository.URL, authConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to list branches: %w", err)
	}

	var result []types.GitBranchInfo
	for _, branch := range branches {
		result = append(result, types.GitBranchInfo{
			Name:      branch.Name,
			IsDefault: branch.IsDefault,
		})
	}

	return result, nil
}

func (s *GitRepositoryService) BrowseFiles(ctx context.Context, id, branch, path string) (*types.GitOpsBrowseResponse, error) {
	localSettings := s.settingsService.GetSettingsConfig()
	ctx, cancel := context.WithTimeout(ctx, timeouts.GetDuration(localSettings.GitOperationTimeout.AsInt(), timeouts.DefaultGitOperation))
	defer cancel()

	repository, err := s.GetRepositoryByID(ctx, id)
	if err != nil {
		return nil, err
	}

	authConfig, err := s.GetAuthConfig(ctx, repository)
	if err != nil {
		return nil, err
	}

	repoPath, err := s.Clone(ctx, repository.URL, branch, authConfig, 1)
	if err != nil {
		return nil, fmt.Errorf("failed to clone repository: %w", err)
	}
	defer s.Discard(ctx, repoPath)

	files, err := s.BrowseTree(ctx, repoPath, path)
	if err != nil {
		return nil, err
	}

	return &types.GitOpsBrowseResponse{
		Path:  path,
		Files: files,
	}, nil
}

func (s *GitRepositoryService) SyncRepositories(ctx context.Context, syncItems []types.GitRepositorySync) error {
	if err := normalization.Normalize(&syncItems); err != nil {
		return err
	}
	existingMap, err := s.getExistingRepositoriesMap(ctx)
	if err != nil {
		return err
	}

	syncedIDs := make(map[string]bool)

	for _, item := range syncItems {
		syncedIDs[item.ID] = true

		if processSyncItemErr := s.processSyncItem(ctx, item, existingMap); processSyncItemErr != nil {
			return processSyncItemErr
		}
	}

	return s.deleteUnsynced(ctx, existingMap, syncedIDs)
}

func (s *GitRepositoryService) getExistingRepositoriesMap(ctx context.Context) (map[string]*GitRepository, error) {
	var existing []GitRepository
	if err := s.db.WithContext(ctx).Find(&existing).Error; err != nil {
		return nil, fmt.Errorf("failed to get existing repositories: %w", err)
	}

	existingMap := make(map[string]*GitRepository)
	for i := range existing {
		existingMap[existing[i].ID] = &existing[i]
	}
	return existingMap, nil
}

func (s *GitRepositoryService) processSyncItem(ctx context.Context, item types.GitRepositorySync, existingMap map[string]*GitRepository) error {
	existing, exists := existingMap[item.ID]
	if exists {
		return s.updateExistingRepository(ctx, item, existing)
	}
	return s.createNewRepository(ctx, item)
}

func (s *GitRepositoryService) updateExistingRepository(ctx context.Context, item types.GitRepositorySync, existing *GitRepository) error {
	needsUpdate, err := s.checkRepositoryNeedsUpdate(item, existing)
	if err != nil {
		return fmt.Errorf("failed to reconcile repository %s: %w", item.ID, err)
	}

	if needsUpdate {
		// Use Save to trigger GORM callbacks including UpdatedAt
		if syncRepositoryErr := s.db.WithContext(ctx).Save(existing).Error; syncRepositoryErr != nil {
			return fmt.Errorf("failed to update repository %s: %w", item.ID, syncRepositoryErr)
		}
	}

	return nil
}

func (s *GitRepositoryService) checkRepositoryNeedsUpdate(item types.GitRepositorySync, existing *GitRepository) (bool, error) {
	needsUpdate := update.ApplyChanged(&existing.Name, mo.Some(item.Name))
	needsUpdate = update.ApplyChanged(&existing.URL, mo.Some(item.URL)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.Provider, mo.Some(item.Provider)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.AuthType, mo.Some(item.AuthType)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.Username, mo.Some(item.Username)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.SSHHostKeyVerification, mo.Some(item.SSHHostKeyVerification)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.CommitAuthorName, mo.Some(item.CommitAuthorName)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.CommitAuthorEmail, mo.Some(item.CommitAuthorEmail)) || needsUpdate
	needsUpdate = update.ApplyNullable(&existing.Description, mo.PointerToOption(item.Description)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.Enabled, mo.Some(item.Enabled)) || needsUpdate

	signingKey, passphrase := item.SigningKey, item.SigningKeyPassphrase
	if signingKey != "" {
		if _, err := git.ParseSigningKey(signingKey, passphrase); err != nil {
			signingKey, passphrase = "", ""
		}
	}
	for _, credential := range []struct {
		field     *string
		plaintext string
	}{
		{&existing.Token, item.Token},
		{&existing.SSHKey, item.SSHKey},
		{&existing.SigningKey, signingKey},
		{&existing.SigningKeyPassphrase, passphrase},
	} {
		changed, err := update.ApplyEncrypted(credential.field, credential.plaintext)
		if err != nil {
			return false, err
		}
		needsUpdate = changed || needsUpdate
	}
	return needsUpdate, nil
}

func (s *GitRepositoryService) createNewRepository(ctx context.Context, item types.GitRepositorySync) error {
	var encryptedToken, encryptedSSHKey string
	var err error

	if item.Token != "" {
		encryptedToken, err = crypto.Encrypt(item.Token)
		if err != nil {
			return fmt.Errorf("failed to encrypt token for repository %s: %w", item.ID, err)
		}
	}

	if item.SSHKey != "" {
		encryptedSSHKey, err = crypto.Encrypt(item.SSHKey)
		if err != nil {
			return fmt.Errorf("failed to encrypt SSH key for repository %s: %w", item.ID, err)
		}
	}

	var encryptedSigningKey, encryptedPassphrase string
	if item.SigningKey != "" {
		encryptedSigningKey, encryptedPassphrase, err = encryptSigningKey(item.SigningKey, item.SigningKeyPassphrase)
		if err != nil {
			return fmt.Errorf("failed to encrypt signing key for repository %s: %w", item.ID, err)
		}
	}

	sshHostKeyVerification := cmp.Or(item.SSHHostKeyVerification, "accept_new")

	repo := GitRepository{
		Name:                   item.Name,
		URL:                    item.URL,
		Provider:               item.Provider,
		AuthType:               item.AuthType,
		Username:               item.Username,
		Token:                  encryptedToken,
		SSHKey:                 encryptedSSHKey,
		SSHHostKeyVerification: sshHostKeyVerification,
		CommitAuthorName:       item.CommitAuthorName,
		CommitAuthorEmail:      item.CommitAuthorEmail,
		SigningKey:             encryptedSigningKey,
		SigningKeyPassphrase:   encryptedPassphrase,
		Description:            item.Description,
		Enabled:                item.Enabled,
		ID:                     item.ID,
	}
	if createRepositoryErr := s.db.WithContext(ctx).Create(&repo).Error; createRepositoryErr != nil {
		return fmt.Errorf("failed to create repository %s: %w", item.ID, createRepositoryErr)
	}
	return nil
}

func (s *GitRepositoryService) deleteUnsynced(ctx context.Context, existingMap map[string]*GitRepository, syncedIDs map[string]bool) error {
	var unsyncedIDs []string
	for id := range existingMap {
		if !syncedIDs[id] {
			unsyncedIDs = append(unsyncedIDs, id)
		}
	}
	if len(unsyncedIDs) == 0 {
		return nil
	}
	if err := s.db.WithContext(ctx).Delete(&GitRepository{}, "id IN ?", unsyncedIDs).Error; err != nil {
		return fmt.Errorf("failed to delete repositories %v: %w", unsyncedIDs, err)
	}
	return nil
}
