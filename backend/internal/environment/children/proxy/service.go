package proxy

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"gorm.io/gorm"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	destinationInternal "getarcane.dev/arcane/v3/internal/destination"
	gitrepoInternal "getarcane.dev/arcane/v3/internal/gitrepo"
	"getarcane.dev/arcane/v3/internal/middleware"
	registryInternal "getarcane.dev/arcane/v3/internal/registry"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/timeouts"
	"getarcane.dev/types/v3"
)

type (
	Service struct {
		db              *database.DB
		tunnels         *agent.TunnelRegistry
		settingsService *settingsInternal.SettingsService
		syncGate        *concurrency.SyncGate
		syncLocks       concurrency.KeyedMutex
	}

	Config struct {
		DB              *database.DB
		Tunnels         *agent.TunnelRegistry
		SettingsService *settingsInternal.SettingsService
		SyncGate        *concurrency.SyncGate
	}

	Target struct {
		accessToken *string
		id          string
		name        string
	}
)

func New(cfg Config) *Service {
	return &Service{
		db:              cfg.DB,
		tunnels:         cfg.Tunnels,
		settingsService: cfg.SettingsService,
		syncGate:        cfg.SyncGate,
	}
}

func NewTarget(id, name string, accessToken *string) (*Target, error) {
	if id == "0" {
		return nil, errors.New("cannot proxy request to local environment")
	}

	return &Target{
		id:          id,
		name:        name,
		accessToken: accessToken,
	}, nil
}

func (s *Service) TargetByID(ctx context.Context, envID string) (*Target, error) {
	var row struct {
		AccessToken *string
		ID          string
		Name        string
	}
	if err := s.db.WithContext(ctx).
		Table("environments").
		Select("id", "name", "access_token").
		Where("id = ?", envID).
		Take(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("failed to get agent: %w", common.Classify(common.ErrNotFound, errors.New("agent not found")))
		}
		return nil, fmt.Errorf("failed to get environment: %w", err)
	}

	return NewTarget(row.ID, row.Name, row.AccessToken)
}

func (s *Service) ProxyJSONRequest(ctx context.Context, envID, method, path string, body []byte, out any) error {
	proxyCtx, cancel := s.Context(ctx)
	defer cancel()

	target, err := s.TargetByID(proxyCtx, envID)
	if err != nil {
		return err
	}

	return s.JSON(proxyCtx, target, method, path, body, out)
}

func (s *Service) ExecuteRemoteRequest(ctx context.Context, envID, method, path string, body []byte) (*agent.RemoteResponse, error) {
	target, err := s.TargetByID(ctx, envID)
	if err != nil {
		return nil, err
	}

	return s.execute(ctx, target, method, path, body)
}

func (s *Service) ProxyRequest(ctx context.Context, envID, method, path string, body []byte) ([]byte, int, error) {
	proxyCtx, cancel := s.Context(ctx)
	defer cancel()

	resp, err := s.ExecuteRemoteRequest(proxyCtx, envID, method, path, body)
	if err != nil {
		return nil, 0, err
	}

	return resp.Body, resp.StatusCode, nil
}

func (s *Service) ForgetSyncState(envID string) {
	s.syncGate.Forget(envID)
}

func (s *Service) ListEnabledRemoteEnvironmentIDs(ctx context.Context) ([]string, error) {
	var ids []string
	if err := s.db.WithContext(ctx).
		Table("environments").
		Where("enabled = ?", true).
		Where("id <> ?", "0").
		Where("access_token IS NOT NULL AND TRIM(access_token) <> ''").
		Pluck("id", &ids).Error; err != nil {
		return nil, fmt.Errorf("failed to list enabled remote environments: %w", err)
	}
	return ids, nil
}

func (s *Service) Context(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, timeouts.GetDuration(s.settingsService.GetSettingsConfig().ProxyRequestTimeout.AsInt(), timeouts.DefaultProxyRequest))
}

func (s *Service) execute(
	ctx context.Context,
	target *Target,
	method string,
	path string,
	body []byte,
) (*agent.RemoteResponse, error) {
	// Forward the activity batch ID so bulk actions proxied to a remote
	// environment group the same way they do locally.
	requestHeaders := make(http.Header, 4)
	if batchID := activity.ActivityBatchIDFromContext(ctx); batchID != "" {
		requestHeaders.Set(middleware.HeaderActivityBatchID, batchID)
	}
	if len(body) > 0 && method != http.MethodGet {
		requestHeaders.Set("Content-Type", "application/json")
	}
	forward, _ := ctx.Value(middleware.ContextKeyForwardPermissions).(bool)
	if ps, ok := middleware.PermissionsFromContext(ctx); ok && forward && !ps.Sudo {
		forwarded, marshalErr := json.Marshal(ps.ForwardedPermissions(target.id))
		if marshalErr != nil {
			return nil, fmt.Errorf("failed to encode forwarded permissions: %w", marshalErr)
		}
		requestHeaders.Set(middleware.HeaderForwardedPermissions, string(forwarded))
	}
	user, _ := handlerutil.CurrentUserFromContext(ctx)
	middleware.SetProxyInitiatorHeaders(requestHeaders, user)
	agent.SetAgentToken(requestHeaders, kit.FromPtr(target.accessToken))

	resp, err := s.tunnels.Do(ctx, agent.RemoteRequest{
		Headers:       requestHeaders,
		EnvironmentID: target.id,
		Method:        method,
		Path:          path,
		Body:          body,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to send request to environment %s: %w", target.name, err)
	}

	return resp, nil
}

func (s *Service) OpenRemoteStream(ctx context.Context, envID, path string) (*http.Response, error) {
	target, err := s.TargetByID(ctx, envID)
	if err != nil {
		return nil, err
	}
	var lost *agent.AgentTunnel
	var resp *http.Response
	for {
		tunnel, acquireErr := s.tunnels.Acquire(ctx, target.id, agent.AcquireOptions{Except: lost})
		if acquireErr != nil {
			return nil, &agent.TransportError{Err: acquireErr}
		}
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, agent.MuxAgentBaseURL+path, http.NoBody)
		if reqErr != nil {
			return nil, fmt.Errorf("create stream request: %w", reqErr)
		}
		req.Header.Set("Accept", "text/event-stream")
		agent.SetAgentToken(req.Header, kit.FromPtr(target.accessToken))
		resp, err = tunnel.HTTPClient.Do(req)
		if err == nil {
			break
		}
		if lost == nil && tunnel.RetryAfterLoss(req, err) {
			lost = tunnel
			continue
		}
		return nil, &agent.TransportError{Err: err}
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, &agent.StatusError{StatusCode: resp.StatusCode, Body: body}
	}
	return resp, nil
}

func (s *Service) JSON(
	ctx context.Context,
	target *Target,
	method string,
	path string,
	body []byte,
	out any,
) error {
	resp, err := s.execute(ctx, target, method, path, body)
	if err != nil {
		return err
	}
	if requireSuccessErr := resp.RequireSuccess(); requireSuccessErr != nil {
		return requireSuccessErr
	}
	// This is the erased decode behind the RemoteJSONProxy func-value seam;
	// typed callers go through RemoteJSONProxy.JSON.
	if out == nil {
		return nil
	}
	if unmarshalErr := json.Unmarshal(resp.Body, out); unmarshalErr != nil {
		return &agent.DecodeError{Err: unmarshalErr}
	}

	return nil
}

func (s *Service) SyncRegistriesToEnvironment(ctx context.Context, envID string) error {
	target, targetErr := s.TargetByID(ctx, envID)
	if targetErr != nil {
		return targetErr
	}
	return s.fanOutSyncToEnvironment(ctx, target, "registries", "/api/registries/sync",
		s.db.ListAllContainerRegistries,
		func(reg database.ContainerRegistry) (types.ContainerRegistrySync, bool, error) {
			registryType, typeErr := registryInternal.NormalizeRegistryType(reg.RegistryType)
			if typeErr != nil {
				return types.ContainerRegistrySync{}, false, fmt.Errorf("normalize registry type for sync %s: %w", reg.ID, typeErr)
			}

			decrypted, err := crypto.Decrypt(kit.Ternary(registryType == registryInternal.RegistryTypeECR, kit.FromPtr(reg.AWSSecretAccessKey), reg.Token))
			if err != nil {
				return types.ContainerRegistrySync{}, false, fmt.Errorf("failed to decrypt %s for registry %s for sync: %w",
					kit.Ternary(registryType == registryInternal.RegistryTypeECR, "ECR secret", "token"), reg.ID, err)
			}

			return types.ContainerRegistrySync{
				ID:                 reg.ID,
				URL:                reg.URL,
				Username:           kit.Ternary(registryType == registryInternal.RegistryTypeECR, "", reg.Username),
				Token:              kit.Ternary(registryType == registryInternal.RegistryTypeECR, "", decrypted),
				Description:        reg.Description,
				Insecure:           reg.Insecure,
				Enabled:            reg.Enabled,
				RegistryType:       registryType,
				RepositoryNames:    reg.RepositoryNames,
				AWSAccessKeyID:     kit.Ternary(registryType == registryInternal.RegistryTypeECR, kit.FromPtr(reg.AWSAccessKeyID), ""),
				AWSSecretAccessKey: kit.Ternary(registryType == registryInternal.RegistryTypeECR, decrypted, ""),
				AWSRegion:          kit.Ternary(registryType == registryInternal.RegistryTypeECR, kit.FromPtr(reg.AWSRegion), ""),
				CreatedAt:          reg.CreatedAt,
				UpdatedAt:          kit.FromPtr(reg.UpdatedAt),
			}, true, nil
		},
		func(items []types.ContainerRegistrySync) types.ContainerRegistrySyncRequest {
			return types.ContainerRegistrySyncRequest{Registries: items}
		},
	)
}

func (s *Service) SyncRemoteDestinationsToEnvironment(ctx context.Context, envID string) error {
	target, targetErr := s.TargetByID(ctx, envID)
	if targetErr != nil {
		return targetErr
	}
	return s.fanOutSyncToEnvironment(ctx, target, "remote destinations", "/api/backups/s3/sync",
		s.db.ListAllRemoteDestinations,
		func(destination database.RemoteDestination) (types.RemoteDestination, bool, error) {
			if destination.Type != types.RemoteDestinationTypeS3 {
				acquireCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
				defer cancel()
				tunnel, err := s.tunnels.Acquire(acquireCtx, target.id, agent.AcquireOptions{})
				if err != nil {
					return types.RemoteDestination{}, false, fmt.Errorf("failed to reach environment %s for sync: %w", target.name, err)
				}
				if !slices.Contains(tunnel.Capabilities, agent.TunnelCapabilityDestinationTypes) {
					slog.WarnContext(ctx, "Skipping a backup destination the agent does not support; update the agent", "environmentId", target.id, "destinationId", destination.ID, "type", destination.Type)
					return types.RemoteDestination{}, false, nil
				}
			}
			secret, err := crypto.Decrypt(destination.SecretAccessKey)
			if err != nil {
				return types.RemoteDestination{}, false, fmt.Errorf("failed to decrypt remote destination %s for sync: %w", destination.ID, err)
			}
			return destinationInternal.ToSync(destination, secret), true, nil
		},
		func(items []types.RemoteDestination) types.RemoteDestinationSyncRequest {
			return types.RemoteDestinationSyncRequest{Destinations: items}
		},
	)
}

func (s *Service) SyncRepositoriesToEnvironment(ctx context.Context, envID string) error {
	target, targetErr := s.TargetByID(ctx, envID)
	if targetErr != nil {
		return targetErr
	}
	credentials := make(map[string]types.GitCredentialInput)
	stored := make(map[string]database.GitCredential)
	return s.fanOutSyncToEnvironment(ctx, target, "git repositories", "/api/git/repositories/sync",
		func(ctx context.Context) ([]database.GitRepository, error) {
			repositories, err := s.db.ListAllGitRepositories(ctx)
			if err != nil {
				return nil, err
			}
			rows, err := s.db.ListAllGitCredentials(ctx)
			for _, row := range rows {
				stored[row.ID] = row
			}
			return repositories, err
		},
		func(repo database.GitRepository) (types.GitRepositorySync, bool, error) {
			decrypt := func(value, what string) (string, error) {
				if value == "" {
					return "", nil
				}
				plain, err := crypto.Decrypt(value)
				if err != nil {
					return "", fmt.Errorf("failed to decrypt %s for repository %s for sync: %w", what, repo.ID, err)
				}
				return plain, nil
			}
			if repo.CredentialID != nil {
				id := *repo.CredentialID
				if _, ok := credentials[id]; !ok {
					credential, found := stored[id]
					if !found {
						return types.GitRepositorySync{}, false, fmt.Errorf("git credential %s of repository %s changed during the sync", id, repo.ID)
					}
					input, err := gitrepoInternal.DecryptCredential(credential)
					if err != nil {
						return types.GitRepositorySync{}, false, err
					}
					credentials[id] = input
				}
			}
			token, err := decrypt(kit.FromPtr(repo.Token), "token")
			if err != nil {
				return types.GitRepositorySync{}, false, err
			}
			sshKey, err := decrypt(kit.FromPtr(repo.SSHKey), "SSH key")
			if err != nil {
				return types.GitRepositorySync{}, false, err
			}
			signingKey, err := decrypt(repo.SigningKey, "signing key")
			if err != nil {
				return types.GitRepositorySync{}, false, err
			}
			passphrase, err := decrypt(repo.SigningKeyPassphrase, "signing key passphrase")
			if err != nil {
				return types.GitRepositorySync{}, false, err
			}

			return types.GitRepositorySync{
				CredentialID:           repo.CredentialID,
				ID:                     repo.ID,
				Name:                   repo.Name,
				URL:                    repo.URL,
				Provider:               repo.Provider,
				AuthType:               repo.AuthType,
				Username:               kit.FromPtr(repo.Username),
				Token:                  token,
				SSHKey:                 sshKey,
				SSHHostKeyVerification: repo.SSHHostKeyVerification,
				CommitAuthorName:       repo.CommitAuthorName,
				CommitAuthorEmail:      repo.CommitAuthorEmail,
				SigningKey:             signingKey,
				SigningKeyPassphrase:   passphrase,
				Description:            repo.Description,
				Enabled:                repo.Enabled,
				CreatedAt:              repo.CreatedAt,
				UpdatedAt:              kit.FromPtr(repo.UpdatedAt),
			}, true, nil
		},
		func(items []types.GitRepositorySync) types.GitRepositorySyncRequest {
			return types.GitRepositorySyncRequest{
				Repositories: items,
				Credentials:  credentials,
			}
		},
	)
}

func (s *Service) fanOutSyncToEnvironment[Model, Item, Request any](
	ctx context.Context,
	target *Target,
	kind string,
	path string,
	load func(context.Context) ([]Model, error),
	toSyncItem func(Model) (Item, bool, error),
	wrap func([]Item) Request,
) error {
	unlock, err := s.syncLocks.LockContext(ctx, target.id+"\x00"+path)
	if err != nil {
		return fmt.Errorf("sync cancelled while waiting for an in-flight sync: %w", err)
	}
	defer unlock()

	records, err := load(ctx)
	if err != nil {
		return fmt.Errorf("failed to get %s: %w", kind, err)
	}

	syncItems := make([]Item, 0, len(records))
	for _, record := range records {
		item, keep, toSyncItemErr := toSyncItem(record)
		if toSyncItemErr != nil {
			return toSyncItemErr
		}
		if keep {
			syncItems = append(syncItems, item)
		}
	}

	reqBody, err := json.Marshal(wrap(syncItems), json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("failed to marshal sync request: %w", err)
	}
	unchanged, finishDelivery, err := s.syncGate.Begin(ctx, target.id, path, reqBody)
	if err != nil {
		return fmt.Errorf("sync cancelled while waiting for an in-flight delivery: %w", err)
	}
	if unchanged {
		slog.DebugContext(ctx, "Skipping sync; payload unchanged since last delivery", "kind", kind, "environmentId", target.id, "environmentName", target.name)
		return nil
	}
	delivered := false
	defer func() { finishDelivery(delivered) }()

	slog.InfoContext(ctx, "Starting sync to environment", "kind", kind, "environmentId", target.id, "environmentName", target.name)

	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	slog.InfoContext(ctx, "Sending sync request to agent", "kind", kind, "path", path, "count", len(syncItems))

	var result struct {
		Data struct {
			Message string `json:"message"`
		} `json:"data"`
		Success bool `json:"success"`
	}
	if proxyJSONRequestForTargetErr := s.JSON(reqCtx, target, http.MethodPost, path, reqBody, &result); proxyJSONRequestForTargetErr != nil {
		return fmt.Errorf("failed to send sync request: %w", proxyJSONRequestForTargetErr)
	}

	if !result.Success {
		return fmt.Errorf("sync failed: %s", result.Data.Message)
	}
	delivered = true

	slog.InfoContext(ctx, "Successfully synced to environment", "kind", kind, "environmentId", target.id, "environmentName", target.name)

	return nil
}
