package gitrepo

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/samber/mo"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	kit "kit.getarcane.app"
	"kit.getarcane.app/builds/pkg/contextsource"
	"kit.getarcane.app/normalization"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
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

		db                    *database.DB
		eventService          *eventInternal.EventService
		settingsService       *settingsInternal.SettingsService
		queueSync             func(context.Context)
		checkRemoteReferences func(ctx context.Context, repositoryID string) error
	}

	GitRepositoryServiceParams struct {
		DB                    *database.DB
		EventService          *eventInternal.EventService
		SettingsService       *settingsInternal.SettingsService
		QueueSync             func(context.Context)
		CheckRemoteReferences func(ctx context.Context, repositoryID string) error
		WorkDir               string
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

func NewGitRepositoryService(p GitRepositoryServiceParams) *GitRepositoryService {
	return &GitRepositoryService{
		Client:                git.NewClient(p.WorkDir),
		db:                    p.DB,
		eventService:          p.EventService,
		settingsService:       p.SettingsService,
		checkRemoteReferences: p.CheckRemoteReferences,
		queueSync:             p.QueueSync,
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
	eventType eventInternal.EventType,
	severity eventInternal.EventSeverity,
	title, description string,
) {
	_, _ = s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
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

func (s *GitRepositoryService) CreateRepository(ctx context.Context, req types.GitRepository, submitted map[string]bool, actor types.Actor) (*GitRepository, error) {
	if err := normalization.Normalize(&req); err != nil {
		return nil, err
	}
	switch {
	case req.Name == "":
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "name", Err: errors.New("repository name is required")})
	case req.URL == "":
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "url", Err: errors.New("repository URL is required")})
	case req.AuthType == "" && kit.FromPtr(req.CredentialID) == "":
		return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: "authType", Err: errors.New("authentication type is required")})
	}
	if err := validateURLHasNoPassword(req.URL); err != nil {
		return nil, err
	}
	authType := req.AuthType
	credentialID := mo.EmptyableToOption(kit.FromPtr(req.CredentialID)).ToPointer()
	if credentialID != nil {
		credential, err := s.repositoryCredential(ctx, *credentialID, req.URL)
		if err != nil {
			return nil, err
		}
		if bindingErr := credential.validateBinding(req); bindingErr != nil {
			return nil, bindingErr
		}
		authType = credential.AuthType
	}
	var encryptedToken, encryptedSSHKey, encryptedSigningKey, encryptedPassphrase string
	if _, err := update.ApplyEncrypted(&encryptedToken, req.Token); err != nil {
		return nil, err
	}
	if _, err := update.ApplyEncrypted(&encryptedSSHKey, req.SSHKey); err != nil {
		return nil, err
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
		CredentialID:           credentialID,
		AuthType:               authType,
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

	s.logRepositoryEvent(ctx, &repository, actor, eventInternal.EventTypeGitRepositoryCreate, eventInternal.EventSeveritySuccess,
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

	credentialID := repository.CredentialID
	if change.Submitted["credentialId"] {
		credentialID = mo.EmptyableToOption(kit.FromPtr(change.Request.CredentialID)).ToPointer()
	}
	updates := make(map[string]any)
	if credentialID != nil {
		credential, loadErr := s.repositoryCredential(ctx, *credentialID, kit.Ternary(change.Submitted["url"], change.Request.URL, repository.URL))
		if loadErr != nil {
			return nil, loadErr
		}
		if bindingErr := credential.validateBinding(change.Request); bindingErr != nil {
			return nil, bindingErr
		}
		updates["auth_type"] = credential.AuthType
		updates["username"], updates["token"], updates["ssh_key"] = "", "", ""
		if credential.AuthType == "ssh" && repository.SSHHostKeyVerification == "skip" && !change.Submitted["sshHostKeyVerification"] {
			updates["ssh_host_key_verification"] = "accept_new"
		}
	} else if repository.CredentialID != nil && !change.Submitted["authType"] {
		updates["auth_type"] = "none"
	}
	if change.Submitted["credentialId"] {
		updates["credential_id"] = credentialID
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
			"sshKey": credentialID != nil || change.Submitted["sshKey"],
			"token":  credentialID != nil || change.Submitted["token"],
		},
	); validateCredentialTargetChangeErr != nil {
		return nil, validateCredentialTargetChangeErr
	}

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
		if _, encryptErr := update.ApplyEncrypted(&repository.Token, change.Request.Token); encryptErr != nil {
			return nil, encryptErr
		}
		updates["token"] = repository.Token
	}
	if change.Submitted["sshKey"] {
		if _, encryptErr := update.ApplyEncrypted(&repository.SSHKey, change.Request.SSHKey); encryptErr != nil {
			return nil, encryptErr
		}
		updates["ssh_key"] = repository.SSHKey
	}

	if applySigningKeyUpdateErr := applySigningKeyUpdate(repository, change.Request, change.Submitted, updates); applySigningKeyUpdateErr != nil {
		return nil, applySigningKeyUpdateErr
	}

	if len(updates) > 0 {
		if updateRepositoryErr := s.db.WithContext(ctx).Model(repository).Updates(updates).Error; updateRepositoryErr != nil {
			return nil, fmt.Errorf("failed to update repository: %w", updateRepositoryErr)
		}

		s.logRepositoryEvent(ctx, repository, change.Actor, eventInternal.EventTypeGitRepositoryUpdate, eventInternal.EventSeveritySuccess,
			"Git repository updated", fmt.Sprintf("Updated git repository '%s'", repository.Name))
	}

	return s.GetRepositoryByID(ctx, id)
}

func (s *GitRepositoryService) DeleteRepository(ctx context.Context, id string, actor types.Actor) error {
	if _, err := s.GetRepositoryByID(ctx, id); err != nil {
		return err
	}

	if checkRemoteReferencesErr := s.checkRemoteReferences(ctx, id); checkRemoteReferencesErr != nil {
		return checkRemoteReferencesErr
	}

	deleted, keptIDs, err := s.deleteUnusedRepositories(ctx, []string{id})
	if err != nil {
		return err
	}
	if len(keptIDs) > 0 {
		return common.Classify(common.ErrConflict, errors.New("repository is used by sync configuration(s)"))
	}
	if len(deleted) == 0 {
		return common.Classify(common.ErrNotFound, errors.New("repository not found"))
	}

	s.logRepositoryEvent(ctx, &deleted[0], actor, eventInternal.EventTypeGitRepositoryDelete, eventInternal.EventSeverityInfo,
		"Git repository deleted", fmt.Sprintf("Deleted git repository '%s'", deleted[0].Name))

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
		s.logRepositoryEvent(ctx, repository, actor, eventInternal.EventTypeGitRepositoryError, eventInternal.EventSeverityError,
			"Git repository connection test failed", fmt.Sprintf("Failed to connect to repository '%s': %s", repository.Name, err.Error()))
		return err
	}

	s.logRepositoryEvent(ctx, repository, actor, eventInternal.EventTypeGitRepositoryTest, eventInternal.EventSeveritySuccess,
		"Git repository connection successful", fmt.Sprintf("Successfully connected to repository '%s'", repository.Name))

	return nil
}

func (s *GitRepositoryService) GetAuthConfig(ctx context.Context, repository *GitRepository) (git.AuthConfig, error) {
	if repository.CredentialID != nil {
		credential, err := s.repositoryCredential(ctx, *repository.CredentialID, repository.URL)
		if err != nil {
			return git.AuthConfig{}, err
		}
		input, err := credential.Decrypt()
		if err != nil {
			return git.AuthConfig{}, err
		}
		return git.AuthConfig{ //exhaustruct:enforce
			AuthType:               input.AuthType,
			CredentialHost:         input.Host,
			Username:               input.Username,
			Token:                  input.Token,
			SSHKey:                 input.SSHKey,
			SSHKeyPassphrase:       input.SSHKeyPassphrase,
			SSHHostKeyVerification: repository.SSHHostKeyVerification,
		}, nil
	}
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

func (s *GitRepositoryService) SyncRepositories(ctx context.Context, request types.GitRepositorySyncRequest) error {
	if err := normalization.Normalize(&request.Repositories); err != nil {
		return err
	}
	var existing []GitRepository
	db := s.db.WithContext(ctx)
	if err := db.Find(&existing).Error; err != nil {
		return fmt.Errorf("failed to get existing repositories: %w", err)
	}
	remaining := make(map[string]*GitRepository, len(existing))
	for i := range existing {
		remaining[existing[i].ID] = &existing[i]
	}
	if err := s.syncCredentials(ctx, request); err != nil {
		return err
	}
	for _, item := range request.Repositories {
		repo := remaining[item.ID]
		delete(remaining, item.ID)
		if err := syncRepository(db, item, repo); err != nil {
			return fmt.Errorf("failed to reconcile repository %s: %w", item.ID, err)
		}
	}
	_, kept, err := s.deleteUnusedRepositories(ctx, slices.Sorted(maps.Keys(remaining)))
	if err != nil {
		return err
	}
	if len(kept) > 0 {
		return common.Classify(common.ErrConflict, fmt.Errorf("repositories %v are used by sync configuration(s) and were not deleted", kept))
	}
	return db.Where("managed = ? AND NOT EXISTS (SELECT 1 FROM git_repositories WHERE credential_id = git_credentials.id)", true).Delete(&GitCredential{}).Error
}

func syncRepository(db *gorm.DB, item types.GitRepositorySync, existing *GitRepository) error {
	create := existing == nil
	if create {
		existing = &GitRepository{ID: item.ID}
	}
	needsUpdate := update.ApplyChanged(&existing.Name, mo.Some(item.Name))
	needsUpdate = update.ApplyNullable(&existing.CredentialID, mo.PointerToOption(item.CredentialID)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.URL, mo.Some(item.URL)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.Provider, mo.Some(item.Provider)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.AuthType, mo.Some(item.AuthType)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.Username, mo.Some(item.Username)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.SSHHostKeyVerification, mo.Some(cmp.Or(item.SSHHostKeyVerification, "accept_new"))) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.CommitAuthorName, mo.Some(item.CommitAuthorName)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.CommitAuthorEmail, mo.Some(item.CommitAuthorEmail)) || needsUpdate
	needsUpdate = update.ApplyNullable(&existing.Description, mo.PointerToOption(item.Description)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.Enabled, mo.Some(item.Enabled)) || needsUpdate

	signingKey, passphrase := item.SigningKey, item.SigningKeyPassphrase
	if signingKey == "" {
		passphrase = ""
	} else if _, err := git.ParseSigningKey(signingKey, passphrase); err != nil {
		if create {
			return common.Classify(common.ErrValidation, &types.FieldError{Field: "signingKey", Err: err})
		}
		signingKey, passphrase = "", ""
	}
	for _, credential := range []struct {
		field     *string
		plaintext string
	}{
		{field: &existing.Token, plaintext: item.Token},
		{field: &existing.SSHKey, plaintext: item.SSHKey},
		{field: &existing.SigningKey, plaintext: signingKey},
		{field: &existing.SigningKeyPassphrase, plaintext: passphrase},
	} {
		changed, err := update.ApplyEncrypted(credential.field, credential.plaintext)
		if err != nil {
			return err
		}
		needsUpdate = changed || needsUpdate
	}
	if create {
		return db.Create(existing).Error
	}
	if needsUpdate {
		return db.Save(existing).Error
	}
	return nil
}

func (s *GitRepositoryService) deleteUnusedRepositories(ctx context.Context, ids []string) ([]GitRepository, []string, error) {
	if len(ids) == 0 {
		return nil, nil, nil
	}
	var deleted []GitRepository
	var keptIDs []string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked []GitRepository
		if lockErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", ids).Order("id").Find(&locked).Error; lockErr != nil {
			return fmt.Errorf("failed to lock repositories %v: %w", ids, lockErr)
		}
		if len(locked) == 0 {
			return nil
		}
		lockedIDs := make([]string, len(locked))
		for i := range locked {
			lockedIDs[i] = locked[i].ID
		}
		if usageErr := tx.Table("gitops_syncs").Distinct().Where("repository_id IN ?", lockedIDs).Order("repository_id").Pluck("repository_id", &keptIDs).Error; usageErr != nil {
			return fmt.Errorf("failed to check repository usage: %w", usageErr)
		}
		keptSet := make(map[string]struct{}, len(keptIDs))
		for _, id := range keptIDs {
			keptSet[id] = struct{}{}
		}
		var deletableIDs []string
		for _, repo := range locked {
			if _, kept := keptSet[repo.ID]; !kept {
				deletableIDs = append(deletableIDs, repo.ID)
				deleted = append(deleted, repo)
			}
		}
		if len(deletableIDs) == 0 {
			return nil
		}
		if deleteErr := tx.Where("id IN ?", deletableIDs).Delete(&GitRepository{}).Error; deleteErr != nil {
			return fmt.Errorf("failed to delete repositories %v: %w", deletableIDs, deleteErr)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return deleted, keptIDs, nil
}
