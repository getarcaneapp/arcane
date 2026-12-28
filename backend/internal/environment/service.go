package environment

import (
	"cmp"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"hash/maphash"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"go.uber.org/fx"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	mobyClient "github.com/moby/moby/client"

	kit "kit.getarcane.app"
	"kit.getarcane.app/cache"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/normalization"

	apikeyInternal "getarcane.dev/arcane/v3/internal/apikey"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/internal/environment/children/enrollment"
	"getarcane.dev/arcane/v3/internal/environment/children/health"
	"getarcane.dev/arcane/v3/internal/environment/children/proxy"
	"getarcane.dev/arcane/v3/internal/environment/children/snippets"
	"getarcane.dev/arcane/v3/internal/environment/children/swarm"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/internal/scheduler/entityjobs"
	"getarcane.dev/arcane/v3/internal/scheduler/jobcontext"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	"getarcane.dev/arcane/v3/internal/scheduler/schedule"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	EnvironmentService struct {
		*Lister
		RemoteTransport

		extraSyncs  []resourceSync
		remoteSyncs remoteSyncQueue

		variableSyncer   VariableSyncer
		db               *database.DB
		dockerService    *dockerInternal.DockerClientService
		tunnels          *agent.TunnelRegistry
		eventService     *eventInternal.EventService
		settingsService  *settingsInternal.SettingsService
		agentTokens      *agentTokenCache
		remoteEnvs       *remoteEnvSnapshotCache
		environmentCache *cache.Cache[environmentCacheKey, Environment]
		accessTokens     *cache.Cache[string, string]
		accessTokenIndex *accessTokenIndex
		jobs             *entityjobs.Registry
		config           *config.Config

		invalidateUser  UserInvalidator
		health          *health.Service
		snippets        *snippets.Service
		swarm           *swarm.Service
		enrollment      *enrollment.Service
		runtimeWatchers runtimeWatchers
		environmentGens [environmentCacheStripes]atomic.Uint64
	}

	VariableSyncer interface {
		SyncEnvironment(ctx context.Context, envID string) error
		ForgetSyncState(envID string)
	}

	RemoteProxy interface {
		ProxyJSONRequest(ctx context.Context, envID, method, path string, body []byte, out any) error
		ListEnabledRemoteEnvironmentIDs(ctx context.Context) ([]string, error)
	}

	RemoteTransport interface {
		RemoteProxy
		ExecuteRemoteRequest(ctx context.Context, envID, method, path string, body []byte) (*agent.RemoteResponse, error)
		OpenRemoteStream(ctx context.Context, envID, path string) (*http.Response, error)
		ProxyRequest(ctx context.Context, envID, method, path string, body []byte) ([]byte, int, error)
		ProxyJSONRequestForEnvironment(ctx context.Context, env Environment, method, path string, body []byte, out any) error
		SyncRegistriesToEnvironment(ctx context.Context, envID string) error
		SyncRemoteDestinationsToEnvironment(ctx context.Context, envID string) error
		SyncRepositoriesToEnvironment(ctx context.Context, envID string) error
		ForgetSyncState(envID string)
	}

	remoteTransport struct {
		*proxy.Service
	}

	UserInvalidator func(userID string)

	resourceSync struct {
		sync func(ctx context.Context, environmentID string) error
		kind string
	}

	SwarmNodeAgentEnvironmentParams struct {
		EnrollmentRequestHash *string
		SwarmManagerNodeID    *string
		ParentEnvironmentID   string
		NodeID                string
		Hostname              string
		UserID                string
		Username              string
	}

	AgentKeyParams struct {
		EnrollmentRequestHash *string
		PairedSwarmManagerID  *string
		UserID                string
		Username              string
	}

	EnrollAgentEnvironmentParams struct {
		EnrollmentRequestHash *string
		Hostname              string
	}

	CreateEnrollmentTokenParams struct {
		Request types.CreateEnrollmentTokenRequest
		Actor   types.Actor
	}

	RevealEnrollmentTokenParams struct {
		Permissions *authz.PermissionSet
		ID          string
		Actor       types.Actor
	}

	AgentDeploymentSnippetsParams struct {
		MTLS          *agent.MTLS
		EnvironmentID string
		ManagerURL    string
		Token         string
	}

	DeploymentSnippets struct {
		MTLS            *types.DeploymentSnippetMTLS
		DockerRun       string
		DockerCompose   string
		InstallCommand  string
		EnrollmentToken string
	}

	EnvironmentServiceParams struct {
		fx.In

		DB              *database.DB
		DockerService   *dockerInternal.DockerClientService
		EventService    *eventInternal.EventService
		SettingsService *settingsInternal.SettingsService
		APIKeyService   *apikeyInternal.ApiKeyService
		Lister          *Lister
		RemoteTransport RemoteTransport
		VariableSyncer  VariableSyncer
		InvalidateUser  UserInvalidator
		Config          *config.Config
		Ctx             context.Context
		Scheduler       types.DynamicScheduler
		Admission       *runs.Admission
		Tunnels         *agent.TunnelRegistry
	}
)

const (
	LocalEnvironmentID           = "0"
	localEnvironmentFallbackName = "Local"
	legacyLocalEnvironmentName   = "Local Docker"
	SyncDeliveryExpiry           = time.Hour

	agentTokenCacheTTL     = time.Minute
	environmentCacheTTL    = 30 * time.Second
	environmentLoadTimeout = 10 * time.Second
	remoteSyncTimeout      = time.Minute
	maxAccessTokenLength   = 128

	defaultEnvironmentHealthInterval = "*/2 * * * *"
	environmentHealthCheckTimeout    = 90 * time.Second
	environmentHealthJobPrefix       = "environment-health:"
	environmentHealthAdmissionScope  = "environment-health"
	tunnelReconnectTimeout           = 30 * time.Second
)

var (
	ErrEnvironmentAccessTokenRequired = errors.New("agent access token required")
	ErrInvalidEnvironmentAccessToken  = errors.New("invalid agent access token")
	ErrEnvironmentNotFound            = common.Classify(common.ErrNotFound, errors.New("agent not found"))
	ErrLocalEnvironmentTunnel         = common.Classify(common.ErrValidation, errors.New("the local agent has no tunnel"))
	ErrAgentTunnelNotConnected        = common.Classify(common.ErrConflict, errors.New("agent tunnel is not connected"))
	ErrEnrollmentTokenRevealForbidden = common.Classify(common.ErrForbidden, errors.New("revealing an agent's enrollment token requires the environments:pair permission for that agent"))
	agentSlugPattern                  = regexp.MustCompile(`[^a-z0-9]+`)
)

func (s *EnvironmentService) ForgetSyncState(environmentID string) {
	s.RemoteTransport.ForgetSyncState(environmentID)
	s.variableSyncer.ForgetSyncState(environmentID)
}

func NewRemoteTransport(db *database.DB, settingsService *settingsInternal.SettingsService, tunnels *agent.TunnelRegistry) RemoteTransport {
	return remoteTransport{Service: proxy.New(proxy.Config{
		DB:              db,
		Tunnels:         tunnels,
		SettingsService: settingsService,
		SyncGate:        &concurrency.SyncGate{Expiry: SyncDeliveryExpiry},
	})}
}

func (t remoteTransport) ProxyJSONRequestForEnvironment(ctx context.Context, env Environment, method, path string, body []byte, out any) error {
	proxyCtx, cancel := t.Context(ctx)
	defer cancel()

	target, err := proxy.NewTarget(env.ID, env.Name, env.AccessToken)
	if err != nil {
		return err
	}

	return t.JSON(proxyCtx, target, method, path, body, out)
}

func NewEnvironmentService(p EnvironmentServiceParams) *EnvironmentService {
	return &EnvironmentService{
		Lister:          p.Lister,
		RemoteTransport: p.RemoteTransport,
		variableSyncer:  p.VariableSyncer,
		invalidateUser:  p.InvalidateUser,
		db:              p.DB,
		dockerService:   p.DockerService,
		tunnels:         p.Tunnels,
		eventService:    p.EventService,
		settingsService: p.SettingsService,
		agentTokens: &agentTokenCache{
			byToken: &cache.Cache[string, string]{
				Capacity:        1024,
				TTL:             agentTokenCacheTTL,
				JanitorInterval: agentTokenCacheTTL,
			},
			byEnvID: make(map[string]string),
		},
		remoteEnvs: &remoteEnvSnapshotCache{envs: make(map[string]Environment)},
		// Caches records by ID, including misses, for hot paths that read only CRUD-managed fields.
		environmentCache: &cache.Cache[environmentCacheKey, Environment]{
			Capacity:        256,
			TTL:             environmentCacheTTL,
			JanitorInterval: environmentCacheTTL,
			CacheMisses:     true,
		},
		accessTokens: &cache.Cache[string, string]{
			Capacity:        1024,
			TTL:             environmentCacheTTL,
			JanitorInterval: environmentCacheTTL,
		},
		accessTokenIndex: &accessTokenIndex{
			byEnvID:  make(map[string]string),
			byHashed: make(map[string]int),
		},
		jobs: entityjobs.New(entityjobs.Config{
			Lifecycle:      p.Ctx,
			Scheduler:      p.Scheduler,
			Admission:      p.Admission,
			JobPrefix:      environmentHealthJobPrefix,
			AdmissionScope: environmentHealthAdmissionScope,
		}),
		config:          p.Config,
		runtimeWatchers: runtimeWatchers{chans: make(map[int]chan struct{})},
		remoteSyncs: remoteSyncQueue{
			running: make(map[string]bool),
			pending: make(map[string]bool),
		},
		health:     health.New(p.DockerService, p.Tunnels),
		snippets:   snippets.New(p.EventService),
		swarm:      swarm.New(p.APIKeyService),
		enrollment: enrollment.New(p.DB),
	}
}

func (s *EnvironmentService) ResolveAgentEnvironmentByToken(ctx context.Context, token string) (string, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return "", errors.New("agent token required")
	}

	staleEnvironmentID, wasCached := s.agentTokens.byToken.Peek(token)
	if envID, ok, _ := s.agentTokens.byToken.Get(token); ok {
		cached, err := s.GetEnvironmentByIDCached(ctx, envID)
		if err != nil {
			return "", fmt.Errorf("failed to resolve cached agent environment: %w", err)
		}
		if subtle.ConstantTimeCompare([]byte(kit.FromPtr(cached.AccessToken)), []byte(token)) == 1 {
			if cached.Enabled {
				return envID, nil
			}
			s.agentTokens.sync(envID, "")
			return "", errors.New("invalid agent token")
		}
		// A resolve racing a rotation can re-cache the old token; drop it and ask the database.
		s.agentTokens.byToken.Delete(token)
	}
	if wasCached {
		s.agentTokens.mu.Lock()
		if currentToken, indexed := s.agentTokens.byEnvID[staleEnvironmentID]; indexed && currentToken == token {
			delete(s.agentTokens.byEnvID, staleEnvironmentID)
		}
		s.agentTokens.mu.Unlock()
	}

	var env Environment
	if err := s.db.WithContext(ctx).
		Select("id", "access_token").
		Where("id <> ?", LocalEnvironmentID).
		Where("enabled = ?", true).
		Where("access_token = ?", token).
		First(&env).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return "", fmt.Errorf("failed to resolve agent environment by token: %w", err)
		}
		// Log agent environment counts so a miss can be diagnosed; only the token's
		// length and irreversible fingerprint are logged.
		if slog.Default().Enabled(ctx, slog.LevelDebug) {
			var totalAgentEnvs int64
			var agentEnvsWithToken int64
			totalAgentEnvsErr := s.db.WithContext(ctx).Model(&Environment{}).Where("id <> ?", LocalEnvironmentID).Count(&totalAgentEnvs).Error
			agentEnvsWithTokenErr := s.db.WithContext(ctx).Model(&Environment{}).
				Where("id <> ?", LocalEnvironmentID).
				Where("access_token IS NOT NULL AND access_token != ?", "").
				Count(&agentEnvsWithToken).Error

			args := []any{
				"token_length", len(token),
				"token_fingerprint", agent.RedactedTokenFingerprint(token),
			}
			if totalAgentEnvsErr == nil {
				args = append(args, "agent_envs_total", totalAgentEnvs)
			}
			if agentEnvsWithTokenErr == nil {
				args = append(args, "agent_envs_with_access_token", agentEnvsWithToken)
			}
			slog.DebugContext(ctx, "Agent token did not match any environment", args...)
		}
		return "", errors.New("invalid agent token")
	}

	s.agentTokens.sync(env.ID, token)
	return env.ID, nil
}

func (s *EnvironmentService) ResolveEnvironmentName(ctx context.Context, environmentID string) string {
	environmentID = cmp.Or(strings.TrimSpace(environmentID), LocalEnvironmentID)
	env, err := s.GetEnvironmentByIDCached(ctx, environmentID)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			slog.WarnContext(ctx, "failed to resolve environment name", "environmentId", environmentID, "error", err)
		}
		return DisplayName(environmentID, "")
	}
	return DisplayName(env.ID, env.Name)
}

func (s *EnvironmentService) EnsureLocalEnvironment(ctx context.Context, appUrl string) error {
	hostName := func() string {
		osHostName, _ := os.Hostname()
		return cmp.Or(s.dockerService.Hostname(ctx), strings.TrimSpace(osHostName), localEnvironmentFallbackName)
	}

	var existingEnv Environment
	err := s.db.WithContext(ctx).Where("id = ?", LocalEnvironmentID).First(&existingEnv).Error

	if err == nil {
		updates := map[string]any{}
		if existingEnv.ApiUrl != appUrl {
			updates["api_url"] = appUrl
		}
		if existingEnv.Name == legacyLocalEnvironmentName {
			updates["name"] = hostName()
		}
		if len(updates) == 0 {
			return nil
		}
		if updateLocalErr := s.db.WithContext(ctx).Model(&existingEnv).Updates(updates).Error; updateLocalErr != nil {
			return fmt.Errorf("failed to update local environment: %w", updateLocalErr)
		}
		s.invalidateEnvironmentCache(LocalEnvironmentID)
		slog.InfoContext(ctx, "updated local environment", "id", LocalEnvironmentID, "updates", updates)
		return nil
	}

	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("failed to check for local environment: %w", err)
	}

	now := time.Now()
	if createLocalEnvironmentErr := s.db.WithContext(ctx).Create(&Environment{
		ID:        LocalEnvironmentID,
		CreatedAt: now,
		UpdatedAt: new(now),
		Name:      hostName(),
		ApiUrl:    appUrl,
		Status:    string(EnvironmentStatusOnline),
		Enabled:   true,
	}).Error; createLocalEnvironmentErr != nil {
		return fmt.Errorf("failed to create local environment: %w", createLocalEnvironmentErr)
	}
	s.invalidateEnvironmentCache(LocalEnvironmentID)

	slog.InfoContext(ctx, "created local environment record", "id", LocalEnvironmentID)
	return nil
}

func (s *EnvironmentService) CreateEnvironment(ctx context.Context, env *Environment, userID, username *string) (*Environment, error) {
	if err := normalization.Normalize(env); err != nil {
		return nil, err
	}
	id := uuid.New().String()
	now := time.Now()
	apiURL := cmp.Or(env.ApiUrl, "agent://"+cmp.Or(strings.Trim(agentSlugPattern.ReplaceAllString(strings.ToLower(env.Name), "-"), "-"), id))
	var apiURLTaken int64
	if err := s.db.WithContext(ctx).Model(&Environment{}).Where("lower(api_url) = ?", strings.ToLower(apiURL)).Count(&apiURLTaken).Error; err != nil {
		return nil, fmt.Errorf("failed to check environment api url: %w", err)
	}
	*env = Environment{ //exhaustruct:enforce
		BaseModel: database.BaseModel{
			ID:        id,
			CreatedAt: now,
			UpdatedAt: new(now),
		},
		Name:   env.Name,
		ApiUrl: kit.Ternary(apiURLTaken > 0, apiURL+"-"+id, apiURL),
		// Only set status to offline if not already set (e.g., API key flow sets it to pending)
		Status:                cmp.Or(env.Status, string(EnvironmentStatusOffline)),
		Enabled:               env.Enabled,
		Hidden:                env.Hidden,
		LastSeen:              env.LastSeen,
		LastAgentTransport:    env.LastAgentTransport,
		AccessToken:           env.AccessToken,
		ApiKeyID:              env.ApiKeyID,
		ParentEnvironmentID:   env.ParentEnvironmentID,
		SwarmNodeID:           env.SwarmNodeID,
		PairedSwarmManagerID:  nil,
		SwarmManagerNodeID:    env.SwarmManagerNodeID,
		EnrollmentRequestHash: env.EnrollmentRequestHash,
	}

	if err := s.db.WithContext(ctx).Create(env).Error; err != nil {
		return nil, fmt.Errorf("failed to create environment: %w", err)
	}

	s.createEnvironmentEvent(ctx, env.ID, env.Name, eventInternal.EventTypeEnvironmentCreate,
		"Agent Created", fmt.Sprintf("Agent '%s' was created", env.Name), eventInternal.EventSeveritySuccess, userID, username)

	if env.Enabled {
		s.registerHealthJob(ctx, env.ID)
	}
	s.accessTokenIndex.sync(env.ID, kit.FromPtr(env.AccessToken))
	s.remoteEnvs.put(*env)
	s.invalidateEnvironmentCache(env.ID)
	s.NotifyRuntimeStateChanged()

	return env, nil
}

func (s *EnvironmentService) GetEnvironmentByID(ctx context.Context, id string) (*Environment, error) {
	var envRecord Environment
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&envRecord).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrEnvironmentNotFound
		}
		return nil, fmt.Errorf("failed to get environment: %w", err)
	}
	return &envRecord, nil
}

func (s *EnvironmentService) UpdateEnvironment(ctx context.Context, id string, updates map[string]any, userID, username *string) (*Environment, error) {
	if name, ok := updates["name"].(string); ok {
		updates["name"] = normalization.Text(name, normalization.TextOptions{Trim: true, NFC: true})
	}
	current, err := s.GetEnvironmentByID(ctx, id)
	if err != nil {
		return nil, err
	}

	updates["updated_at"] = new(time.Now())

	if updateEnvironmentErr := s.db.WithContext(ctx).Model(&Environment{}).Where("id = ?", id).Updates(updates).Error; updateEnvironmentErr != nil {
		return nil, fmt.Errorf("failed to update environment: %w", updateEnvironmentErr)
	}
	updated, err := s.afterEnvironmentUpdate(ctx, id, updates, userID, username)
	if err != nil {
		return nil, err
	}
	if updated.Enabled && current.Name != updated.Name && !s.config.AgentEnabled {
		if syncErr := s.variableSyncer.SyncEnvironment(ctx, id); syncErr != nil {
			slog.WarnContext(ctx, "Failed to sync variables after environment rename", "environmentId", id, "error", syncErr)
		}
	}
	return updated, nil
}

func (s *EnvironmentService) afterEnvironmentUpdate(ctx context.Context, id string, updates map[string]any, userID, username *string) (*Environment, error) {
	s.invalidateEnvironmentCache(id)
	s.NotifyRuntimeStateChanged()

	updated, err := s.GetEnvironmentByID(ctx, id)
	if err != nil {
		return nil, err
	}
	s.remoteEnvs.put(*updated)

	if _, ok := updates["access_token"]; ok {
		s.agentTokens.sync(id, "")
		s.accessTokenIndex.sync(id, kit.FromPtr(updated.AccessToken))
	}

	if rawEnabled, ok := updates["enabled"]; ok {
		if enabled, isBool := rawEnabled.(bool); isBool {
			if enabled {
				s.registerHealthJob(ctx, id)
			} else {
				s.jobs.Unregister(ctx, id)
				s.agentTokens.sync(id, "")
				s.tunnels.Unregister(id)
			}
		}
	}

	if id != LocalEnvironmentID {
		s.createEnvironmentEvent(ctx, id, updated.Name, eventInternal.EventTypeEnvironmentUpdate,
			"Agent Updated", fmt.Sprintf("Agent '%s' was updated", updated.Name), eventInternal.EventSeverityInfo, userID, username)
	}

	return updated, nil
}

func (s *EnvironmentService) DeleteEnvironment(ctx context.Context, id string, userID, username *string) error {
	env, err := s.GetEnvironmentByID(ctx, id)
	if err != nil {
		return err
	}

	s.jobs.Unregister(ctx, id)

	var syncIDs, federatedUserIDs []string
	if transactionErr := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if loadSyncIDsErr := tx.Table("gitops_syncs").
			Where("environment_id = ?", id).
			Pluck("id", &syncIDs).Error; loadSyncIDsErr != nil {
			return fmt.Errorf("failed to list environment gitops syncs: %w", loadSyncIDsErr)
		}

		if len(syncIDs) > 0 {
			if clearProjectLinksErr := tx.Table("projects").
				Where("gitops_managed_by IN ?", syncIDs).
				Update("gitops_managed_by", nil).Error; clearProjectLinksErr != nil {
				return fmt.Errorf("failed to clear environment gitops project references: %w", clearProjectLinksErr)
			}
			if deleteSyncsErr := tx.Exec("DELETE FROM gitops_syncs WHERE environment_id = ?", id).Error; deleteSyncsErr != nil {
				return fmt.Errorf("failed to delete environment gitops syncs: %w", deleteSyncsErr)
			}
		}
		if loadFederatedUsersErr := tx.Table("federated_credentials").
			Where("environment_id = ?", id).
			Pluck("identity_user_id", &federatedUserIDs).Error; loadFederatedUsersErr != nil {
			return fmt.Errorf("failed to list environment federated credentials: %w", loadFederatedUsersErr)
		}
		envScopedUserIDs, loadScopedErr := listEnvScopedRoleUsers(tx, id)
		if loadScopedErr != nil {
			return loadScopedErr
		}
		if len(federatedUserIDs) > 0 {
			if deleteCredentialsErr := tx.Exec("DELETE FROM federated_credentials WHERE environment_id = ?", id).Error; deleteCredentialsErr != nil {
				return fmt.Errorf("failed to delete environment federated credentials: %w", deleteCredentialsErr)
			}
			if deleteUsersErr := tx.Exec("DELETE FROM users WHERE id IN ?", federatedUserIDs).Error; deleteUsersErr != nil {
				return fmt.Errorf("failed to delete environment federated service users: %w", deleteUsersErr)
			}
		}
		federatedUserIDs = kit.Unique(slices.Concat(federatedUserIDs, envScopedUserIDs))
		if deleteVariablesErr := tx.Exec(`DELETE FROM global_variables
			WHERE all_environments = ?
			AND id IN (SELECT global_variable_id FROM global_variable_environments WHERE environment_id = ?)
			AND id NOT IN (SELECT global_variable_id FROM global_variable_environments WHERE environment_id <> ?)`,
			false, id, id).Error; deleteVariablesErr != nil {
			return fmt.Errorf("failed to delete environment-scoped global variables: %w", deleteVariablesErr)
		}
		if deleteVariableScopesErr := tx.Exec("DELETE FROM global_variable_environments WHERE environment_id = ?", id).Error; deleteVariableScopesErr != nil {
			return fmt.Errorf("failed to delete environment global variable scopes: %w", deleteVariableScopesErr)
		}
		if deleteProvidersErr := tx.Exec(`DELETE FROM providers
			WHERE all_environments = ?
			AND id IN (SELECT provider_id FROM provider_environments WHERE environment_id = ?)
			AND id NOT IN (SELECT provider_id FROM provider_environments WHERE environment_id <> ?)`,
			false, id, id).Error; deleteProvidersErr != nil {
			return fmt.Errorf("failed to delete environment-scoped providers: %w", deleteProvidersErr)
		}
		if deleteTokensErr := tx.Exec("DELETE FROM enrollment_tokens WHERE environment_id = ?", id).Error; deleteTokensErr != nil {
			return fmt.Errorf("failed to delete environment enrollment tokens: %w", deleteTokensErr)
		}
		if deleteEnvironmentErr := tx.Delete(&Environment{}, "id = ?", id).Error; deleteEnvironmentErr != nil {
			return fmt.Errorf("failed to delete environment: %w", deleteEnvironmentErr)
		}
		return nil
	}); transactionErr != nil {
		if env.Enabled {
			s.registerHealthJob(ctx, env.ID)
		}
		return transactionErr
	}

	// The deleted GitOps syncs' jobs live in the gitops registry, so remove them by name.
	for _, syncID := range syncIDs {
		s.jobs.Scheduler().RemoveJob(s.jobs.Context(), entityjobs.GitOpsSyncJobPrefix+syncID)
	}

	for _, federatedUserID := range federatedUserIDs {
		s.invalidateUser(federatedUserID)
	}

	s.agentTokens.sync(id, "")
	s.accessTokenIndex.sync(id, "")
	s.invalidateEnvironmentCache(id)
	s.tunnels.Forget(ctx, id)
	s.ForgetSyncState(id)
	s.remoteEnvs.mu.Lock()
	delete(s.remoteEnvs.envs, id)
	s.remoteEnvs.revision++
	s.remoteEnvs.mu.Unlock()
	s.NotifyRuntimeStateChanged()

	s.createEnvironmentEvent(ctx, id, env.Name, eventInternal.EventTypeEnvironmentDelete,
		"Agent Deleted", fmt.Sprintf("Agent '%s' was deleted", env.Name), eventInternal.EventSeverityWarning, userID, username)

	return nil
}

func listEnvScopedRoleUsers(tx *gorm.DB, envID string) ([]string, error) {
	var userIDs []string
	if err := tx.Table("user_role_assignments").
		Where("environment_id = ?", envID).
		Distinct("user_id").
		Pluck("user_id", &userIDs).Error; err != nil {
		return nil, fmt.Errorf("failed to list environment-scoped role assignees: %w", err)
	}
	if m := tx.Migrator(); m.HasTable("group_members") && m.HasTable("group_role_assignments") {
		var groupUserIDs []string
		if err := tx.Table("group_members AS gm").
			Joins("INNER JOIN group_role_assignments gra ON gra.group_id = gm.group_id").
			Where("gra.environment_id = ?", envID).
			Distinct("gm.user_id").
			Pluck("gm.user_id", &groupUserIDs).Error; err != nil {
			return nil, fmt.Errorf("failed to list environment-scoped group members: %w", err)
		}
		userIDs = append(userIDs, groupUserIDs...)
	}
	return userIDs, nil
}

func (s *EnvironmentService) createEnvironmentEvent(
	ctx context.Context,
	envID, envName string,
	eventType eventInternal.EventType,
	title, description string,
	severity eventInternal.EventSeverity,
	userID, username *string,
) {
	eventCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := s.eventService.CreateEvent(eventCtx, eventInternal.CreateEventRequest{
		Type:          eventType,
		Severity:      severity,
		Title:         title,
		Description:   description,
		ResourceType:  new("environment"),
		ResourceID:    new(envID),
		ResourceName:  new(envName),
		UserID:        userID,
		Username:      username,
		EnvironmentID: new(envID),
	}); err != nil {
		slog.WarnContext(ctx, "Failed to record environment event", "environmentId", envID, "eventType", eventType, "error", err)
	}
}

func (s *EnvironmentService) RegenerateEnvironmentApiKey(ctx context.Context, env *Environment, p AgentKeyParams) (string, error) {
	return s.swarm.RotateApiKey(ctx, env.ID, env.ApiKeyID,
		func(linkCtx context.Context, apiKeyID, apiKey string) error {
			return s.linkEnvironmentApiKey(linkCtx, env.ID, apiKeyID, apiKey, env.Name, p)
		})
}

func (s *EnvironmentService) linkEnvironmentApiKey(ctx context.Context, envID, newApiKeyID, apiKey, envName string, p AgentKeyParams) error {
	// Persisted, cached, and returned keys must stay byte-identical: token lookup is direct equality.
	apiKey = strings.TrimSpace(apiKey)

	result := s.db.WithContext(ctx).Model(&Environment{}).Where("id = ?", envID).Updates(map[string]any{
		"paired_swarm_manager_id": p.PairedSwarmManagerID,
		"enrollment_request_hash": p.EnrollmentRequestHash,
		"api_key_id":              newApiKeyID,
		"access_token":            apiKey,
		"status":                  string(EnvironmentStatusPending),
		"last_seen":               nil,
	})
	if result.Error != nil {
		return fmt.Errorf("failed to update environment with new API key: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		// Otherwise a rotation would succeed without linking the new key.
		return ErrEnvironmentNotFound
	}
	s.invalidateEnvironmentCache(envID)
	s.NotifyRuntimeStateChanged()

	s.agentTokens.sync(envID, "")
	s.accessTokenIndex.sync(envID, apiKey)
	s.remoteEnvs.mu.Lock()
	s.remoteEnvs.revision++
	if envRecord, ok := s.remoteEnvs.envs[envID]; ok {
		s.remoteEnvs.envs[envID] = Environment{ //exhaustruct:enforce
			BaseModel: database.BaseModel{
				ID:        envRecord.ID,
				CreatedAt: envRecord.CreatedAt,
				UpdatedAt: new(time.Now()),
			},
			Name:                  envRecord.Name,
			ApiUrl:                envRecord.ApiUrl,
			Status:                string(EnvironmentStatusPending),
			Enabled:               envRecord.Enabled,
			Hidden:                envRecord.Hidden,
			LastSeen:              nil,
			LastAgentTransport:    envRecord.LastAgentTransport,
			AccessToken:           &apiKey,
			ApiKeyID:              &newApiKeyID,
			ParentEnvironmentID:   envRecord.ParentEnvironmentID,
			SwarmNodeID:           envRecord.SwarmNodeID,
			SwarmManagerNodeID:    envRecord.SwarmManagerNodeID,
			PairedSwarmManagerID:  p.PairedSwarmManagerID,
			EnrollmentRequestHash: p.EnrollmentRequestHash,
		}
	}
	s.remoteEnvs.mu.Unlock()
	s.tunnels.Unregister(envID)

	s.createEnvironmentEvent(ctx, envID, envName, eventInternal.EventTypeEnvironmentApiKeyRegenerated,
		"API Key Regenerated", "Agent API key was regenerated and status set to pending", eventInternal.EventSeverityInfo, new(p.UserID), new(p.Username))

	return nil
}

func (s *EnvironmentService) ResolveEventEnvironmentByAccessToken(ctx context.Context, token string) (string, error) {
	env, err := s.ResolveEnvironmentByAccessToken(ctx, token)
	if err != nil {
		return "", err
	}
	return kit.Ternary(env.Enabled && env.ID != types.LocalDockerEnvironmentID, env.ID, ""), nil
}

func (s *EnvironmentService) ResolveEnvironmentByAccessToken(ctx context.Context, token string) (*Environment, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrEnvironmentAccessTokenRequired
	}

	if envID, ok, _ := s.accessTokens.Get(token); ok {
		cached, err := s.GetEnvironmentByIDCached(ctx, envID)
		if err == nil && subtle.ConstantTimeCompare([]byte(kit.FromPtr(cached.AccessToken)), []byte(token)) == 1 {
			return cached, nil
		}
		s.accessTokens.Delete(token)
	}

	var env Environment
	if err := s.db.WithContext(ctx).
		Where("access_token = ?", token).
		First(&env).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrInvalidEnvironmentAccessToken
		}
		return nil, fmt.Errorf("failed to resolve environment by access token: %w", err)
	}

	s.accessTokens.Set(cache.Entry[string, string]{
		Key:   token,
		Value: env.ID,
	})
	return &env, nil
}

func (s *EnvironmentService) LoadAccessTokens(ctx context.Context) error {
	var envs []Environment
	if err := s.db.WithContext(ctx).
		Select("id", "access_token").
		Where("access_token IS NOT NULL AND access_token != ?", "").
		Find(&envs).Error; err != nil {
		return fmt.Errorf("failed to load environment access tokens: %w", err)
	}
	for _, env := range envs {
		s.accessTokenIndex.sync(env.ID, kit.FromPtr(env.AccessToken))
	}
	return nil
}

func (s *EnvironmentService) IsKnownAccessToken(token string) bool {
	token = strings.TrimSpace(token)
	if token == "" || len(token) > maxAccessTokenLength {
		return false
	}
	hashed := kit.SHA256Hex(token)
	s.accessTokenIndex.mu.RLock()
	defer s.accessTokenIndex.mu.RUnlock()
	_, ok := s.accessTokenIndex.byHashed[hashed]
	return ok
}

func (s *EnvironmentService) SyncResourcesToEnvironment(ctx context.Context, environmentID string, user *types.Actor, activityService activity.Service) (string, error) {
	if _, err := s.GetEnvironmentByID(ctx, environmentID); err != nil {
		return "", err
	}
	return activity.RunHandlerActivity(ctx, activityService, activity.HandlerOptions{
		EnvironmentID:  environmentID,
		Type:           types.ActivityTypeResourceAction,
		ResourceType:   "environment",
		ResourceID:     environmentID,
		ResourceName:   environmentID,
		User:           user,
		Step:           "Syncing agent",
		Message:        "Syncing container registries, remote destinations, and git repositories",
		SuccessMessage: "Agent synced successfully",
		Metadata:       database.JSON{"action": "sync_environment"},
	}, func(ctx context.Context) error {
		var failedGroups []string
		var unreachable []error

		s.RemoteTransport.ForgetSyncState(environmentID)
		for _, resource := range s.resourceSyncs() {
			if err := resource.sync(ctx, environmentID); err != nil {
				slog.WarnContext(ctx, "Failed to sync resources", "kind", resource.kind, "environmentId", environmentID, "error", err.Error())
				failedGroups = append(failedGroups, resource.kind)
				if transportErr, _ := errors.AsType[*agent.TransportError](err); transportErr.Unavailable() {
					unreachable = append(unreachable, transportErr)
				}
			}
		}

		if len(failedGroups) > 0 && len(unreachable) == len(failedGroups) {
			return common.Classify(common.ErrUnavailable, fmt.Errorf("failed to sync %s: %w", strings.Join(failedGroups, ", "), unreachable[0]))
		}
		if len(failedGroups) > 0 {
			return errors.New("Failed to sync " + strings.Join(failedGroups, ", ") + ". Other resource groups may have synced successfully. Check the manager logs, correct the failed sync, and retry.")
		}

		return nil
	})
}

// RegisterResourceSync adds a manager resource during application setup.
func (s *EnvironmentService) RegisterResourceSync(kind string, syncEnvironment func(context.Context, string) error) {
	s.extraSyncs = append(s.extraSyncs, resourceSync{kind: kind, sync: syncEnvironment})
}

func (s *EnvironmentService) resourceSyncs() []resourceSync {
	return append([]resourceSync{
		{kind: "container registries", sync: s.SyncRegistriesToEnvironment},
		{kind: "remote destinations", sync: s.SyncRemoteDestinationsToEnvironment},
		{kind: "git repositories", sync: s.SyncRepositoriesToEnvironment},
	}, s.extraSyncs...)
}

func DisplayName(environmentID, storedName string) string {
	if name := strings.TrimSpace(storedName); name != "" {
		return name
	}
	id := strings.TrimSpace(environmentID)
	return kit.Ternary(id == "" || id == LocalEnvironmentID, localEnvironmentFallbackName, id)
}

func (s *EnvironmentService) GetActiveRemoteEnvironmentSnapshot(environmentID string) kit.Option[Environment] {
	s.remoteEnvs.mu.RLock()
	envRecord, ok := s.remoteEnvs.envs[environmentID]
	s.remoteEnvs.mu.RUnlock()
	if !ok || envRecord.ID == "" || envRecord.ID == "0" || !envRecord.Enabled || envRecord.Hidden {
		return kit.None[Environment]()
	}
	return kit.Some(envRecord)
}

func (s *EnvironmentService) ListActiveRemoteEnvironments(ctx context.Context) ([]Environment, error) {
	s.remoteEnvs.mu.RLock()
	seeded := s.remoteEnvs.seeded
	environments := slices.AppendSeq(make([]Environment, 0, len(s.remoteEnvs.envs)), maps.Values(s.remoteEnvs.envs))
	s.remoteEnvs.mu.RUnlock()

	if !seeded {
		var err error
		if environments, err = s.ListRemoteEnvironments(ctx); err != nil {
			return nil, err
		}
	}

	slices.SortFunc(environments, func(a, b Environment) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return environments, nil
}

func (s *EnvironmentService) GetEnvironmentByIDCached(ctx context.Context, id string) (*Environment, error) {
	key := environmentCacheKey{gen: s.environmentGens[maphash.String(environmentCacheSeed, id)%environmentCacheStripes].Load(), id: id}
	envRecord, found, err := s.environmentCache.GetOrLoad(key, func(k environmentCacheKey) (Environment, bool, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), environmentLoadTimeout)
		defer cancel()
		loaded, loadErr := s.GetEnvironmentByID(loadCtx, k.id)
		if errors.Is(loadErr, ErrEnvironmentNotFound) {
			return Environment{}, false, nil
		}
		if loadErr != nil {
			return Environment{}, false, loadErr
		}
		return *loaded, true, nil
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrEnvironmentNotFound
	}
	return &envRecord, nil
}

func (s *EnvironmentService) invalidateEnvironmentCache(id string) {
	previous := s.environmentGens[maphash.String(environmentCacheSeed, id)%environmentCacheStripes].Add(1) - 1
	s.environmentCache.Delete(environmentCacheKey{gen: previous, id: id})
}

func (s *EnvironmentService) ListVisibleEnvironments(ctx context.Context) ([]types.Environment, error) {
	var envs []Environment
	if err := s.db.WithContext(ctx).
		Model(&Environment{}).
		Where("hidden = ?", false).
		Order("created_at asc, id asc").
		Find(&envs).Error; err != nil {
		return nil, fmt.Errorf("failed to list visible environments: %w", err)
	}

	out := make([]types.Environment, len(envs))
	for i := range envs {
		out[i] = envs[i].toDTO()
	}
	return out, nil
}

func (s *EnvironmentService) ListRemoteEnvironments(ctx context.Context) ([]Environment, error) {
	s.remoteEnvs.mu.RLock()
	revision := s.remoteEnvs.revision
	s.remoteEnvs.mu.RUnlock()

	var envs []Environment
	if err := s.db.WithContext(ctx).
		Model(&Environment{}).
		Where("id != ?", LocalEnvironmentID).
		Where("enabled = ?", true).
		Where("hidden = ?", false).
		Find(&envs).Error; err != nil {
		return nil, fmt.Errorf("failed to list remote environments: %w", err)
	}

	s.remoteEnvs.mu.Lock()
	defer s.remoteEnvs.mu.Unlock()
	if s.remoteEnvs.revision != revision {
		return envs, nil
	}
	s.remoteEnvs.envs = make(map[string]Environment, len(envs))
	for _, envRecord := range envs {
		s.remoteEnvs.envs[envRecord.ID] = envRecord
	}
	s.remoteEnvs.seeded = true
	s.remoteEnvs.revision++
	return envs, nil
}

func (s *EnvironmentService) SubscribeRuntimeChanges() (<-chan struct{}, func()) {
	w := &s.runtimeWatchers
	w.mu.Lock()
	defer w.mu.Unlock()

	w.seq++
	id := w.seq
	// Capacity 1: watchers read live state, so a second pending signal is redundant.
	ch := make(chan struct{}, 1)
	w.chans[id] = ch

	return ch, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.chans, id)
	}
}

func (s *EnvironmentService) NotifyRuntimeStateChanged() {
	s.runtimeWatchers.mu.Lock()
	defer s.runtimeWatchers.mu.Unlock()

	for _, ch := range s.runtimeWatchers.chans {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (s *EnvironmentService) registerHealthJob(ctx context.Context, envID string) {
	if s.config.AgentEnabled || (envID == LocalEnvironmentID && !s.config.LocalDockerEnabled) {
		return
	}
	s.jobs.Register(ctx, envID,
		func(ctx context.Context) string {
			return schedule.Or(ctx, s.settingsService.GetStringSetting(ctx, "environmentHealthInterval"), defaultEnvironmentHealthInterval, environmentHealthJobPrefix+envID)
		},
		func(ctx context.Context) (types.SchedulerOutcome, error) { return s.runHealthCheck(ctx, envID) },
		func(context.Context, types.SchedulerRun) (types.SchedulerOutcome, error) {
			return types.SchedulerOutcome{Status: types.RunStatusRetrying, Message: "Connection checks can safely resume"}, nil
		},
	)
}

func (s *EnvironmentService) ListEnabledEnvironmentIDs(ctx context.Context) ([]string, error) {
	var ids []string
	query := s.db.WithContext(ctx).Table("environments").Where("enabled = ?", true)
	if !s.config.LocalDockerEnabled {
		query = query.Where("id <> ?", LocalEnvironmentID)
	}
	if err := query.Pluck("id", &ids).Error; err != nil {
		return nil, fmt.Errorf("failed to list enabled environments: %w", err)
	}
	return ids, nil
}

func (s *EnvironmentService) RescheduleHealthJobs(ctx context.Context) {
	ids, err := s.ListEnabledEnvironmentIDs(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "failed to list environments for health jobs", "error", err)
		return
	}
	for _, id := range ids {
		s.registerHealthJob(ctx, id)
	}
	slog.InfoContext(ctx, "Registered environment health jobs", "count", len(ids))
}

// Child runs retain the parent identity so authorization is checked at execution.
func (s *EnvironmentService) RunHealthChecksNow(ctx context.Context) error {
	if s.config.AgentEnabled {
		return errors.New("agent health scheduler unavailable")
	}
	ids, err := s.ListEnabledEnvironmentIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if submitErr := s.submitHealthCheck(ctx, id); submitErr != nil {
			return submitErr
		}
	}
	return nil
}

func (s *EnvironmentService) submitHealthCheck(ctx context.Context, id string) error {
	parent, hasParent := jobcontext.Run(ctx)
	_, err := s.jobs.Scheduler().Submit(ctx, types.SchedulerRequest{
		JobID:            s.jobs.JobName(id),
		EnvironmentID:    LocalEnvironmentID,
		Trigger:          kit.Ternary(hasParent, parent.Trigger, "internal"),
		RequestedBy:      parent.RequestedBy,
		RequestedWithKey: parent.RequestedWithKey,
	})
	return err
}

func (s *EnvironmentService) runHealthCheck(ctx context.Context, envID string) (types.SchedulerOutcome, error) {
	localEnvironment, err := s.GetEnvironmentByID(ctx, envID)
	if err != nil {
		return types.SchedulerOutcome{}, err
	}
	if !localEnvironment.Enabled {
		return types.SchedulerOutcome{Status: types.RunStatusCanceled, Message: "Agent disabled"}, nil
	}
	wasOnline := localEnvironment.Status == string(EnvironmentStatusOnline)
	status, err := s.TestConnection(ctx, envID)
	switch {
	case err != nil:
		slog.WarnContext(ctx, "environment health check failed", "environmentId", envID, "status", status, "error", err)
		return types.SchedulerOutcome{Status: types.RunStatusRetrying}, err
	case status != "online":
		return types.SchedulerOutcome{Status: types.RunStatusRetrying, Message: "Agent is offline"}, errors.New("agent is offline")
	}

	if retireErr := s.retireDepartedSwarmAgents(ctx, localEnvironment); retireErr != nil {
		slog.WarnContext(ctx, "Failed to reconcile departed swarm agents", "environmentId", envID, "error", retireErr)
	}
	var syncErrors []error
	syncCtx, cancel := context.WithTimeout(ctx, environmentHealthCheckTimeout)
	defer cancel()
	if envID != LocalEnvironmentID {
		// An agent that just came back may have restarted with different state, so resend everything.
		// A new tunnel session catches a restart that finished between two health checks.
		if reconnected := s.tunnels.MarkSessionSynced(envID); !wasOnline || reconnected {
			s.ForgetSyncState(envID)
		}
		for _, resource := range s.resourceSyncs() {
			if syncErr := resource.sync(syncCtx, envID); syncErr != nil {
				slog.WarnContext(syncCtx, "failed to sync resources during health check", "kind", resource.kind, "environmentId", envID, "error", syncErr)
				syncErrors = append(syncErrors, syncErr)
			}
		}
	}
	// Local syncs too, so secret provider values missed at startup are retried.
	if syncErr := s.variableSyncer.SyncEnvironment(syncCtx, envID); syncErr != nil {
		slog.WarnContext(syncCtx, "failed to sync global variables during health check", "environmentId", envID, "error", syncErr)
		syncErrors = append(syncErrors, syncErr)
	}
	if joinErr := errors.Join(syncErrors...); joinErr != nil {
		return types.SchedulerOutcome{Status: types.RunStatusPartial}, joinErr
	}
	return types.SchedulerOutcome{Status: types.RunStatusSucceeded}, nil
}

func (s *EnvironmentService) TestConnection(ctx context.Context, id string) (string, error) {
	if id == LocalEnvironmentID && !s.config.LocalDockerEnabled {
		return string(EnvironmentStatusOffline), common.ErrLocalDockerDisabled
	}
	envRecord, err := s.GetEnvironmentByID(ctx, id)
	if err != nil {
		return "error", err
	}

	status, err := s.health.Probe(ctx, id,
		func(probeCtx context.Context) (int, error) {
			resp, executeErr := s.ExecuteRemoteRequest(probeCtx, envRecord.ID, http.MethodHead, "/api/agents/0/system/health", nil)
			if executeErr != nil {
				return 0, executeErr
			}
			return resp.StatusCode, nil
		})
	if updateErr := s.updateEnvironmentStatus(ctx, id, status); updateErr != nil {
		slog.WarnContext(ctx, "Failed to persist environment status", "environmentId", id, "status", status, "error", updateErr)
	}
	return status, err
}

func (s *EnvironmentService) RestartTunnel(ctx context.Context, id string, userID, username *string) (types.EnvironmentTunnelRestart, error) {
	if id == LocalEnvironmentID {
		return types.EnvironmentTunnelRestart{}, ErrLocalEnvironmentTunnel
	}
	envRecord, err := s.GetEnvironmentByID(ctx, id)
	if err != nil {
		return types.EnvironmentTunnelRestart{}, err
	}
	tunnel, ok := s.tunnels.Active(id).Get()
	if !ok {
		return types.EnvironmentTunnelRestart{}, ErrAgentTunnelNotConnected
	}
	if closeErr := tunnel.CloseWithReason("restarted by user"); closeErr != nil {
		slog.WarnContext(ctx, "Failed to close agent tunnel", "environmentId", id, "error", closeErr)
	}

	s.createEnvironmentEvent(ctx, id, envRecord.Name, eventInternal.EventTypeEnvironmentTunnelRestarted,
		"Agent Tunnel Restarted", fmt.Sprintf("Tunnel of agent '%s' was restarted", envRecord.Name), eventInternal.EventSeverityInfo, userID, username)

	replacement, reconnected := s.tunnels.WaitForActive(ctx, id, agent.WaitForActiveOptions{Timeout: tunnelReconnectTimeout}).Get()
	return types.EnvironmentTunnelRestart{
		SessionID:   replacement.MetadataSnapshot().SessionID,
		Reconnected: reconnected,
	}, nil
}

func (s *EnvironmentService) updateEnvironmentStatus(ctx context.Context, id, status string) error {
	now := time.Now()
	updates := map[string]any{
		"status":     status,
		"updated_at": &now,
	}
	if status == string(EnvironmentStatusOnline) {
		updates["last_seen"] = &now
	}
	result := s.db.WithContext(ctx).Model(&Environment{}).
		Where("id = ?", id).
		Where("status <> ?", string(EnvironmentStatusPending)).
		Updates(updates)
	if result.Error != nil {
		return fmt.Errorf("failed to update environment status: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		slog.DebugContext(ctx, "skipping status update for pending environment", "environmentId", id)
		return nil
	}
	s.NotifyRuntimeStateChanged()
	return nil
}

func (s *EnvironmentService) UpdateEnvironmentHeartbeat(ctx context.Context, id string) error {
	now := time.Now()

	result := s.db.WithContext(ctx).Exec(`
		UPDATE environments
		SET last_seen = ?, status = ?, updated_at = ?
		WHERE id = ?
		AND status <> ?
		AND (status != ? OR last_seen IS NULL OR last_seen < ?)
	`, new(now), string(EnvironmentStatusOnline), new(now), id, string(EnvironmentStatusPending), string(EnvironmentStatusOnline), now.Add(-30*time.Second))

	if result.Error != nil {
		return fmt.Errorf("failed to update environment heartbeat: %w", result.Error)
	}

	if result.RowsAffected > 0 {
		s.NotifyRuntimeStateChanged()
		return nil
	}

	// No row changed: the heartbeat was throttled or the environment does not exist.
	_, err := s.GetEnvironmentByIDCached(ctx, id)
	return err
}

func (s *EnvironmentService) UpdateEnvironmentConnectionState(ctx context.Context, id string, status EnvironmentStatus) error {
	now := time.Now()

	updates := map[string]any{
		"status":     string(status),
		"updated_at": &now,
	}
	if status == EnvironmentStatusOnline {
		// A new tunnel can replace a restarted agent between health checks.
		s.variableSyncer.ForgetSyncState(id)
		updates["last_seen"] = &now
		// Remember the transport so the UI can show it after the tunnel drops.
		if state, ok := s.tunnels.RuntimeState(id).Get(); ok && state.Transport != "" {
			updates["last_agent_transport"] = state.Transport
		}
	}

	query := s.db.WithContext(ctx).Model(&Environment{}).Where("id = ?", id)
	if status != EnvironmentStatusOnline {
		query = query.Where("status <> ?", string(EnvironmentStatusPending))
	}
	if err := query.Updates(updates).Error; err != nil {
		return fmt.Errorf("failed to update environment connection state: %w", err)
	}

	if status == EnvironmentStatusOnline {
		// A restarted agent lost its in-memory secrets, and the health check may still be backing off from the outage.
		if s.tunnels.Readiness(id).State == agent.ReadinessReady {
			syncCtx := context.WithoutCancel(ctx)
			go func() {
				if err := s.variableSyncer.SyncEnvironment(syncCtx, id); err != nil {
					slog.WarnContext(syncCtx, "Failed to sync global variables to reconnected agent", "environmentId", id, "error", err)
				}
			}()
		}
		if err := s.submitHealthCheck(ctx, id); err != nil {
			slog.WarnContext(ctx, "Agent variable sync deferred to next health check", "environmentId", id, "error", err)
		}
	}
	s.NotifyRuntimeStateChanged()

	return nil
}

func agentHostInfo(runtimeState *agent.TunnelRuntimeState) *types.AgentHostInfo {
	host := kit.FromPtr(runtimeState).Host
	if host == nil {
		return nil
	}
	return &types.AgentHostInfo{
		Hostname:      host.Hostname,
		OS:            host.OS,
		KernelVersion: host.KernelVersion,
		Architecture:  host.Architecture,
		DockerVersion: host.DockerVersion,
		AgentVersion:  host.AgentVersion,
		PublicIP:      runtimeState.RemoteAddr,
		MemoryBytes:   host.MemoryBytes,
		CPUs:          host.CPUs,
	}
}

func agentTunnelStats(runtimeState *agent.TunnelRuntimeState, history kit.Option[agent.TunnelHistory]) *types.AgentTunnelStats {
	record, hasHistory := history.Get()
	if runtimeState == nil && !hasHistory {
		return nil
	}
	return &types.AgentTunnelStats{ //exhaustruct:enforce
		DedicatedListenerPort: kit.FromPtr(runtimeState).DedicatedListenerPort,
		RoundTripMinMs: kit.Ternary(kit.FromPtr(runtimeState).RTTMin != nil,
			new(float64(kit.FromPtr(kit.FromPtr(runtimeState).RTTMin).Microseconds())/1000), nil),
		RoundTripAvgMs: kit.Ternary(kit.FromPtr(runtimeState).RTTAvg != nil,
			new(float64(kit.FromPtr(kit.FromPtr(runtimeState).RTTAvg).Microseconds())/1000), nil),
		RoundTripMaxMs: kit.Ternary(kit.FromPtr(runtimeState).RTTMax != nil,
			new(float64(kit.FromPtr(kit.FromPtr(runtimeState).RTTMax).Microseconds())/1000), nil),
		LastDisconnectAt:     kit.Ternary(record.LastDisconnectAt.IsZero(), nil, new(record.LastDisconnectAt)),
		LastDisconnectReason: record.LastDisconnectReason,
		BytesIn:              kit.FromPtr(runtimeState).BytesIn,
		BytesOut:             kit.FromPtr(runtimeState).BytesOut,
		StreamsOpened:        kit.FromPtr(runtimeState).StreamsOpened,
		Sessions:             record.Sessions,
	}
}

func (s *EnvironmentService) ReconcileAgentStatusesOnStartup(ctx context.Context) error {
	var awaitingEnrollment []string
	if err := s.db.WithContext(ctx).Model(&Environment{}).
		Where("id <> ?", LocalEnvironmentID).
		Where("status = ?", string(EnvironmentStatusPending)).
		Where("access_token IS NULL OR access_token = ?", "").
		Order("name").
		Pluck("name", &awaitingEnrollment).Error; err != nil {
		return fmt.Errorf("failed to list environments awaiting enrollment: %w", err)
	}
	if len(awaitingEnrollment) > 0 {
		slog.WarnContext(ctx, "Environments need re-enrollment as agents; regenerate their API key and redeploy the agent with ARCANE_AGENT=true",
			"count", len(awaitingEnrollment), "environments", awaitingEnrollment)
	}

	var online []string
	if err := s.db.WithContext(ctx).Model(&Environment{}).
		Where("id <> ?", LocalEnvironmentID).
		Where("enabled = ?", true).
		Where("status = ?", string(EnvironmentStatusOnline)).
		Pluck("id", &online).Error; err != nil {
		return fmt.Errorf("failed to list environments online before startup: %w", err)
	}
	s.tunnels.GrantLeases(online)

	result := s.db.WithContext(ctx).Model(&Environment{}).
		Where("id <> ?", LocalEnvironmentID).
		Where("status <> ?", string(EnvironmentStatusPending)).
		Where("status <> ?", string(EnvironmentStatusOffline)).
		Updates(map[string]any{
			"status":     string(EnvironmentStatusOffline),
			"updated_at": new(time.Now()),
		})
	if result.Error != nil {
		return fmt.Errorf("failed to reconcile agent environment statuses: %w", result.Error)
	}

	if result.RowsAffected > 0 {
		slog.InfoContext(ctx, "Reconciled stale agent environment statuses on startup", "count", result.RowsAffected)
	}

	return nil
}

func (s *EnvironmentService) QueueRemoteSync(ctx context.Context, kind string, syncEnvironment func(context.Context, string) error) {
	s.remoteSyncs.mu.Lock()
	defer s.remoteSyncs.mu.Unlock()
	if s.remoteSyncs.running[kind] {
		s.remoteSyncs.pending[kind] = true
		return
	}
	s.remoteSyncs.running[kind] = true

	go func(runCtx context.Context) {
		for {
			if err := s.SyncToRemoteEnvironments(runCtx, kind, syncEnvironment); err != nil {
				slog.WarnContext(runCtx, "Failed to fan out sync to remote environments", "kind", kind, "error", err)
			}
			s.remoteSyncs.mu.Lock()
			if !s.remoteSyncs.pending[kind] || runCtx.Err() != nil {
				delete(s.remoteSyncs.running, kind)
				delete(s.remoteSyncs.pending, kind)
				s.remoteSyncs.mu.Unlock()
				return
			}
			delete(s.remoteSyncs.pending, kind)
			s.remoteSyncs.mu.Unlock()
		}
	}(s.jobs.Context())
}

func (s *EnvironmentService) SyncToRemoteEnvironments(ctx context.Context, kind string, syncEnvironment func(context.Context, string) error) error {
	envs, err := s.ListRemoteEnvironments(ctx)
	if err != nil {
		return fmt.Errorf("failed to list remote environments for %s sync: %w", kind, err)
	}

	var failedCount atomic.Int32
	var wg sync.WaitGroup
	for _, env := range envs {
		if strings.TrimSpace(kit.FromPtr(env.AccessToken)) == "" {
			slog.DebugContext(ctx, "Skipping sync for environment without access token", "kind", kind, "environmentId", env.ID, "environmentName", env.Name)
			continue
		}
		wg.Go(func() {
			syncCtx, cancel := context.WithTimeout(ctx, remoteSyncTimeout)
			defer cancel()
			if syncErr := syncEnvironment(syncCtx, env.ID); syncErr != nil {
				failedCount.Add(1)
				slog.WarnContext(syncCtx, "Failed to sync to remote environment", "kind", kind, "environmentId", env.ID, "environmentName", env.Name, "error", syncErr)
			}
		})
	}
	wg.Wait()

	if failed := failedCount.Load(); failed > 0 {
		return fmt.Errorf("failed to sync %s to %d remote agent(s)", kind, failed)
	}
	return nil
}

func (s *EnvironmentService) checkRemoteReferences(ctx context.Context, resource string, inUse func(Environment) (bool, error)) error {
	envs, err := s.ListRemoteEnvironments(ctx)
	if err != nil {
		return fmt.Errorf("failed to list remote environments for %s reference check: %w", resource, err)
	}
	errs := make([]error, len(envs))
	var group errgroup.Group
	group.SetLimit(httpx.EnvironmentConcurrency)
	for i, env := range envs {
		// Environments without an access token never receive synced manager resources.
		if strings.TrimSpace(kit.FromPtr(env.AccessToken)) == "" {
			continue
		}
		group.Go(func() error {
			defer concurrency.RecoverToError(&errs[i], "environment reference check worker", "environmentId", env.ID)
			used, checkErr := inUse(env)
			if checkErr != nil {
				errs[i] = common.Classify(common.ErrConflict, fmt.Errorf("cannot verify %s references on agent %s; restore connectivity before deleting: %w", resource, env.Name, checkErr))
			} else if used {
				errs[i] = common.Classify(common.ErrConflict, fmt.Errorf("still referenced by environment %s", env.Name))
			}
			return nil
		})
	}
	_ = group.Wait()
	return cmp.Or(errs...)
}

func (s *EnvironmentService) CheckRemoteDestinationReferences(ctx context.Context, destinationID string) error {
	path := "/api/backups/s3/" + url.PathEscape(destinationID) + "/usage"
	return s.checkRemoteReferences(ctx, "remote destination", func(env Environment) (bool, error) {
		var result types.RemoteDestinationUsage
		if err := s.ProxyJSONRequestForEnvironment(ctx, env, http.MethodGet, path, nil, &result); err != nil {
			return false, err
		}
		return result.InUse, nil
	})
}

func (s *EnvironmentService) CheckGitRepositoryReferences(ctx context.Context, repositoryID string) error {
	path := "/api/agents/0/gitops/syncs?limit=1&repositoryId=" + url.QueryEscape(repositoryID)
	return s.checkRemoteReferences(ctx, "git repository", func(env Environment) (bool, error) {
		var result types.Paginated[types.GitOpsSync]
		if err := s.ProxyJSONRequestForEnvironment(ctx, env, http.MethodGet, path, nil, &result); err != nil {
			return false, err
		}
		return result.Pagination.TotalItems > 0 || len(result.Data) > 0, nil
	})
}

func (s *EnvironmentService) ForgetRemoteDestinationReferences(ctx context.Context, destinationID string) error {
	envs, err := s.ListRemoteEnvironments(ctx)
	if err != nil {
		return fmt.Errorf("failed to list remote environments for remote destination removal: %w", err)
	}
	errs := make([]error, len(envs))
	var group errgroup.Group
	group.SetLimit(httpx.EnvironmentConcurrency)
	for i, env := range envs {
		// Environments without an access token never receive destination syncs.
		if strings.TrimSpace(kit.FromPtr(env.AccessToken)) == "" {
			continue
		}
		group.Go(func() error {
			defer concurrency.RecoverToError(&errs[i], "remote destination removal worker", "environmentId", env.ID)
			proxyErr := s.ProxyJSONRequestForEnvironment(ctx, env, http.MethodDelete, "/api/backups/s3/"+url.PathEscape(destinationID)+"?localOnly=true", nil, nil)
			// An environment that never received the destination has nothing to forget.
			if statusErr, ok := errors.AsType[*agent.StatusError](proxyErr); ok && statusErr.StatusCode == http.StatusNotFound {
				return nil
			}
			if proxyErr != nil {
				errs[i] = fmt.Errorf("cannot remove remote destination records on environment %s: %w", env.Name, proxyErr)
			}
			return nil
		})
	}
	_ = group.Wait()
	return cmp.Or(errs...)
}

func (s *EnvironmentService) GenerateAgentDeploymentSnippets(ctx context.Context, p AgentDeploymentSnippetsParams) (*DeploymentSnippets, error) {
	managerURL := strings.TrimRight(p.ManagerURL, "/")
	params := snippets.AgentParams{
		ManagerURL: managerURL,
		Token:      p.Token,
	}
	dockerRun, dockerCompose := snippets.Agent(params)
	installCommand := snippets.Install(params)
	generatedAssets, mtlsDockerRun, mtlsDockerCompose := s.snippets.GenerateMTLS(ctx,
		p.MTLS,
		p.EnvironmentID,
		func() string {
			env, getErr := s.GetEnvironmentByID(ctx, p.EnvironmentID)
			if getErr != nil {
				return ""
			}
			return env.Name
		}(),
		managerURL,
		p.Token,
	)
	if generatedAssets == nil {
		return &DeploymentSnippets{
			DockerRun:      dockerRun,
			DockerCompose:  dockerCompose,
			InstallCommand: installCommand,
		}, nil
	}

	files := make([]types.DeploymentSnippetFile, 0, len(generatedAssets.Files))
	for _, file := range generatedAssets.Files {
		files = append(files, types.DeploymentSnippetFile{
			Name:          file.Name,
			Content:       file.Content,
			ContainerPath: file.ContainerPath,
			Permissions:   file.Permissions,
		})
	}
	return &DeploymentSnippets{
		DockerRun:      dockerRun,
		DockerCompose:  dockerCompose,
		InstallCommand: installCommand,
		MTLS: &types.DeploymentSnippetMTLS{
			DockerRun:      mtlsDockerRun,
			DockerCompose:  mtlsDockerCompose,
			InstallCommand: installCommand + " --mtls",
			Files:          files,
			HostDirHint:    strings.TrimSpace(generatedAssets.HostDirHint),
		},
	}, nil
}

// RecordSwarmRole updates the pairing only after an authorized Swarm lifecycle action.
func (s *EnvironmentService) RecordSwarmRole(ctx context.Context, env *Environment, managerNodeID string) error {
	if managerNodeID != "" && managerNodeID != kit.FromPtr(env.PairedSwarmManagerID) {
		permissions, ok := middleware.PermissionsFromContext(ctx)
		if !ok || !permissions.Allows(authz.PermEnvironmentsPair, env.ID) {
			managerNodeID = ""
		}
	}
	if managerNodeID == kit.FromPtr(env.PairedSwarmManagerID) {
		return nil
	}
	// A concurrent re-pair must not inherit the previous agent's manager role.
	result := s.db.WithContext(ctx).Model(&Environment{}).
		Where("id = ? AND api_key_id = ? AND enabled = ?", env.ID, env.ApiKeyID, true).
		Update("paired_swarm_manager_id", kit.Ternary(managerNodeID != "", new(managerNodeID), nil))
	if result.Error != nil {
		return fmt.Errorf("save swarm manager identity: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return common.Classify(common.ErrConflict, errors.New("environment changed during swarm action"))
	}
	s.invalidateEnvironmentCache(env.ID)
	updated, err := s.GetEnvironmentByID(ctx, env.ID)
	if err != nil {
		return err
	}
	s.remoteEnvs.put(*updated)
	return nil
}

func (s *EnvironmentService) retireDepartedSwarmAgents(ctx context.Context, parent *Environment) error {
	parentID := parent.ID
	if parentID != LocalEnvironmentID && kit.FromPtr(parent.PairedSwarmManagerID) == "" {
		return nil
	}
	var candidates []Environment
	query := s.db.WithContext(ctx).Model(&Environment{}).
		Where("parent_environment_id = ? AND swarm_manager_node_id IS NOT NULL AND swarm_node_id IS NOT NULL", parentID).
		Where("enabled = ? AND hidden = ? AND status = ?", true, false, EnvironmentStatusOffline)
	if parentID != LocalEnvironmentID {
		query = query.Where("swarm_manager_node_id = ?", parent.PairedSwarmManagerID)
	}
	if err := query.Session(&gorm.Session{}).Find(&candidates).Error; err != nil || len(candidates) == 0 {
		return err
	}

	members := make(map[string]bool)
	if parentID == LocalEnvironmentID {
		nodes, err := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.NodeListResult, error) {
			return cli.NodeList(ctx, mobyClient.NodeListOptions{})
		})
		if err != nil {
			return fmt.Errorf("list swarm members: %w", err)
		}
		for _, node := range nodes.Items {
			members[node.ID] = true
		}
	} else {
		var nodes types.Paginated[types.SwarmNode]
		if err := s.ProxyJSONRequest(ctx, parentID, http.MethodGet, "/api/agents/0/swarm/nodes?limit=-1", nil, &nodes); err != nil {
			return fmt.Errorf("list remote swarm members: %w", err)
		}
		if !nodes.Success || nodes.Pagination.HasNextPage || nodes.Pagination.TotalItems != int64(len(nodes.Data)) || nodes.Pagination.GrandTotalItems > int64(len(nodes.Data)) {
			return errors.New("incomplete swarm node list")
		}
		for _, node := range nodes.Data {
			members[node.ID] = true
		}
	}

	// Require the original manager in the same snapshot. A drain or disconnect is not a departure.
	for _, env := range candidates {
		if !members[kit.FromPtr(env.SwarmManagerNodeID)] || members[kit.FromPtr(env.SwarmNodeID)] || s.tunnels.Active(env.ID).IsPresent() {
			continue
		}
		updates := map[string]any{"enabled": false, "hidden": true, "parent_environment_id": nil, "swarm_node_id": nil, "swarm_manager_node_id": nil, "updated_at": time.Now()}
		result := query.Session(&gorm.Session{}).Where("id = ? AND swarm_node_id = ? AND swarm_manager_node_id = ?", env.ID, env.SwarmNodeID, env.SwarmManagerNodeID).Updates(updates)
		if result.Error != nil {
			return fmt.Errorf("retire departed swarm agent: %w", result.Error)
		}
		if result.RowsAffected > 0 {
			if _, err := s.afterEnvironmentUpdate(ctx, env.ID, updates, new(types.SystemUser.ID), new(types.SystemUser.Username)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *EnvironmentService) ListSwarmNodeAgentEnvironments(ctx context.Context, parentEnvironmentID string) ([]Environment, error) {
	var envs []Environment
	if err := s.db.WithContext(ctx).
		Model(&Environment{}).
		Where("parent_environment_id = ?", parentEnvironmentID).
		Find(&envs).Error; err != nil {
		return nil, fmt.Errorf("failed to list swarm node agent environments: %w", err)
	}
	return envs, nil
}

func (s *EnvironmentService) ListSwarmNodeCandidateEnvironments(ctx context.Context) ([]Environment, error) {
	var envs []Environment
	if err := s.db.WithContext(ctx).
		Model(&Environment{}).
		Where("hidden = ?", false).
		Where("enabled = ?", true).
		Where("id <> ?", LocalEnvironmentID).
		Order("name ASC").
		Find(&envs).Error; err != nil {
		return nil, fmt.Errorf("failed to list swarm node candidate environments: %w", err)
	}
	return envs, nil
}

func (s *EnvironmentService) CountSwarmNodeEnvironments(ctx context.Context, nodeID string) (int64, error) {
	var count int64
	if err := s.db.WithContext(ctx).Model(&Environment{}).Where("swarm_node_id = ?", nodeID).Count(&count).Error; err != nil {
		return 0, fmt.Errorf("failed to count swarm node environments: %w", err)
	}
	return count, nil
}

func (s *EnvironmentService) BindSwarmNodeEnvironment(
	ctx context.Context,
	parentEnvironmentID, nodeID, environmentID string,
	rebind bool,
) (*Environment, error) {
	var envRecord Environment
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ?", environmentID).First(&envRecord).Error; err != nil {
			return fmt.Errorf("failed to load environment for swarm node binding: %w", err)
		}
		if err := s.swarm.AuthorizeBinding(types.SwarmBindingCandidate{
			Hidden:              envRecord.Hidden,
			Enabled:             envRecord.Enabled,
			ParentEnvironmentID: envRecord.ParentEnvironmentID,
			SwarmNodeID:         envRecord.SwarmNodeID,
		}, parentEnvironmentID, nodeID, rebind, func() (int64, error) {
			var existingVisibleBindings int64
			err := tx.Model(&Environment{}).
				Where("hidden = ? AND parent_environment_id = ? AND swarm_node_id = ? AND id <> ?", false, parentEnvironmentID, nodeID, environmentID).
				Count(&existingVisibleBindings).Error
			return existingVisibleBindings, err
		}); err != nil {
			return err
		}
		if rebind {
			if err := tx.Model(&Environment{}).
				Where("hidden = ? AND parent_environment_id = ? AND swarm_node_id = ? AND id <> ?", false, parentEnvironmentID, nodeID, environmentID).
				Updates(map[string]any{"parent_environment_id": nil, "swarm_node_id": nil, "swarm_manager_node_id": nil, "updated_at": new(time.Now())}).Error; err != nil {
				return fmt.Errorf("failed to clear previous swarm node binding: %w", err)
			}
		}

		if err := tx.Model(&Environment{}).Where("id = ?", environmentID).Updates(map[string]any{
			"parent_environment_id": parentEnvironmentID,
			"swarm_node_id":         nodeID,
			"swarm_manager_node_id": nil,
			"updated_at":            new(time.Now()),
		}).Error; err != nil {
			return fmt.Errorf("failed to bind environment to swarm node: %w", err)
		}

		return tx.Where("id = ?", environmentID).First(&envRecord).Error
	})
	if err != nil {
		return nil, err
	}

	s.remoteEnvs.put(envRecord)
	// A rebind also clears the binding on other environments, whose IDs are unknown.
	if rebind {
		for i := range s.environmentGens {
			s.environmentGens[i].Add(1)
		}
		s.environmentCache.Purge()
	} else {
		s.invalidateEnvironmentCache(envRecord.ID)
	}
	s.NotifyRuntimeStateChanged()
	return &envRecord, nil
}

func (s *EnvironmentService) DetachSwarmNodeEnvironment(ctx context.Context, parentEnvironmentID, nodeID string) error {
	now := time.Now()
	if err := s.db.WithContext(ctx).Model(&Environment{}).
		Where("hidden = ? AND parent_environment_id = ? AND swarm_node_id = ?", false, parentEnvironmentID, nodeID).
		Updates(map[string]any{"parent_environment_id": nil, "swarm_node_id": nil, "swarm_manager_node_id": nil, "updated_at": &now}).Error; err != nil {
		return fmt.Errorf("failed to detach swarm node environment: %w", err)
	}
	// The detached environment's ID is unknown, so invalidate every stripe.
	for i := range s.environmentGens {
		s.environmentGens[i].Add(1)
	}
	s.environmentCache.Purge()
	s.NotifyRuntimeStateChanged()

	return nil
}

func (s *EnvironmentService) DeleteSwarmNodeAgentDeployment(ctx context.Context, parentEnvironmentID, nodeID string, userID, username *string) error {
	var envRecord Environment
	if err := s.db.WithContext(ctx).
		Where("hidden = ? AND parent_environment_id = ? AND swarm_node_id = ?", true, parentEnvironmentID, nodeID).
		First(&envRecord).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return fmt.Errorf("failed to load swarm node agent deployment: %w", err)
	}

	return s.DeleteEnvironment(ctx, envRecord.ID, userID, username)
}

func (s *EnvironmentService) EnsureSwarmNodeAgentEnvironment(ctx context.Context, params SwarmNodeAgentEnvironmentParams) (*Environment, error) {
	agentName, agentURL, err := s.swarm.AgentIdentity(params.ParentEnvironmentID, params.NodeID, params.Hostname)
	if err != nil {
		return nil, err
	}

	var env Environment
	err = s.db.WithContext(ctx).
		Where("parent_environment_id = ?", params.ParentEnvironmentID).
		Where("swarm_node_id = ?", params.NodeID).
		Order("hidden ASC").
		First(&env).Error
	if err == nil {
		return &env, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to load swarm node agent environment: %w", err)
	}

	created, err := s.CreateEnvironment(ctx, &Environment{
		Name:                  agentName,
		ApiUrl:                agentURL,
		Status:                string(EnvironmentStatusPending),
		Enabled:               true,
		ParentEnvironmentID:   new(params.ParentEnvironmentID),
		SwarmNodeID:           new(params.NodeID),
		SwarmManagerNodeID:    params.SwarmManagerNodeID,
		EnrollmentRequestHash: params.EnrollmentRequestHash,
	}, new(params.UserID), new(params.Username))
	if err != nil {
		return nil, fmt.Errorf("failed to create swarm node agent environment: %w", err)
	}
	return created, nil
}

func (s *EnvironmentService) EnrollAgentEnvironment(ctx context.Context, p EnrollAgentEnvironmentParams) (*types.AgentEnrollResponse, error) {
	env, err := s.CreateEnvironment(ctx, &Environment{
		Name:                  cmp.Or(strings.TrimSpace(p.Hostname), "Agent"),
		Status:                string(EnvironmentStatusPending),
		Enabled:               true,
		EnrollmentRequestHash: p.EnrollmentRequestHash,
	}, new(types.SystemUser.ID), new(types.SystemUser.Username))
	if err != nil {
		return nil, fmt.Errorf("failed to create enrolled agent environment: %w", err)
	}

	apiKey, err := s.RegenerateEnvironmentApiKey(ctx, env, AgentKeyParams{
		EnrollmentRequestHash: p.EnrollmentRequestHash,
		UserID:                types.SystemUser.ID,
		Username:              types.SystemUser.Username,
	})
	if err != nil {
		if deleteErr := s.DeleteEnvironment(ctx, env.ID, new(types.SystemUser.ID), new(types.SystemUser.Username)); deleteErr != nil {
			slog.ErrorContext(ctx, "Failed to remove enrolled agent environment without an API key", "environmentId", env.ID, "error", deleteErr)
		}
		return nil, err
	}

	return &types.AgentEnrollResponse{
		EnvironmentID: env.ID,
		Token:         apiKey,
	}, nil
}

func (s *EnvironmentService) FindEnrollmentRequestEnvironment(ctx context.Context, requestHash string) (kit.Option[Environment], error) {
	var env Environment
	err := s.db.WithContext(ctx).Where("enrollment_request_hash = ?", requestHash).First(&env).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return kit.None[Environment](), nil
	case err != nil:
		return kit.None[Environment](), fmt.Errorf("failed to find the environment of an enrollment request: %w", err)
	}
	return kit.Some(env), nil
}

func (s *EnvironmentService) ClearEnrollmentRequestHash(ctx context.Context, envID string) error {
	if err := s.db.WithContext(ctx).Model(&Environment{}).Where("id = ?", envID).Update("enrollment_request_hash", nil).Error; err != nil {
		return fmt.Errorf("failed to clear the enrollment request of an environment: %w", err)
	}
	s.invalidateEnvironmentCache(envID)
	return nil
}

func (s *EnvironmentService) ListEnrollmentTokens(ctx context.Context) ([]types.EnrollmentToken, error) {
	return s.enrollment.List(ctx)
}

func (s *EnvironmentService) CreateEnrollmentToken(ctx context.Context, p CreateEnrollmentTokenParams) (*types.EnrollmentTokenCreated, error) {
	created, err := s.enrollment.Create(ctx, enrollment.CreateParams{
		MaxUses:    p.Request.MaxUses,
		Name:       p.Request.Name,
		ManagerURL: cmp.Or(s.config.AgentURL, s.config.AppUrl),
	})
	if err != nil {
		return nil, err
	}
	if _, eventErr := s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:         eventInternal.EventTypeEnrollmentTokenCreate,
		Severity:     eventInternal.EventSeveritySuccess,
		Title:        "Enrollment token created",
		Description:  fmt.Sprintf("Created enrollment token '%s'", created.Name),
		ResourceType: new("enrollment_token"),
		ResourceID:   new(created.ID),
		ResourceName: new(created.Name),
		UserID:       new(p.Actor.ID),
		Username:     new(p.Actor.Username),
	}); eventErr != nil {
		slog.WarnContext(ctx, "Failed to record enrollment token event", "tokenId", created.ID, "error", eventErr)
	}
	return &created, nil
}

func (s *EnvironmentService) DeleteEnrollmentToken(ctx context.Context, id string, actor types.Actor) error {
	deleted, err := s.enrollment.Delete(ctx, id)
	if err != nil {
		return err
	}
	if _, eventErr := s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeEnrollmentTokenDelete,
		Severity:      eventInternal.EventSeverityWarning,
		Title:         "Enrollment token revoked",
		Description:   fmt.Sprintf("Revoked enrollment token '%s'", deleted.Name),
		ResourceType:  new("enrollment_token"),
		ResourceID:    new(deleted.ID),
		ResourceName:  new(deleted.Name),
		UserID:        new(actor.ID),
		Username:      new(actor.Username),
		EnvironmentID: deleted.EnvironmentID,
	}); eventErr != nil {
		slog.WarnContext(ctx, "Failed to record enrollment token event", "tokenId", deleted.ID, "error", eventErr)
	}
	return nil
}

func (s *EnvironmentService) RevealEnrollmentToken(ctx context.Context, p RevealEnrollmentTokenParams) (*types.EnrollmentTokenSecret, error) {
	token, secret, err := s.enrollment.Reveal(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	if token.EnvironmentID != nil && !p.Permissions.Allows(authz.PermEnvironmentsPair, *token.EnvironmentID) {
		return nil, ErrEnrollmentTokenRevealForbidden
	}
	if _, eventErr := s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventTypeEnrollmentTokenReveal,
		Severity:      eventInternal.EventSeverityInfo,
		Title:         "Enrollment token revealed",
		Description:   fmt.Sprintf("Revealed enrollment token '%s'", token.Name),
		ResourceType:  new("enrollment_token"),
		ResourceID:    new(token.ID),
		ResourceName:  new(token.Name),
		UserID:        new(p.Actor.ID),
		Username:      new(p.Actor.Username),
		EnvironmentID: token.EnvironmentID,
	}); eventErr != nil {
		slog.WarnContext(ctx, "Failed to record enrollment token event", "tokenId", token.ID, "error", eventErr)
	}
	return &types.EnrollmentTokenSecret{Token: secret}, nil
}

func (s *EnvironmentService) MintDeploymentSnippets(ctx context.Context, envID string, agentMTLS *agent.MTLS) (*DeploymentSnippets, error) {
	if envID == LocalEnvironmentID {
		return nil, ErrLocalEnvironmentTunnel
	}
	env, err := s.GetEnvironmentByID(ctx, envID)
	if err != nil {
		return nil, err
	}

	created, err := s.enrollment.Create(ctx, enrollment.CreateParams{
		EnvironmentID: &env.ID,
		MaxUses:       new(1),
		Name:          env.Name,
		ManagerURL:    cmp.Or(s.config.AgentURL, s.config.AppUrl),
	})
	if err != nil {
		return nil, err
	}

	generated, err := s.GenerateAgentDeploymentSnippets(ctx, AgentDeploymentSnippetsParams{
		EnvironmentID: env.ID,
		ManagerURL:    cmp.Or(s.config.AgentURL, agentMTLS.AppURL),
		Token:         created.Token,
		MTLS:          agentMTLS,
	})
	if err != nil {
		return nil, err
	}
	return &DeploymentSnippets{
		MTLS:            generated.MTLS,
		DockerRun:       generated.DockerRun,
		DockerCompose:   generated.DockerCompose,
		InstallCommand:  generated.InstallCommand,
		EnrollmentToken: created.Token,
	}, nil
}

func (s *EnvironmentService) ResolveEnrollmentToken(ctx context.Context, token string) (types.EnrollmentToken, error) {
	return s.enrollment.Resolve(ctx, token)
}

func (s *EnvironmentService) ConsumeEnrollmentToken(ctx context.Context, id string) error {
	return s.enrollment.Consume(ctx, id)
}

func (s *EnvironmentService) RefundEnrollmentToken(ctx context.Context, id string) error {
	return s.enrollment.Refund(ctx, id)
}
