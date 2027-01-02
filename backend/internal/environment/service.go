package environment

import (
	"cmp"
	"context"
	"crypto/subtle"
	"database/sql"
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
		environmentCache *cache.Cache[environmentCacheKey, database.Environment]
		accessTokens     *cache.Cache[string, string]
		accessTokenIndex *accessTokenIndex
		jobs             *entityjobs.Registry
		config           *config.Config

		invalidateUser  UserInvalidator
		health          *health.Service
		snippets        *snippets.Service
		swarm           *swarm.Service
		changes         concurrency.KeyedMutex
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
		ProxyJSONRequestForEnvironment(ctx context.Context, env database.Environment, method, path string, body []byte, out any) error
		SyncRegistriesToEnvironment(ctx context.Context, envID string) error
		SyncRemoteDestinationsToEnvironment(ctx context.Context, envID string) error
		SyncRepositoriesToEnvironment(ctx context.Context, envID string) error
		ForgetSyncState(envID string)
	}

	remoteTransport struct {
		*proxy.Service
	}

	UserInvalidator func(userID string)

	deletedEnvironment struct {
		syncIDs  []string
		userIDs  []string
		children []database.DetachChildEnvironmentsRow
	}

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
	errEnvironmentExists              = common.Classify(common.ErrConflict, errors.New("agent already exists"))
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

func (t remoteTransport) ProxyJSONRequestForEnvironment(ctx context.Context, env database.Environment, method, path string, body []byte, out any) error {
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
		remoteEnvs: &remoteEnvSnapshotCache{envs: make(map[string]database.Environment)},
		// Caches records by ID, including misses, for hot paths that read only CRUD-managed fields.
		environmentCache: &cache.Cache[environmentCacheKey, database.Environment]{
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
		health:   health.New(p.DockerService, p.Tunnels),
		snippets: snippets.New(p.EventService),
		swarm:    swarm.New(p.APIKeyService),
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

	envID, err := s.db.ResolveAgentToken(ctx, &token)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("failed to resolve agent environment by token: %w", err)
		}
		// Log agent environment counts so a miss can be diagnosed; only the token's
		// length and irreversible fingerprint are logged.
		if slog.Default().Enabled(ctx, slog.LevelDebug) {
			args := []any{
				"token_length", len(token),
				"token_fingerprint", agent.RedactedTokenFingerprint(token),
			}
			if counts, countErr := s.db.CountAgentTokens(ctx); countErr == nil {
				args = append(args, "agent_envs_total", counts.Agents, "agent_envs_with_access_token", counts.WithToken)
			}
			slog.DebugContext(ctx, "Agent token did not match any environment", args...)
		}
		return "", errors.New("invalid agent token")
	}

	s.agentTokens.sync(envID, token)
	return envID, nil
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

	now := time.Now().UTC()
	existing, err := s.db.GetEnvironment(ctx, LocalEnvironmentID)
	switch {
	case err == nil:
		name := existing.Name
		if name == legacyLocalEnvironmentName {
			name = hostName()
		}
		if existing.ApiURL == appUrl && existing.Name == name {
			return nil
		}
		if updateErr := s.db.UpdateLocalEnvironment(ctx, database.UpdateLocalEnvironmentParams{ //exhaustruct:enforce
			LegacyName: legacyLocalEnvironmentName,
			Name:       name,
			ApiURL:     appUrl,
			UpdatedAt:  &now,
		}); updateErr != nil {
			return fmt.Errorf("failed to update local environment: %w", updateErr)
		}
		s.invalidateEnvironmentCache(LocalEnvironmentID)
		slog.InfoContext(ctx, "updated local environment", "id", LocalEnvironmentID, "name", name, "apiUrl", appUrl)
		return nil
	case !errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("failed to check for local environment: %w", err)
	}

	_, err = s.db.CreateEnvironment(ctx, database.CreateEnvironmentParams{ //exhaustruct:enforce
		ID:                    LocalEnvironmentID,
		CreatedAt:             now,
		UpdatedAt:             &now,
		Name:                  hostName(),
		ApiURL:                appUrl,
		Status:                string(EnvironmentStatusOnline),
		Enabled:               true,
		Hidden:                false,
		LastSeen:              nil,
		LastAgentTransport:    nil,
		AccessToken:           nil,
		ApiKeyID:              nil,
		ParentEnvironmentID:   nil,
		SwarmNodeID:           nil,
		PairedSwarmManagerID:  nil,
		SwarmManagerNodeID:    nil,
		EnrollmentRequestHash: nil,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to create local environment: %w", err)
	}
	s.invalidateEnvironmentCache(LocalEnvironmentID)

	slog.InfoContext(ctx, "created local environment record", "id", LocalEnvironmentID)
	return nil
}

func (s *EnvironmentService) storeChange(id string, change func() (database.Environment, error)) (*database.Environment, error) {
	defer s.changes.Lock(id)()
	stored, err := change()
	if err != nil {
		return nil, err
	}
	s.accessTokenIndex.sync(id, kit.FromPtr(stored.AccessToken))
	s.remoteEnvs.put(stored)
	s.invalidateEnvironmentCache(id)
	s.NotifyRuntimeStateChanged()
	return &stored, nil
}

func (s *EnvironmentService) CreateEnvironment(ctx context.Context, env *database.Environment, userID, username *string) (*database.Environment, error) {
	id := uuid.New().String()
	now := time.Now().UTC()
	name := normalization.Text(env.Name, normalization.TextOptions{Trim: true, NFC: true})
	params := database.CreateEnvironmentParams{ //exhaustruct:enforce
		ID:        id,
		CreatedAt: now,
		UpdatedAt: &now,
		Name:      name,
		ApiURL:    cmp.Or(env.ApiURL, "agent://"+cmp.Or(strings.Trim(agentSlugPattern.ReplaceAllString(strings.ToLower(name), "-"), "-"), id)),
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

	created, err := s.storeChange(id, func() (database.Environment, error) {
		stored, createErr := s.db.CreateEnvironment(ctx, params)
		if errors.Is(createErr, sql.ErrNoRows) {
			stored, createErr = s.db.CreateEnvironment(ctx, params)
		}
		if errors.Is(createErr, sql.ErrNoRows) {
			return stored, errEnvironmentExists
		}
		if createErr == nil && stored.Enabled {
			s.registerHealthJob(ctx, id)
		}
		return stored, createErr
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create environment: %w", err)
	}

	s.createEnvironmentEvent(ctx, id, created.Name, eventInternal.EventTypeEnvironmentCreate,
		"Agent Created", fmt.Sprintf("Agent '%s' was created", created.Name), eventInternal.EventSeveritySuccess, userID, username)

	return created, nil
}

func (s *EnvironmentService) GetEnvironmentByID(ctx context.Context, id string) (*database.Environment, error) {
	envRecord, err := s.db.GetEnvironment(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrEnvironmentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get environment: %w", err)
	}
	return &envRecord, nil
}

func (s *EnvironmentService) UpdateEnvironment(ctx context.Context, update database.UpdateEnvironmentParams, userID, username *string) (*database.Environment, error) {
	id := update.ID
	name := update.Name
	if name != nil {
		name = new(normalization.Text(*name, normalization.TextOptions{Trim: true, NFC: true}))
	}
	var previousName string
	updated, err := s.storeChange(id, func() (database.Environment, error) {
		current, loadErr := s.GetEnvironmentByID(ctx, id)
		if loadErr != nil {
			return database.Environment{}, loadErr
		}
		previousName = current.Name
		stored, updateErr := s.db.UpdateEnvironment(ctx, database.UpdateEnvironmentParams{ //exhaustruct:enforce
			ID:        id,
			Name:      name,
			Enabled:   update.Enabled,
			Failover:  update.Failover,
			Status:    update.Status,
			UpdatedAt: new(time.Now().UTC()),
		})
		if errors.Is(updateErr, sql.ErrNoRows) {
			return stored, ErrEnvironmentNotFound
		}
		if updateErr != nil {
			return stored, fmt.Errorf("failed to update environment: %w", updateErr)
		}
		if !stored.Failover {
			if deleteErr := s.db.DeleteFailoverWorkloads(ctx, id); deleteErr != nil {
				return stored, fmt.Errorf("failed to delete the stored workloads: %w", deleteErr)
			}
		}
		switch {
		case update.Enabled == nil:
		case *update.Enabled:
			s.registerHealthJob(ctx, id)
		default:
			s.disconnectAgent(ctx, id)
		}
		return stored, nil
	})
	if err != nil {
		return nil, err
	}
	if id != LocalEnvironmentID {
		s.createEnvironmentEvent(ctx, id, updated.Name, eventInternal.EventTypeEnvironmentUpdate,
			"Agent Updated", fmt.Sprintf("Agent '%s' was updated", updated.Name), eventInternal.EventSeverityInfo, userID, username)
	}
	if updated.Enabled && previousName != updated.Name && !s.config.AgentEnabled {
		if syncErr := s.variableSyncer.SyncEnvironment(ctx, id); syncErr != nil {
			slog.WarnContext(ctx, "Failed to sync variables after environment rename", "environmentId", id, "error", syncErr)
		}
	}
	return updated, nil
}

func (s *EnvironmentService) disconnectAgent(ctx context.Context, id string) {
	s.invalidateEnvironmentCache(id)
	s.jobs.Unregister(ctx, id)
	s.agentTokens.sync(id, "")
	s.tunnels.Unregister(id)
}

func (s *EnvironmentService) DeleteEnvironment(ctx context.Context, id string, userID, username *string) error {
	defer s.changes.Lock(id)()
	env, err := s.GetEnvironmentByID(ctx, id)
	if err != nil {
		return err
	}

	s.jobs.Unregister(ctx, id)

	var deleted deletedEnvironment
	if transactionErr := s.db.InTx(ctx, func(tx *database.Queries) (deleteErr error) {
		deleted, deleteErr = s.deleteEnvironmentInTx(ctx, tx, id)
		return deleteErr
	}); transactionErr != nil {
		if env.Enabled && !errors.Is(transactionErr, ErrEnvironmentNotFound) {
			s.registerHealthJob(ctx, env.ID)
		}
		return transactionErr
	}

	// The deleted GitOps syncs' jobs live in the gitops registry, so remove them by name.
	for _, syncID := range deleted.syncIDs {
		s.jobs.Scheduler().RemoveJob(s.jobs.Context(), entityjobs.GitOpsSyncJobPrefix+syncID)
	}

	for _, affectedUserID := range deleted.userIDs {
		s.invalidateUser(affectedUserID)
	}

	s.agentTokens.sync(id, "")
	s.accessTokenIndex.sync(id, "")
	s.invalidateEnvironmentCache(id)
	for _, child := range deleted.children {
		s.invalidateEnvironmentCache(child.ID)
		if child.Hidden {
			s.disconnectAgent(ctx, child.ID)
		}
	}
	s.tunnels.Forget(ctx, id)
	s.ForgetSyncState(id)
	s.remoteEnvs.mu.Lock()
	delete(s.remoteEnvs.envs, id)
	s.remoteEnvs.seeded = s.remoteEnvs.seeded && len(deleted.children) == 0
	s.remoteEnvs.revision++
	s.remoteEnvs.mu.Unlock()
	s.NotifyRuntimeStateChanged()

	s.createEnvironmentEvent(ctx, id, env.Name, eventInternal.EventTypeEnvironmentDelete,
		"Agent Deleted", fmt.Sprintf("Agent '%s' was deleted", env.Name), eventInternal.EventSeverityWarning, userID, username)

	return nil
}

func (s *EnvironmentService) deleteEnvironmentInTx(ctx context.Context, tx *database.Queries, id string) (deletedEnvironment, error) {
	if scopeErr := errors.Join(tx.LockEnvironmentVariables(ctx, id), tx.LockEnvironmentProviders(ctx, id)); scopeErr != nil {
		return deletedEnvironment{}, fmt.Errorf("failed to lock environment variables and providers: %w", scopeErr)
	}
	if s.db.Provider == "postgres" {
		if bindingErr := tx.LockSwarmBindings(ctx); bindingErr != nil {
			return deletedEnvironment{}, fmt.Errorf("failed to lock swarm node bindings: %w", bindingErr)
		}
	}
	_, lockErr := tx.GetEnvironmentForUpdate(ctx, id)
	if errors.Is(lockErr, sql.ErrNoRows) {
		return deletedEnvironment{}, ErrEnvironmentNotFound
	}
	if lockErr != nil {
		return deletedEnvironment{}, fmt.Errorf("failed to lock environment: %w", lockErr)
	}
	roleUserIDs, listErr := tx.ListEnvironmentRoleUsers(ctx, &id)
	if listErr != nil {
		return deletedEnvironment{}, fmt.Errorf("failed to list environment-scoped role assignees: %w", listErr)
	}

	if lockErr = tx.LockEnvironmentGitOpsProjects(ctx, id); lockErr != nil {
		return deletedEnvironment{}, fmt.Errorf("failed to lock environment gitops projects: %w", lockErr)
	}
	syncIDs, deleteErr := tx.DeleteEnvironmentGitOpsSyncs(ctx, id)
	if deleteErr != nil {
		return deletedEnvironment{}, fmt.Errorf("failed to delete environment gitops syncs: %w", deleteErr)
	}
	if len(syncIDs) > 0 {
		if clearErr := tx.ClearProjectGitOpsLinks(ctx, syncIDs); clearErr != nil {
			return deletedEnvironment{}, fmt.Errorf("failed to clear environment gitops project references: %w", clearErr)
		}
	}
	federatedUserIDs, deleteErr := tx.DeleteEnvironmentFederatedCredentials(ctx, &id)
	if deleteErr != nil {
		return deletedEnvironment{}, fmt.Errorf("failed to delete environment federated credentials: %w", deleteErr)
	}
	if len(federatedUserIDs) > 0 {
		if deleteErr = tx.DeleteUsers(ctx, federatedUserIDs); deleteErr != nil {
			return deletedEnvironment{}, fmt.Errorf("failed to delete environment federated service users: %w", deleteErr)
		}
	}
	if deleteErr = tx.DeleteEnvironmentVariables(ctx, id); deleteErr != nil {
		return deletedEnvironment{}, fmt.Errorf("failed to delete environment-scoped global variables: %w", deleteErr)
	}
	if deleteErr = tx.DeleteEnvironmentProviders(ctx, id); deleteErr != nil {
		return deletedEnvironment{}, fmt.Errorf("failed to delete environment-scoped providers: %w", deleteErr)
	}
	children, detachErr := tx.DetachChildEnvironments(ctx, database.DetachChildEnvironmentsParams{ //exhaustruct:enforce
		ParentEnvironmentID: &id,
		UpdatedAt:           new(time.Now().UTC()),
	})
	if detachErr != nil {
		return deletedEnvironment{}, fmt.Errorf("failed to detach swarm node environments: %w", detachErr)
	}
	if deleteErr = tx.DeleteEnvironment(ctx, id); deleteErr != nil {
		return deletedEnvironment{}, fmt.Errorf("failed to delete environment: %w", deleteErr)
	}
	return deletedEnvironment{
		syncIDs:  syncIDs,
		userIDs:  kit.Unique(slices.Concat(federatedUserIDs, roleUserIDs)),
		children: children,
	}, nil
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

func (s *EnvironmentService) RegenerateEnvironmentApiKey(ctx context.Context, env *database.Environment, p AgentKeyParams) (string, error) {
	return s.swarm.RotateApiKey(ctx, env.ID,
		func(linkCtx context.Context, apiKeyID, apiKey string) (*string, error) {
			return s.linkEnvironmentApiKey(linkCtx, env, apiKeyID, apiKey, p)
		})
}

func (s *EnvironmentService) linkEnvironmentApiKey(ctx context.Context, env *database.Environment, newApiKeyID, apiKey string, p AgentKeyParams) (*string, error) {
	// Persisted, cached, and returned keys must stay byte-identical: token lookup is direct equality.
	apiKey = strings.TrimSpace(apiKey)

	envID, previousApiKeyID := env.ID, env.ApiKeyID
	link := func(db *database.Queries) (database.Environment, error) {
		return db.LinkEnvironmentApiKey(ctx, database.LinkEnvironmentApiKeyParams{ //exhaustruct:enforce
			ID:                    envID,
			PreviousApiKeyID:      previousApiKeyID,
			ApiKeyID:              &newApiKeyID,
			AccessToken:           &apiKey,
			EnrollmentRequestHash: p.EnrollmentRequestHash,
			PairedSwarmManagerID:  p.PairedSwarmManagerID,
			UpdatedAt:             new(time.Now().UTC()),
		})
	}
	linked, err := s.storeChange(envID, func() (database.Environment, error) {
		stored, linkErr := link(s.db.Queries)
		if errors.Is(linkErr, sql.ErrNoRows) {
			linkErr = s.db.InTx(ctx, func(tx *database.Queries) error {
				current, lockErr := tx.GetEnvironmentForUpdate(ctx, envID)
				if errors.Is(lockErr, sql.ErrNoRows) {
					// Otherwise a rotation would succeed without linking the new key.
					return ErrEnvironmentNotFound
				}
				if lockErr != nil {
					return lockErr
				}
				previousApiKeyID = current.ApiKeyID
				stored, lockErr = link(tx)
				return lockErr
			})
		}
		if linkErr != nil {
			return stored, fmt.Errorf("failed to update environment with new API key: %w", linkErr)
		}
		return stored, nil
	})
	if err != nil {
		return nil, err
	}
	s.agentTokens.sync(envID, "")
	s.tunnels.Unregister(envID)

	s.createEnvironmentEvent(ctx, envID, linked.Name, eventInternal.EventTypeEnvironmentApiKeyRegenerated,
		"API Key Regenerated", "Agent API key was regenerated and status set to pending", eventInternal.EventSeverityInfo, new(p.UserID), new(p.Username))

	return previousApiKeyID, nil
}

func (s *EnvironmentService) ResolveEventEnvironmentByAccessToken(ctx context.Context, token string) (string, error) {
	env, err := s.ResolveEnvironmentByAccessToken(ctx, token)
	if err != nil {
		return "", err
	}
	return kit.Ternary(env.Enabled && env.ID != types.LocalDockerEnvironmentID, env.ID, ""), nil
}

func (s *EnvironmentService) ResolveEnvironmentByAccessToken(ctx context.Context, token string) (*database.Environment, error) {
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

	env, err := s.db.GetEnvironmentByAccessToken(ctx, &token)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrInvalidEnvironmentAccessToken
	}
	if err != nil {
		return nil, fmt.Errorf("failed to resolve environment by access token: %w", err)
	}

	s.accessTokens.Set(cache.Entry[string, string]{
		Key:   token,
		Value: env.ID,
	})
	return &env, nil
}

func (s *EnvironmentService) LoadAccessTokens(ctx context.Context) error {
	rows, err := s.db.ListEnvironmentAccessTokens(ctx)
	if err != nil {
		return fmt.Errorf("failed to load environment access tokens: %w", err)
	}
	for _, row := range rows {
		s.accessTokenIndex.sync(row.ID, kit.FromPtr(row.AccessToken))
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

func (s *EnvironmentService) GetActiveRemoteEnvironmentSnapshot(environmentID string) kit.Option[database.Environment] {
	s.remoteEnvs.mu.RLock()
	envRecord, ok := s.remoteEnvs.envs[environmentID]
	s.remoteEnvs.mu.RUnlock()
	if !ok || envRecord.ID == "" || envRecord.ID == "0" || !envRecord.Enabled || envRecord.Hidden {
		return kit.None[database.Environment]()
	}
	return kit.Some(envRecord)
}

func (s *EnvironmentService) ListActiveRemoteEnvironments(ctx context.Context) ([]database.Environment, error) {
	s.remoteEnvs.mu.RLock()
	seeded := s.remoteEnvs.seeded
	environments := slices.AppendSeq(make([]database.Environment, 0, len(s.remoteEnvs.envs)), maps.Values(s.remoteEnvs.envs))
	s.remoteEnvs.mu.RUnlock()

	if !seeded {
		var err error
		if environments, err = s.ListRemoteEnvironments(ctx); err != nil {
			return nil, err
		}
	}

	slices.SortFunc(environments, func(a, b database.Environment) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return environments, nil
}

func (s *EnvironmentService) GetEnvironmentByIDCached(ctx context.Context, id string) (*database.Environment, error) {
	key := environmentCacheKey{gen: s.environmentGens[maphash.String(environmentCacheSeed, id)%environmentCacheStripes].Load(), id: id}
	envRecord, found, err := s.environmentCache.GetOrLoad(key, func(k environmentCacheKey) (database.Environment, bool, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), environmentLoadTimeout)
		defer cancel()
		loaded, loadErr := s.GetEnvironmentByID(loadCtx, k.id)
		if errors.Is(loadErr, ErrEnvironmentNotFound) {
			return database.Environment{}, false, nil
		}
		if loadErr != nil {
			return database.Environment{}, false, loadErr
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
	envs, err := s.db.ListVisibleEnvironments(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list visible environments: %w", err)
	}

	out := make([]types.Environment, len(envs))
	for i := range envs {
		out[i] = toDTO(&envs[i])
	}
	return out, nil
}

func (s *EnvironmentService) ListRemoteEnvironments(ctx context.Context) ([]database.Environment, error) {
	s.remoteEnvs.mu.RLock()
	revision := s.remoteEnvs.revision
	s.remoteEnvs.mu.RUnlock()

	envs, err := s.db.ListRemoteEnvironments(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list remote environments: %w", err)
	}

	s.remoteEnvs.mu.Lock()
	defer s.remoteEnvs.mu.Unlock()
	if s.remoteEnvs.revision != revision {
		return envs, nil
	}
	s.remoteEnvs.envs = make(map[string]database.Environment, len(envs))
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
	ids, err := s.db.ListEnabledEnvironmentIDs(ctx, s.config.LocalDockerEnabled)
	if err != nil {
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
	now := time.Now().UTC()
	changed, err := s.db.SetEnvironmentStatus(ctx, database.SetEnvironmentStatusParams{ //exhaustruct:enforce
		ID:        id,
		Status:    status,
		LastSeen:  kit.Ternary(status == string(EnvironmentStatusOnline), &now, nil),
		UpdatedAt: &now,
	})
	if err != nil {
		return fmt.Errorf("failed to update environment status: %w", err)
	}
	if changed == 0 {
		slog.DebugContext(ctx, "skipping status update for pending environment", "environmentId", id)
		return nil
	}
	s.NotifyRuntimeStateChanged()
	return nil
}

func (s *EnvironmentService) UpdateEnvironmentHeartbeat(ctx context.Context, id string) error {
	now := time.Now().UTC()
	changed, err := s.db.RecordEnvironmentHeartbeat(ctx, database.RecordEnvironmentHeartbeatParams{ //exhaustruct:enforce
		ID:         id,
		Now:        &now,
		SeenBefore: new(now.Add(-30 * time.Second)),
	})
	if err != nil {
		return fmt.Errorf("failed to update environment heartbeat: %w", err)
	}
	if changed > 0 {
		s.NotifyRuntimeStateChanged()
		return nil
	}

	// No row changed: the heartbeat was throttled or the environment does not exist.
	_, err = s.GetEnvironmentByIDCached(ctx, id)
	return err
}

func (s *EnvironmentService) UpdateEnvironmentConnectionState(ctx context.Context, id string, status EnvironmentStatus) error {
	now := time.Now().UTC()
	var updateErr error
	if status == EnvironmentStatusOnline {
		// A new tunnel can replace a restarted agent between health checks.
		s.variableSyncer.ForgetSyncState(id)
		updateErr = s.db.SetEnvironmentConnected(ctx, database.SetEnvironmentConnectedParams{ //exhaustruct:enforce
			ID:  id,
			Now: &now,
			// Remember the transport so the UI can show it after the tunnel drops.
			LastAgentTransport: kit.NonZeroPtr(kit.FromPtr(s.tunnels.RuntimeState(id).OrEmpty()).Transport),
		})
	} else {
		_, updateErr = s.db.SetEnvironmentStatus(ctx, database.SetEnvironmentStatusParams{ //exhaustruct:enforce
			ID:        id,
			Status:    string(status),
			LastSeen:  nil,
			UpdatedAt: &now,
		})
	}
	if updateErr != nil {
		return fmt.Errorf("failed to update environment connection state: %w", updateErr)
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
	awaitingEnrollment, err := s.db.ListAgentsAwaitingEnrollment(ctx)
	if err != nil {
		return fmt.Errorf("failed to list environments awaiting enrollment: %w", err)
	}
	if len(awaitingEnrollment) > 0 {
		slog.WarnContext(ctx, "Environments need re-enrollment as agents; regenerate their API key and redeploy the agent with ARCANE_AGENT=true",
			"count", len(awaitingEnrollment), "environments", awaitingEnrollment)
	}

	online, err := s.db.ListOnlineAgentIDs(ctx)
	if err != nil {
		return fmt.Errorf("failed to list environments online before startup: %w", err)
	}
	s.tunnels.GrantLeases(online)

	reconciled, err := s.db.SetAgentsOffline(ctx, new(time.Now().UTC()))
	if err != nil {
		return fmt.Errorf("failed to reconcile agent environment statuses: %w", err)
	}
	if reconciled > 0 {
		slog.InfoContext(ctx, "Reconciled stale agent environment statuses on startup", "count", reconciled)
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

func (s *EnvironmentService) checkRemoteReferences(ctx context.Context, resource string, inUse func(database.Environment) (bool, error)) error {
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
	return s.checkRemoteReferences(ctx, "remote destination", func(env database.Environment) (bool, error) {
		var result types.RemoteDestinationUsage
		if err := s.ProxyJSONRequestForEnvironment(ctx, env, http.MethodGet, path, nil, &result); err != nil {
			return false, err
		}
		return result.InUse, nil
	})
}

func (s *EnvironmentService) CheckGitRepositoryReferences(ctx context.Context, repositoryID string) error {
	path := "/api/agents/0/gitops/syncs?limit=1&repositoryId=" + url.QueryEscape(repositoryID)
	return s.checkRemoteReferences(ctx, "git repository", func(env database.Environment) (bool, error) {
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
func (s *EnvironmentService) RecordSwarmRole(ctx context.Context, env *database.Environment, managerNodeID string) error {
	if managerNodeID != "" && managerNodeID != kit.FromPtr(env.PairedSwarmManagerID) {
		permissions, ok := middleware.PermissionsFromContext(ctx)
		if !ok || !permissions.Allows(authz.PermEnvironmentsPair, env.ID) {
			managerNodeID = ""
		}
	}
	if managerNodeID == kit.FromPtr(env.PairedSwarmManagerID) {
		return nil
	}
	_, err := s.storeChange(env.ID, func() (database.Environment, error) {
		// A concurrent re-pair must not inherit the previous agent's manager role.
		stored, updateErr := s.db.SetPairedSwarmManager(ctx, database.SetPairedSwarmManagerParams{ //exhaustruct:enforce
			ID:                   env.ID,
			ApiKeyID:             env.ApiKeyID,
			PairedSwarmManagerID: kit.NonZeroPtr(managerNodeID),
			UpdatedAt:            new(time.Now().UTC()),
		})
		if errors.Is(updateErr, sql.ErrNoRows) {
			return stored, common.Classify(common.ErrConflict, errors.New("environment changed during swarm action"))
		}
		if updateErr != nil {
			return stored, fmt.Errorf("save swarm manager identity: %w", updateErr)
		}
		return stored, nil
	})
	return err
}

func (s *EnvironmentService) retireDepartedSwarmAgents(ctx context.Context, parent *database.Environment) error {
	parentID := parent.ID
	if parentID != LocalEnvironmentID && kit.FromPtr(parent.PairedSwarmManagerID) == "" {
		return nil
	}
	candidates, err := s.db.ListRetirableSwarmAgents(ctx, database.ListRetirableSwarmAgentsParams{ //exhaustruct:enforce
		ParentEnvironmentID: &parentID,
		SwarmManagerNodeID:  kit.Ternary(parentID == LocalEnvironmentID, nil, parent.PairedSwarmManagerID),
	})
	if err != nil || len(candidates) == 0 {
		return err
	}

	members := make(map[string]bool)
	if parentID == LocalEnvironmentID {
		nodes, listErr := s.dockerService.Call(ctx, dockerInternal.TimeoutSwarm, func(ctx context.Context, cli *mobyClient.Client) (mobyClient.NodeListResult, error) {
			return cli.NodeList(ctx, mobyClient.NodeListOptions{})
		})
		if listErr != nil {
			return fmt.Errorf("list swarm members: %w", listErr)
		}
		for _, node := range nodes.Items {
			members[node.ID] = true
		}
	} else {
		var nodes types.Paginated[types.SwarmNode]
		if listErr := s.ProxyJSONRequest(ctx, parentID, http.MethodGet, "/api/agents/0/swarm/nodes?limit=-1", nil, &nodes); listErr != nil {
			return fmt.Errorf("list remote swarm members: %w", listErr)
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
		retired, retireErr := s.storeChange(env.ID, func() (database.Environment, error) {
			stored, updateErr := s.db.RetireSwarmAgent(ctx, database.RetireSwarmAgentParams{ //exhaustruct:enforce
				ID:                  env.ID,
				ParentEnvironmentID: &parentID,
				SwarmNodeID:         env.SwarmNodeID,
				SwarmManagerNodeID:  env.SwarmManagerNodeID,
				UpdatedAt:           new(time.Now().UTC()),
			})
			if updateErr == nil {
				s.disconnectAgent(ctx, env.ID)
			}
			return stored, updateErr
		})
		if errors.Is(retireErr, sql.ErrNoRows) {
			continue
		}
		if retireErr != nil {
			return fmt.Errorf("retire departed swarm agent: %w", retireErr)
		}
		s.createEnvironmentEvent(ctx, env.ID, retired.Name, eventInternal.EventTypeEnvironmentUpdate,
			"Agent Updated", fmt.Sprintf("Agent '%s' was updated", retired.Name), eventInternal.EventSeverityInfo, new(types.SystemUser.ID), new(types.SystemUser.Username))
	}
	return nil
}

func (s *EnvironmentService) ListSwarmNodeAgentEnvironments(ctx context.Context, parentEnvironmentID string) ([]database.Environment, error) {
	envs, err := s.db.ListChildEnvironments(ctx, &parentEnvironmentID)
	if err != nil {
		return nil, fmt.Errorf("failed to list swarm node agent environments: %w", err)
	}
	return envs, nil
}

func (s *EnvironmentService) CountSwarmNodeEnvironments(ctx context.Context, nodeID string) (int64, error) {
	count, err := s.db.CountSwarmNodeEnvironments(ctx, &nodeID)
	if err != nil {
		return 0, fmt.Errorf("failed to count swarm node environments: %w", err)
	}
	return count, nil
}

func (s *EnvironmentService) BindSwarmNodeEnvironment(
	ctx context.Context,
	parentEnvironmentID, nodeID, environmentID string,
	rebind bool,
) (*database.Environment, error) {
	bound, err := s.storeChange(environmentID, func() (stored database.Environment, err error) {
		err = s.db.InTx(ctx, func(tx *database.Queries) error {
			if s.db.Provider == "postgres" {
				if lockErr := tx.LockSwarmBindings(ctx); lockErr != nil {
					return fmt.Errorf("failed to lock swarm node bindings: %w", lockErr)
				}
			}
			locked, loadErr := tx.ListSwarmBindingForUpdate(ctx, database.ListSwarmBindingForUpdateParams{ //exhaustruct:enforce
				ID:                  environmentID,
				ParentEnvironmentID: parentEnvironmentID,
			})
			if loadErr != nil {
				return fmt.Errorf("failed to load environment for swarm node binding: %w", loadErr)
			}
			index := slices.IndexFunc(locked, func(env database.Environment) bool { return env.ID == environmentID })
			if index < 0 || !slices.ContainsFunc(locked, func(env database.Environment) bool { return env.ID == parentEnvironmentID }) {
				return fmt.Errorf("failed to load environment for swarm node binding: %w", ErrEnvironmentNotFound)
			}
			if authorizeErr := s.swarm.AuthorizeBinding(types.SwarmBindingCandidate{
				Hidden:              locked[index].Hidden,
				Enabled:             locked[index].Enabled,
				ParentEnvironmentID: locked[index].ParentEnvironmentID,
				SwarmNodeID:         locked[index].SwarmNodeID,
			}, parentEnvironmentID, nodeID, rebind, func() (int64, error) {
				boundID, boundErr := tx.GetSwarmNodeBinding(ctx, database.GetSwarmNodeBindingParams{ //exhaustruct:enforce
					ParentEnvironmentID: &parentEnvironmentID,
					SwarmNodeID:         &nodeID,
				})
				if errors.Is(boundErr, sql.ErrNoRows) || boundID == environmentID {
					return 0, nil
				}
				return 1, boundErr
			}); authorizeErr != nil {
				return authorizeErr
			}
			now := new(time.Now().UTC())
			if rebind {
				if detachErr := tx.DetachSwarmNode(ctx, database.DetachSwarmNodeParams{ //exhaustruct:enforce
					ParentEnvironmentID: &parentEnvironmentID,
					SwarmNodeID:         &nodeID,
					UpdatedAt:           now,
				}); detachErr != nil {
					return fmt.Errorf("failed to clear previous swarm node binding: %w", detachErr)
				}
			}
			var bindErr error
			if stored, bindErr = tx.BindSwarmNode(ctx, database.BindSwarmNodeParams{ //exhaustruct:enforce
				ID:                  environmentID,
				ParentEnvironmentID: &parentEnvironmentID,
				SwarmNodeID:         &nodeID,
				UpdatedAt:           now,
			}); bindErr != nil {
				return fmt.Errorf("failed to bind environment to swarm node: %w", bindErr)
			}
			return nil
		})
		return stored, err
	})
	if err != nil {
		return nil, err
	}

	// A rebind also clears the binding on other environments, whose IDs are unknown.
	if rebind {
		for i := range s.environmentGens {
			s.environmentGens[i].Add(1)
		}
		s.environmentCache.Purge()
	}
	return bound, nil
}

func (s *EnvironmentService) DetachSwarmNodeEnvironment(ctx context.Context, parentEnvironmentID, nodeID string) error {
	if err := s.db.DetachSwarmNode(ctx, database.DetachSwarmNodeParams{ //exhaustruct:enforce
		ParentEnvironmentID: &parentEnvironmentID,
		SwarmNodeID:         &nodeID,
		UpdatedAt:           new(time.Now().UTC()),
	}); err != nil {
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
	id, err := s.db.GetHiddenSwarmNodeEnvironmentID(ctx, database.GetHiddenSwarmNodeEnvironmentIDParams{ //exhaustruct:enforce
		ParentEnvironmentID: &parentEnvironmentID,
		SwarmNodeID:         &nodeID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to load swarm node agent deployment: %w", err)
	}

	return s.DeleteEnvironment(ctx, id, userID, username)
}

func (s *EnvironmentService) EnsureSwarmNodeAgentEnvironment(ctx context.Context, params SwarmNodeAgentEnvironmentParams) (env *database.Environment, created bool, err error) {
	agentName, agentURL, err := s.swarm.AgentIdentity(params.ParentEnvironmentID, params.NodeID, params.Hostname)
	if err != nil {
		return nil, false, err
	}

	node := database.GetSwarmNodeEnvironmentParams{ //exhaustruct:enforce
		ParentEnvironmentID: &params.ParentEnvironmentID,
		SwarmNodeID:         &params.NodeID,
	}
	existing, err := s.db.GetSwarmNodeEnvironment(ctx, node)
	if err == nil {
		return &existing, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, fmt.Errorf("failed to load swarm node agent environment: %w", err)
	}

	env, err = s.CreateEnvironment(ctx, &database.Environment{
		Name:                  agentName,
		ApiURL:                agentURL,
		Status:                string(EnvironmentStatusPending),
		Enabled:               true,
		ParentEnvironmentID:   new(params.ParentEnvironmentID),
		SwarmNodeID:           new(params.NodeID),
		SwarmManagerNodeID:    params.SwarmManagerNodeID,
		EnrollmentRequestHash: params.EnrollmentRequestHash,
	}, new(params.UserID), new(params.Username))
	if errors.Is(err, errEnvironmentExists) {
		existingErr := s.db.InTx(ctx, func(tx *database.Queries) (loadErr error) {
			existing, loadErr = tx.GetSwarmNodeEnvironment(ctx, node)
			return loadErr
		})
		if existingErr == nil {
			return &existing, false, nil
		}
		if !errors.Is(existingErr, sql.ErrNoRows) {
			return nil, false, fmt.Errorf("failed to load swarm node agent environment: %w", existingErr)
		}
	}
	if err != nil {
		return nil, false, fmt.Errorf("failed to create swarm node agent environment: %w", err)
	}
	return env, true, nil
}

func (s *EnvironmentService) EnrollAgentEnvironment(ctx context.Context, p EnrollAgentEnvironmentParams) (*types.AgentEnrollResponse, error) {
	env, err := s.CreateEnvironment(ctx, &database.Environment{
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

func (s *EnvironmentService) FindEnrollmentRequestEnvironment(ctx context.Context, requestHash string) (kit.Option[database.Environment], error) {
	env, err := s.db.GetEnvironmentByEnrollmentRequest(ctx, &requestHash)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return kit.None[database.Environment](), nil
	case err != nil:
		return kit.None[database.Environment](), fmt.Errorf("failed to find the environment of an enrollment request: %w", err)
	}
	return kit.Some(env), nil
}

func (s *EnvironmentService) ClearEnrollmentRequestHash(ctx context.Context, envID string) error {
	if err := s.db.ClearEnvironmentEnrollmentRequest(ctx, database.ClearEnvironmentEnrollmentRequestParams{ //exhaustruct:enforce
		ID:        envID,
		UpdatedAt: new(time.Now().UTC()),
	}); err != nil {
		return fmt.Errorf("failed to clear the enrollment request of an environment: %w", err)
	}
	s.invalidateEnvironmentCache(envID)
	return nil
}
