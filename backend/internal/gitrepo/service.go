package gitrepo

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	kit "kit.getarcane.app"
	"kit.getarcane.app/builds/pkg/contextsource"
	"kit.getarcane.app/cache"
	"kit.getarcane.app/normalization"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/gitutil"
	"getarcane.dev/arcane/v3/pkg/pagination"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/arcane/v3/pkg/update"
	"getarcane.dev/arcane/v3/pkg/validation"
	"getarcane.dev/types/v3"
)

type (
	GitRepositoryService struct {
		*git.Client

		db                    *database.DB
		publicKeys            *cache.Cache[string, string]
		eventService          *eventInternal.EventService
		settingsService       *settingsInternal.SettingsService
		queueSync             func(context.Context)
		checkRemoteReferences func(ctx context.Context, repositoryID string) error
		syncMu                sync.Mutex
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

var errRepositoryChanged = common.Classify(common.ErrConflict, errors.New("repository was changed by someone else; reload it and try again"))

func NewGitRepositoryService(p GitRepositoryServiceParams) *GitRepositoryService {
	return &GitRepositoryService{
		Client:                git.NewClient(p.WorkDir),
		db:                    p.DB,
		publicKeys:            &cache.Cache[string, string]{Capacity: 1024},
		eventService:          p.EventService,
		settingsService:       p.SettingsService,
		checkRemoteReferences: p.CheckRemoteReferences,
		queueSync:             p.QueueSync,
	}
}

func (s *GitRepositoryService) GetRepositoriesPaginated(ctx context.Context, params pagination.QueryParams) ([]types.GitRepository, pagination.Response, error) {
	search := kit.Ternary(strings.TrimSpace(params.Search) != "", new("%"+strings.TrimSpace(params.Search)+"%"), nil)
	enabled := pagination.BooleanFilter(params.Filters["enabled"])
	authTypes := pagination.FilterValues(params.Filters["authType"])

	totalItems := kit.FromPtr(params.KnownTotal)
	if params.NeedsCount() {
		var err error
		totalItems, err = s.db.CountGitRepositories(ctx, database.CountGitRepositoriesParams{
			Search:    search,
			Enabled:   enabled,
			AuthTypes: authTypes,
		})
		if err != nil {
			return nil, pagination.Response{}, fmt.Errorf("failed to list git repositories: %w", err)
		}
		if totalItems == 0 {
			_, paginationResp := pagination.Page(params.Params, []database.GitRepository{}, 0)
			return []types.GitRepository{}, paginationResp, nil
		}
	}
	offset, limit := params.OffsetLimit()
	repositories, err := s.db.ListGitRepositories(ctx, database.ListGitRepositoriesParams{
		Search:    search,
		Enabled:   enabled,
		AuthTypes: authTypes,
		SortDesc:  kit.Ternary(params.Order == pagination.SortDesc, params.Sort, ""),
		SortAsc:   kit.Ternary(params.Order == pagination.SortDesc, "", params.Sort),
		PageSize:  kit.Ternary(limit < 0, math.MaxInt64, int64(limit)),
		PageStart: int64(offset),
	})
	if err != nil {
		return nil, pagination.Response{}, fmt.Errorf("failed to list git repositories: %w", err)
	}
	repositories, paginationResp := pagination.Page(params.Params, repositories, totalItems)

	out := make([]types.GitRepository, len(repositories))
	for i := range repositories {
		out[i] = toAPIRepository(&repositories[i])
	}
	return out, paginationResp, nil
}

func toAPIRepository(repository *database.GitRepository) types.GitRepository {
	return types.GitRepository{
		ID:                     repository.ID,
		Name:                   repository.Name,
		URL:                    repository.URL,
		Provider:               repository.Provider,
		Description:            repository.Description,
		CredentialID:           repository.CredentialID,
		AuthType:               repository.AuthType,
		Username:               kit.FromPtr(repository.Username),
		SSHHostKeyVerification: repository.SSHHostKeyVerification,
		CommitAuthorName:       repository.CommitAuthorName,
		CommitAuthorEmail:      repository.CommitAuthorEmail,
		HasToken:               repository.HasToken(),
		HasSshKey:              repository.HasSshKey(),
		HasSigningKey:          repository.HasSigningKey(),
		Enabled:                repository.Enabled,
		CreatedAt:              repository.CreatedAt,
		UpdatedAt:              kit.FromPtr(repository.UpdatedAt),
	}
}

func (s *GitRepositoryService) GetRepositoryByID(ctx context.Context, id string) (*database.GitRepository, error) {
	repository, err := s.db.GetGitRepository(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, common.Classify(common.ErrNotFound, errors.New("repository not found"))
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get repository: %w", err)
	}
	return &repository, nil
}

func (s *GitRepositoryService) GetRepositoryByName(ctx context.Context, name string) (*database.GitRepository, error) {
	repository, err := s.db.GetGitRepositoryByName(ctx, name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, common.Classify(common.ErrNotFound, errors.New("repository not found"))
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get repository: %w", err)
	}
	return &repository, nil
}

func (s *GitRepositoryService) logRepositoryEvent(
	ctx context.Context,
	repositoryID, repositoryName string,
	actor types.Actor,
	eventType eventInternal.EventType,
	severity eventInternal.EventSeverity,
	title, description string,
) {
	eventCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_, _ = s.eventService.CreateEvent(eventCtx, eventInternal.CreateEventRequest{
		Type:         eventType,
		Severity:     severity,
		Title:        title,
		Description:  description,
		ResourceType: new("git_repository"),
		ResourceID:   &repositoryID,
		ResourceName: &repositoryName,
		UserID:       new(actor.ID),
		Username:     new(actor.Username),
	})
}

func (s *GitRepositoryService) FindEnabledRepositoryByURL(ctx context.Context, rawURL string) (*database.GitRepository, error) {
	normalizedURL := contextsource.NormalizeGitBuildContextSourceForMatch(rawURL)
	if normalizedURL == "" {
		return nil, nil
	}

	target := normalizedURL
	if _, afterScheme, found := strings.Cut(target, "://"); found {
		target = afterScheme
	}
	target, _, _ = strings.Cut(target, "#")
	repositories, err := s.db.ListEnabledGitRepositoriesByURL(ctx, database.ListEnabledGitRepositoriesByURLParams{
		URL:        rawURL,
		URLPattern: "%" + strings.TrimSuffix(target, "/") + "%",
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list repositories: %w", err)
	}

	for i := range repositories {
		if contextsource.NormalizeGitBuildContextSourceForMatch(repositories[i].URL) == normalizedURL {
			return &repositories[i], nil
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

func (s *GitRepositoryService) CreateRepository(ctx context.Context, req types.GitRepository, submitted map[string]bool, actor types.Actor) (*database.GitRepository, error) {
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
	credentialID := kit.NonZeroPtr(kit.FromPtr(req.CredentialID))
	if credentialID != nil {
		credential, err := repositoryCredential(ctx, s.db.Queries, *credentialID, req.URL)
		if err != nil {
			return nil, err
		}
		if bindingErr := validateBinding(credential, req); bindingErr != nil {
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

	repository := &database.GitRepository{ //exhaustruct:enforce
		ID:                     uuid.New().String(),
		Name:                   req.Name,
		URL:                    req.URL,
		Provider:               req.Provider,
		CredentialID:           credentialID,
		AuthType:               authType,
		Username:               &req.Username,
		Token:                  &encryptedToken,
		SSHKey:                 &encryptedSSHKey,
		SSHHostKeyVerification: cmp.Or(req.SSHHostKeyVerification, "accept_new"),
		CommitAuthorName:       req.CommitAuthorName,
		CommitAuthorEmail:      req.CommitAuthorEmail,
		SigningKey:             encryptedSigningKey,
		SigningKeyPassphrase:   encryptedPassphrase,
		Description:            req.Description,
		Enabled:                kit.Ternary(submitted["enabled"], req.Enabled, true),
		CreatedAt:              time.Now(),
		UpdatedAt:              new(time.Now().UTC()),
	}

	if err := s.db.SaveGitRepository(ctx, database.SaveGitRepositoryParams(*repository)); err != nil {
		return nil, fmt.Errorf("failed to create repository: %w", err)
	}

	s.logRepositoryEvent(ctx, repository.ID, repository.Name, actor, eventInternal.EventTypeGitRepositoryCreate, eventInternal.EventSeveritySuccess,
		"Git repository created", fmt.Sprintf("Created git repository '%s' (%s)", repository.Name, repository.URL))

	return repository, nil
}

func (s *GitRepositoryService) UpdateRepository(ctx context.Context, id string, change RepositoryUpdate) (*database.GitRepository, error) {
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
	if len(change.Submitted) == 0 {
		return repository, nil
	}

	updated, err := updateRepository(ctx, s.db.Queries, repository, change)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.db.InTx(ctx, func(tx *database.Queries) error {
			current, currentErr := tx.GetGitRepositoryForUpdate(ctx, id)
			if errors.Is(currentErr, sql.ErrNoRows) {
				return common.Classify(common.ErrNotFound, errors.New("repository not found"))
			}
			if currentErr != nil {
				return fmt.Errorf("failed to get repository: %w", currentErr)
			}
			if current.URL != repository.URL && !change.Submitted["url"] && (change.Request.Token != "" || change.Request.SSHKey != "") {
				return errRepositoryChanged
			}
			updated, currentErr = updateRepository(ctx, tx, &current, change)
			return currentErr
		})
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errRepositoryChanged
	}
	if err != nil {
		return nil, err
	}

	s.logRepositoryEvent(ctx, updated.ID, updated.Name, change.Actor, eventInternal.EventTypeGitRepositoryUpdate, eventInternal.EventSeveritySuccess,
		"Git repository updated", fmt.Sprintf("Updated git repository '%s'", updated.Name))
	return &updated, nil
}

func updateRepository(ctx context.Context, queries *database.Queries, repository *database.GitRepository, change RepositoryUpdate) (database.GitRepository, error) {
	req, submitted := change.Request, change.Submitted
	repositoryURL := kit.Ternary(submitted["url"], req.URL, repository.URL)
	credentialID := kit.Ternary(submitted["credentialId"], kit.NonZeroPtr(kit.FromPtr(req.CredentialID)), repository.CredentialID)
	authType := kit.Ternary(submitted["authType"], req.AuthType, repository.AuthType)
	hostKeyVerification := kit.Ternary(submitted["sshHostKeyVerification"], req.SSHHostKeyVerification, repository.SSHHostKeyVerification)
	username := kit.Ternary(submitted["username"], &req.Username, nil)
	token, sshKey := repository.Token, repository.SSHKey
	if credentialID != nil {
		credential, err := repositoryCredential(ctx, queries, *credentialID, repositoryURL)
		if err != nil {
			return database.GitRepository{}, err
		}
		if bindingErr := validateBinding(credential, req); bindingErr != nil {
			return database.GitRepository{}, bindingErr
		}
		authType = credential.AuthType
		username, token, sshKey = new(""), new(""), new("")
		if credential.AuthType == "ssh" && hostKeyVerification == "skip" {
			hostKeyVerification = "accept_new"
		}
	} else if repository.CredentialID != nil && !submitted["authType"] {
		authType = "none"
	}
	if err := validation.ValidateCredentialTargetChange(
		"repository URL",
		repository.URL,
		&repositoryURL,
		nil,
		map[string]bool{
			"sshKey": repository.HasSshKey(),
			"token":  repository.HasToken(),
		},
		map[string]bool{
			"sshKey": credentialID != nil || submitted["sshKey"],
			"token":  credentialID != nil || submitted["token"],
		},
	); err != nil {
		return database.GitRepository{}, err
	}

	if submitted["token"] {
		token = new(kit.FromPtr(token))
		if _, err := update.ApplyEncrypted(token, req.Token); err != nil {
			return database.GitRepository{}, err
		}
	}
	if submitted["sshKey"] {
		sshKey = new(kit.FromPtr(sshKey))
		if _, err := update.ApplyEncrypted(sshKey, req.SSHKey); err != nil {
			return database.GitRepository{}, err
		}
	}
	signingKey, signingKeyPassphrase, err := updatedSigningKey(repository, req, submitted)
	if err != nil {
		return database.GitRepository{}, err
	}

	updated, err := queries.UpdateGitRepository(ctx, database.UpdateGitRepositoryParams{ //exhaustruct:enforce
		ID:                            repository.ID,
		Name:                          kit.Ternary(submitted["name"], &req.Name, nil),
		Provider:                      kit.Ternary(submitted["provider"], &req.Provider, nil),
		Username:                      username,
		Enabled:                       kit.Ternary(submitted["enabled"], &req.Enabled, nil),
		CommitAuthorName:              kit.Ternary(submitted["commitAuthorName"], &req.CommitAuthorName, nil),
		CommitAuthorEmail:             kit.Ternary(submitted["commitAuthorEmail"], &req.CommitAuthorEmail, nil),
		SetDescription:                submitted["description"],
		Description:                   req.Description,
		URL:                           repositoryURL,
		AuthType:                      authType,
		CredentialID:                  credentialID,
		Token:                         token,
		SSHKey:                        sshKey,
		SSHHostKeyVerification:        hostKeyVerification,
		SigningKey:                    signingKey,
		SigningKeyPassphrase:          signingKeyPassphrase,
		UpdatedAt:                     new(time.Now().UTC()),
		CheckedURL:                    repository.URL,
		CheckedAuthType:               repository.AuthType,
		CheckedCredentialID:           repository.CredentialID,
		CheckedToken:                  repository.Token,
		CheckedSSHKey:                 repository.SSHKey,
		CheckedSSHHostKeyVerification: repository.SSHHostKeyVerification,
		CheckedSigningKey:             repository.SigningKey,
		CheckedSigningKeyPassphrase:   repository.SigningKeyPassphrase,
	})
	if err != nil {
		return database.GitRepository{}, fmt.Errorf("failed to update repository: %w", err)
	}
	return updated, nil
}

func (s *GitRepositoryService) DeleteRepository(ctx context.Context, id string, actor types.Actor) error {
	if _, err := s.GetRepositoryByID(ctx, id); err != nil {
		return err
	}

	if checkRemoteReferencesErr := s.checkRemoteReferences(ctx, id); checkRemoteReferencesErr != nil {
		return checkRemoteReferencesErr
	}

	var deleted []database.LockGitRepositoriesRow
	var keptIDs []string
	if err := s.db.InTx(ctx, func(tx *database.Queries) error {
		var err error
		deleted, keptIDs, err = deleteUnusedRepositories(ctx, tx, []string{id})
		return err
	}); err != nil {
		return err
	}
	if len(keptIDs) > 0 {
		return common.Classify(common.ErrConflict, errors.New("repository is used by sync configuration(s)"))
	}
	if len(deleted) == 0 {
		return common.Classify(common.ErrNotFound, errors.New("repository not found"))
	}

	s.logRepositoryEvent(ctx, deleted[0].ID, deleted[0].Name, actor, eventInternal.EventTypeGitRepositoryDelete, eventInternal.EventSeverityInfo,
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
		s.logRepositoryEvent(ctx, repository.ID, repository.Name, actor, eventInternal.EventTypeGitRepositoryError, eventInternal.EventSeverityError,
			"Git repository connection test failed", fmt.Sprintf("Failed to connect to repository '%s': %s", repository.Name, err.Error()))
		return err
	}

	s.logRepositoryEvent(ctx, repository.ID, repository.Name, actor, eventInternal.EventTypeGitRepositoryTest, eventInternal.EventSeveritySuccess,
		"Git repository connection successful", fmt.Sprintf("Successfully connected to repository '%s'", repository.Name))

	return nil
}

func (s *GitRepositoryService) GetAuthConfig(ctx context.Context, repository *database.GitRepository) (git.AuthConfig, error) {
	if repository.CredentialID != nil {
		credential, err := repositoryCredential(ctx, s.db.Queries, *repository.CredentialID, repository.URL)
		if err != nil {
			return git.AuthConfig{}, err
		}
		input, err := DecryptCredential(credential)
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
	if repository.HasToken() {
		decrypted, err := crypto.Decrypt(*repository.Token)
		if err != nil {
			return git.AuthConfig{}, fmt.Errorf("failed to decrypt token: %w", err)
		}
		token = decrypted
	}
	if repository.HasSshKey() {
		decrypted, err := crypto.Decrypt(*repository.SSHKey)
		if err != nil {
			return git.AuthConfig{}, fmt.Errorf("failed to decrypt SSH key: %w", err)
		}
		sshKey = decrypted
	}

	return git.AuthConfig{
		AuthType:               repository.AuthType,
		Username:               kit.FromPtr(repository.Username),
		Token:                  token,
		SSHKey:                 sshKey,
		SSHHostKeyVerification: repository.SSHHostKeyVerification,
	}, nil
}

func (s *GitRepositoryService) GetCommitIdentity(ctx context.Context, repository *database.GitRepository) (git.CommitIdentity, error) {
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

func updatedSigningKey(current *database.GitRepository, req types.GitRepository, submitted map[string]bool) (string, string, error) {
	if !submitted["signingKey"] && !submitted["signingKeyPassphrase"] {
		return current.SigningKey, current.SigningKeyPassphrase, nil
	}
	armored := req.SigningKey
	if !submitted["signingKey"] && current.SigningKey != "" {
		decrypted, err := crypto.Decrypt(current.SigningKey)
		if err != nil {
			return "", "", fmt.Errorf("failed to decrypt signing key: %w", err)
		}
		armored = decrypted
	}
	if armored == "" {
		return "", "", nil
	}
	passphrase := req.SigningKeyPassphrase
	if !submitted["signingKeyPassphrase"] && current.SigningKeyPassphrase != "" {
		decrypted, err := crypto.Decrypt(current.SigningKeyPassphrase)
		if err != nil {
			return "", "", fmt.Errorf("failed to decrypt signing key passphrase: %w", err)
		}
		passphrase = decrypted
	}
	return encryptSigningKey(armored, passphrase)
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
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	credentials, err := s.planCredentialSync(ctx, request)
	if err != nil {
		return err
	}
	existing, err := s.db.ListAllGitRepositories(ctx)
	if err != nil {
		return fmt.Errorf("failed to get existing repositories: %w", err)
	}
	remaining := make(map[string]database.GitRepository, len(existing))
	for _, repository := range existing {
		remaining[repository.ID] = repository
	}
	var changed []database.SaveGitRepositoryParams
	for _, item := range request.Repositories {
		current, exists := remaining[item.ID]
		delete(remaining, item.ID)
		needsUpdate, itemErr := syncRepository(item, &current, exists)
		if itemErr != nil {
			return fmt.Errorf("failed to reconcile repository %s: %w", item.ID, itemErr)
		}
		if needsUpdate {
			changed = append(changed, database.SaveGitRepositoryParams(current))
		}
	}
	if len(credentials.changed)+len(credentials.obsoleteIDs)+len(changed)+len(remaining) == 0 {
		return nil
	}

	var kept []string
	syncErr := s.db.InTx(ctx, func(tx *database.Queries) error {
		_, inUse, txErr := deleteUnusedRepositories(ctx, tx, slices.Sorted(maps.Keys(remaining)))
		if txErr != nil {
			return txErr
		}
		kept = inUse
		if saveErr := credentials.save(ctx, tx); saveErr != nil {
			return saveErr
		}
		if saveErr := tx.InsertRows(ctx, (*database.Queries).SaveGitRepository, changed); saveErr != nil {
			return fmt.Errorf("failed to save repositories: %w", saveErr)
		}
		if len(credentials.obsoleteIDs) == 0 {
			return nil
		}
		// Omitted repositories still used by local syncs must keep their credentials.
		if deleteErr := tx.DeleteUnusedManagedGitCredentials(ctx, credentials.obsoleteIDs); deleteErr != nil {
			return fmt.Errorf("failed to delete obsolete git credentials: %w", deleteErr)
		}
		return nil
	})
	if syncErr != nil {
		return syncErr
	}
	if len(kept) > 0 {
		return common.Classify(common.ErrConflict, fmt.Errorf("repositories %v are used by sync configuration(s) and were not deleted", kept))
	}
	return nil
}

func syncRepository(item types.GitRepositorySync, existing *database.GitRepository, exists bool) (bool, error) {
	username, token, sshKey := kit.FromPtr(existing.Username), kit.FromPtr(existing.Token), kit.FromPtr(existing.SSHKey)
	needsUpdate := update.ApplyChanged(&existing.Name, kit.Some(item.Name))
	needsUpdate = update.ApplyNullable(&existing.CredentialID, kit.PointerToOption(item.CredentialID)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.URL, kit.Some(item.URL)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.Provider, kit.Some(item.Provider)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.AuthType, kit.Some(item.AuthType)) || needsUpdate
	needsUpdate = update.ApplyChanged(&username, kit.Some(item.Username)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.SSHHostKeyVerification, kit.Some(cmp.Or(item.SSHHostKeyVerification, "accept_new"))) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.CommitAuthorName, kit.Some(item.CommitAuthorName)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.CommitAuthorEmail, kit.Some(item.CommitAuthorEmail)) || needsUpdate
	needsUpdate = update.ApplyNullable(&existing.Description, kit.PointerToOption(item.Description)) || needsUpdate
	needsUpdate = update.ApplyChanged(&existing.Enabled, kit.Some(item.Enabled)) || needsUpdate

	signingKey, passphrase := item.SigningKey, item.SigningKeyPassphrase
	if signingKey == "" {
		passphrase = ""
	} else if _, err := git.ParseSigningKey(signingKey, passphrase); err != nil {
		if !exists {
			return false, common.Classify(common.ErrValidation, &types.FieldError{Field: "signingKey", Err: err})
		}
		signingKey, passphrase = "", ""
	}
	for _, credential := range []struct {
		field     *string
		plaintext string
	}{
		{field: &token, plaintext: item.Token},
		{field: &sshKey, plaintext: item.SSHKey},
		{field: &existing.SigningKey, plaintext: signingKey},
		{field: &existing.SigningKeyPassphrase, plaintext: passphrase},
	} {
		changed, err := update.ApplyEncrypted(credential.field, credential.plaintext)
		if err != nil {
			return false, err
		}
		needsUpdate = changed || needsUpdate
	}
	*existing = database.GitRepository{ //exhaustruct:enforce
		ID:                     item.ID,
		Name:                   existing.Name,
		CredentialID:           existing.CredentialID,
		URL:                    existing.URL,
		Provider:               existing.Provider,
		AuthType:               existing.AuthType,
		Username:               &username,
		Token:                  &token,
		SSHKey:                 &sshKey,
		SSHHostKeyVerification: existing.SSHHostKeyVerification,
		CommitAuthorName:       existing.CommitAuthorName,
		CommitAuthorEmail:      existing.CommitAuthorEmail,
		SigningKey:             existing.SigningKey,
		SigningKeyPassphrase:   existing.SigningKeyPassphrase,
		Description:            existing.Description,
		Enabled:                existing.Enabled,
		CreatedAt:              cmp.Or(existing.CreatedAt, time.Now()),
		UpdatedAt:              new(time.Now().UTC()),
	}
	return needsUpdate || !exists, nil
}

func deleteUnusedRepositories(ctx context.Context, tx *database.Queries, ids []string) ([]database.LockGitRepositoriesRow, []string, error) {
	if len(ids) == 0 {
		return nil, nil, nil
	}
	locked, err := tx.LockGitRepositories(ctx, ids)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to lock repositories %v: %w", ids, err)
	}
	keptIDs, err := tx.ListGitRepositoriesInUse(ctx, ids)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to check repository usage: %w", err)
	}
	var deleted []database.LockGitRepositoriesRow
	var deletedIDs []string
	for _, repository := range locked {
		if !slices.Contains(keptIDs, repository.ID) {
			deleted = append(deleted, repository)
			deletedIDs = append(deletedIDs, repository.ID)
		}
	}
	if len(deleted) == 0 {
		return nil, keptIDs, nil
	}
	if err = tx.DeleteGitRepositories(ctx, deletedIDs); err != nil {
		return nil, nil, fmt.Errorf("failed to delete repositories %v: %w", deletedIDs, err)
	}
	return deleted, keptIDs, nil
}
