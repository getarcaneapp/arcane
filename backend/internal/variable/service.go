package variable

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"uuid"

	"github.com/compose-spec/compose-go/v2/template"
	"github.com/italypaleale/francis/builtin/workflow"
	"go.uber.org/fx"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/concurrency"
	kitfs "kit.getarcane.app/fs"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	"getarcane.dev/arcane/v3/internal/scheduler/entityjobs"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/internal/variable/children/provider"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/paths"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/types/v3"
)

type (
	VariableService struct {
		db              *database.DB
		dockerService   *dockerInternal.DockerClientService
		environments    environmentInternal.RemoteProxy
		tunnels         *agent.TunnelRegistry
		settingsService *settingsInternal.SettingsService
		kvService       *kvInternal.KVService
		providers       *provider.Service
		refreshWorkflow *flow.Workflow
		engine          *flow.Engine
		jobs            *entityjobs.Registry
		syncStatus      map[string]types.EnvironmentSyncStatus

		syncLocks concurrency.KeyedMutex
		localIP   localIPSnapshot // Protected by the local environment sync lock.

		// syncGate skips the agent PUT when the effective variable set is unchanged.
		syncGate concurrency.SyncGate

		variableRevision atomic.Uint64

		statusMu  sync.RWMutex
		envFileMu sync.Mutex
	}

	variableLoader func(context.Context) ([]database.ListGlobalVariablesRow, []types.EnvVariable, error)

	VariableServiceParams struct {
		fx.In

		Ctx             context.Context
		DB              *database.DB
		Scheduler       types.DynamicScheduler
		Environments    environmentInternal.RemoteProxy
		Tunnels         *agent.TunnelRegistry
		SettingsService *settingsInternal.SettingsService
		KVService       *kvInternal.KVService
		DockerService   *dockerInternal.DockerClientService
	}
)

const (
	globalVariablesImportedKVPrefix = "globalvars:imported:"
	agentVariablesPath              = "/api/agents/0/templates/variables"
	variableSyncTimeout             = 15 * time.Second
	refreshSyncParallelism          = 4
	// An agent holds provider secrets only in memory, so an unchanged set is still resent this often.
	variableResendInterval = 5 * time.Minute
)

var errVariableNotFound = common.Classify(common.ErrGlobalVariableNotFound, errors.New("global variable not found"))

func validateVariableKey(key string) error {
	if projects.EnvKeyPattern.MatchString(key) {
		return nil
	}
	return common.Classify(common.ErrInvalidEnvKey, &types.FieldError{Field: "key", Err: fmt.Errorf("invalid key %q: use letters, numbers, and underscores, and do not start with a number", key)})
}

func NewVariableService(p VariableServiceParams) *VariableService {
	s := &VariableService{
		syncGate:        concurrency.SyncGate{Expiry: variableResendInterval},
		db:              p.DB,
		dockerService:   p.DockerService,
		environments:    p.Environments,
		tunnels:         p.Tunnels,
		settingsService: p.SettingsService,
		kvService:       p.KVService,
		jobs: entityjobs.New(entityjobs.Config{
			Lifecycle: p.Ctx,
			Scheduler: p.Scheduler,
			JobPrefix: "provider-refresh:",
		}),
		syncStatus: make(map[string]types.EnvironmentSyncStatus),
	}
	s.providers = provider.NewService(provider.ServiceParams{
		DB:           p.DB,
		DockerClient: p.DockerService.GetClient,
		Reschedule:   s.rescheduleProvider,
	})
	return s
}

func (s *VariableService) ListVariables(ctx context.Context) ([]types.GlobalVariable, error) {
	variables, err := s.loadVariables(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve global variables: %w", err)
	}

	result := make([]types.GlobalVariable, 0, len(variables))
	for _, variable := range variables {
		result = append(result, globalVariableToDTO(variable.GlobalVariable, kit.TrimNonEmpty(strings.Split(variable.EnvironmentIds, ","))))
	}
	return result, nil
}

func (s *VariableService) CreateVariable(ctx context.Context, req types.GlobalVariable) (*types.GlobalVariable, error) {
	key := strings.TrimSpace(req.Key)
	if validateKeyErr := validateVariableKey(key); validateKeyErr != nil {
		return nil, validateKeyErr
	}

	scope, err := environmentInternal.NormalizeScope(ctx, s.db.Queries, environmentInternal.Scope{
		AllEnvironments: req.AllEnvironments,
		EnvironmentIDs:  req.EnvironmentIDs,
	})
	if err != nil {
		return nil, wrapVariableMutationError(err)
	}

	value := req.Value
	if req.IsSecret {
		if value, err = crypto.Encrypt(value); err != nil {
			return nil, fmt.Errorf("failed to update global variables: %w", err)
		}
	}

	now := time.Now()
	//exhaustruct:enforce
	variable := database.GlobalVariable{
		ID:                   uuid.New().String(),
		CreatedAt:            now,
		UpdatedAt:            new(now.UTC()),
		Key:                  key,
		Value:                value,
		IsSecret:             req.IsSecret,
		AllEnvironments:      scope.AllEnvironments,
		InjectIntoContainers: req.InjectIntoContainers,
	}
	err = s.db.InTx(ctx, func(tx *database.Queries) error {
		if claimErr := s.claimKey(ctx, tx, variable, scope.EnvironmentIDs); claimErr != nil {
			return claimErr
		}
		if createErr := tx.CreateGlobalVariable(ctx, database.CreateGlobalVariableParams(variable)); createErr != nil {
			return fmt.Errorf("failed to create global variable: %w", createErr)
		}
		return addVariableEnvironments(ctx, tx, variable.ID, scope.EnvironmentIDs)
	})
	if err != nil {
		return nil, wrapVariableMutationError(err)
	}

	s.variableRevision.Add(1)
	return new(globalVariableToDTO(variable, scope.EnvironmentIDs)), nil
}

func (s *VariableService) UpdateVariable(ctx context.Context, id string, req types.GlobalVariable, submitted map[string]bool) (*types.GlobalVariable, error) {
	var variable database.GlobalVariable
	var scope environmentInternal.Scope
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		current, err := tx.GetGlobalVariableForUpdate(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return errVariableNotFound
		}
		if err != nil {
			return fmt.Errorf("failed to load global variable: %w", err)
		}
		envIDs, err := tx.ListGlobalVariableEnvironmentIDs(ctx, id)
		if err != nil {
			return fmt.Errorf("failed to load global variable scope: %w", err)
		}

		key := kit.Ternary(submitted["key"], strings.TrimSpace(req.Key), current.Key)
		if keyErr := validateVariableKey(key); keyErr != nil {
			return keyErr
		}
		isSecret := kit.Ternary(submitted["isSecret"], req.IsSecret, current.IsSecret)
		value, err := resolveUpdatedValue(current, req.Value, submitted["value"], isSecret)
		if err != nil {
			return err
		}
		if scope, err = environmentInternal.ResolveScope(ctx, tx, environmentInternal.ScopeChange{
			Submitted: submitted,
			Current:   environmentInternal.Scope{AllEnvironments: current.AllEnvironments, EnvironmentIDs: envIDs},
			Desired:   environmentInternal.Scope{AllEnvironments: req.AllEnvironments, EnvironmentIDs: req.EnvironmentIDs},
		}); err != nil {
			return err
		}

		//exhaustruct:enforce
		variable = database.GlobalVariable{
			ID:                   id,
			CreatedAt:            current.CreatedAt,
			UpdatedAt:            new(time.Now().UTC()),
			Key:                  key,
			Value:                value,
			IsSecret:             isSecret,
			AllEnvironments:      scope.AllEnvironments,
			InjectIntoContainers: kit.Ternary(submitted["injectIntoContainers"], req.InjectIntoContainers, current.InjectIntoContainers),
		}
		if claimErr := s.claimKey(ctx, tx, variable, scope.EnvironmentIDs); claimErr != nil {
			return claimErr
		}
		//exhaustruct:enforce
		if err = tx.UpdateGlobalVariable(ctx, database.UpdateGlobalVariableParams{
			ID:                   id,
			UpdatedAt:            variable.UpdatedAt,
			Key:                  variable.Key,
			Value:                variable.Value,
			IsSecret:             variable.IsSecret,
			AllEnvironments:      variable.AllEnvironments,
			InjectIntoContainers: variable.InjectIntoContainers,
		}); err != nil {
			return fmt.Errorf("failed to update global variable: %w", err)
		}
		if slices.Equal(scope.EnvironmentIDs, envIDs) {
			return nil
		}
		if err = tx.DeleteGlobalVariableEnvironments(ctx, id); err != nil {
			return fmt.Errorf("failed to clear global variable scope: %w", err)
		}
		return addVariableEnvironments(ctx, tx, id, scope.EnvironmentIDs)
	})
	if err != nil {
		return nil, wrapVariableMutationError(err)
	}

	s.variableRevision.Add(1)
	return new(globalVariableToDTO(variable, scope.EnvironmentIDs)), nil
}

func resolveUpdatedValue(variable database.GlobalVariable, reqValue string, valueSubmitted, isSecret bool) (string, error) {
	if variable.IsSecret && !isSecret && !valueSubmitted {
		return "", common.Classify(
			common.ErrGlobalVariableSecretValueRequired,
			errors.New(
				"a new value is required when making a secret variable readable",
			),
		)
	}

	switch {
	case valueSubmitted:
		if !isSecret {
			return reqValue, nil
		}
		return crypto.Encrypt(reqValue)
	case isSecret && !variable.IsSecret:
		// Readable value becoming secret keeps its current plaintext, encrypted.
		return crypto.Encrypt(variable.Value)
	default:
		return variable.Value, nil
	}
}

func (s *VariableService) DeleteVariable(ctx context.Context, id string) error {
	deleted, err := s.db.DeleteGlobalVariable(ctx, id)
	if err != nil {
		return fmt.Errorf("failed to update global variables: %w", err)
	}
	if deleted == 0 {
		return errVariableNotFound
	}
	s.variableRevision.Add(1)
	return nil
}

// Share only stored values within a batch. An edit or legacy import invalidates the snapshot.
func (s *VariableService) batchLoader() variableLoader {
	var mu sync.Mutex
	var revision uint64
	var cached bool
	var variables []database.ListGlobalVariablesRow
	var global []types.EnvVariable
	return func(ctx context.Context) ([]database.ListGlobalVariablesRow, []types.EnvVariable, error) {
		mu.Lock()
		defer mu.Unlock()

		current := s.variableRevision.Load()
		if cached && revision == current {
			return variables, global, nil
		}
		loaded, err := s.loadVariables(ctx)
		if err != nil {
			return nil, nil, err
		}
		variables, global, revision, cached = loaded, explicitVariables(ctx, loaded, ""), current, true
		return variables, global, nil
	}
}

func (s *VariableService) resolveEffectiveVariables(ctx context.Context, envID string, load variableLoader) (types.EnvSummary, error) {
	variables, global, err := load(ctx)
	if err != nil {
		return types.EnvSummary{}, err
	}
	layers, unavailable, err := s.providers.EffectiveLayers(ctx, envID)
	if err != nil {
		return types.EnvSummary{}, fmt.Errorf("failed to resolve providers: %w", err)
	}
	name, err := s.db.GetEnvironmentName(ctx, envID)
	if err != nil {
		if envID != environmentInternal.LocalEnvironmentID || !errors.Is(err, sql.ErrNoRows) {
			return types.EnvSummary{}, fmt.Errorf("load variable environment: %w", err)
		}
		name = new(environmentInternal.DisplayName(envID, ""))
	}
	return types.EnvSummary{ //exhaustruct:enforce
		Variables:   s.mergeVariableLayers(ctx, envID, kit.FromPtr(name), append(layers, global, explicitVariables(ctx, variables, envID))...),
		Unavailable: unavailable,
	}, nil
}

func explicitVariables(ctx context.Context, variables []database.ListGlobalVariablesRow, envID string) []types.EnvVariable {
	var layer []types.EnvVariable
	for _, row := range variables {
		variable := row.GlobalVariable
		if variable.AllEnvironments != (envID == "") || !variable.AllEnvironments && !slices.Contains(strings.Split(row.EnvironmentIds, ","), envID) {
			continue
		}
		value := variable.Value
		if variable.IsSecret {
			decrypted, decryptErr := crypto.Decrypt(value)
			if decryptErr != nil {
				slog.WarnContext(ctx, "Failed to decrypt global variable for sync; skipping",
					"variableId", variable.ID, "key", variable.Key, "error", decryptErr)
				continue
			}
			value = decrypted
		}
		layer = append(layer, types.EnvVariable{ //exhaustruct:enforce
			Key:      variable.Key,
			Value:    value,
			NoInject: !variable.InjectIntoContainers,
			InMemory: variable.IsSecret,
			Builtin:  false,
		})
	}
	return layer
}

func (s *VariableService) mergeVariableLayers(ctx context.Context, envID, envName string, layers ...[]types.EnvVariable) []types.EnvVariable {
	const name, ip = "ARCANE_AGENT_NAME", "ARCANE_AGENT_IP"
	var keys []string
	values := map[string]types.EnvVariable{
		name: {Key: name, Value: envName, NoInject: true, InMemory: true, Builtin: true},
	}
	for _, layer := range layers {
		for _, entry := range layer {
			if _, exists := values[entry.Key]; !exists {
				keys = append(keys, entry.Key)
			}
			values[entry.Key] = entry
		}
	}
	if _, overridden := values[ip]; !overridden {
		if address := s.agentIP(ctx, envID); address != "" {
			values[ip] = types.EnvVariable{Key: ip, Value: address, NoInject: true, InMemory: true, Builtin: true}
		}
	}
	merged := make([]types.EnvVariable, 0, len(values))
	// Dotenv expands in file order. Emit only the overrides and their dependencies early.
	var emit func(string)
	emit = func(key string) {
		entry, ok := values[key]
		if !ok {
			return
		}
		delete(values, key) // Also stops cyclic references.
		if !entry.InMemory && strings.Contains(entry.Value, "$") {
			refs := template.ExtractVariables(map[string]any{key: entry.Value}, nil)
			for _, ref := range slices.Sorted(maps.Keys(refs)) {
				emit(ref)
			}
		}
		merged = append(merged, entry)
	}
	emit(name)
	emit(ip)
	for _, key := range keys {
		if entry, ok := values[key]; ok {
			merged = append(merged, entry)
		}
	}
	return merged
}

func (s *VariableService) GetProvider(ctx context.Context, id string) (types.Provider, error) {
	return s.providers.Get(ctx, id)
}

func (s *VariableService) RefreshProvider(ctx context.Context, id string) error {
	if _, err := s.providers.Refresh(ctx, id); err != nil {
		return err
	}
	s.SyncAllBackground(ctx)
	return nil
}

// RegisterWorkflows defines the scheduled refresh: refetch the providers, then deliver to each environment.
func (s *VariableService) RegisterWorkflows(engine *flow.Engine) error {
	refreshWorkflow, err := engine.Define(flow.Definition{
		Name:        "provider-refresh",
		Version:     1,
		Fingerprint: "1410bcee0067380b6170d94e1c7a8c540e316454a00529e931930323bec73dbe",
		Concurrency: refreshSyncParallelism,
		Timeout:     30 * time.Minute,
		Steps: []workflow.StepSpec{
			// A provider that fails keeps its last values, so its error is reported without stopping delivery.
			workflow.Step("refresh", engine.Handler(func(ctx context.Context, t flow.Task) (any, error) {
				var providerID string
				if payloadErr := t.Payload(&providerID); payloadErr != nil {
					return nil, payloadErr
				}
				var refreshErr error
				if providerID == "" {
					refreshErr = s.providers.RefreshAll(ctx)
				} else {
					_, refreshErr = s.providers.Refresh(ctx, providerID)
				}
				if refreshErr != nil && !errors.Is(refreshErr, provider.ErrProviderNotFound) {
					return refreshErr.Error(), nil
				}
				return "", nil
			})),
			workflow.Step("environments", engine.Handler(func(ctx context.Context, _ flow.Task) (any, error) {
				return s.syncTargets(ctx), nil
			})),
			workflow.ForEach("sync", engine.Handler(func(ctx context.Context, t flow.Task) (any, error) {
				var target string
				if decodeErr := t.DecodeItem(&target); decodeErr != nil {
					return nil, decodeErr
				}
				// Checked before delivery so a resumed run, whose provider cache is cold, reports what the environment is missing.
				_, unavailable, layersErr := s.providers.EffectiveLayers(ctx, target)
				if layersErr != nil {
					return nil, layersErr
				}
				if deliverErr := s.deliver(ctx, target, s.batchLoader()); deliverErr != nil {
					return nil, deliverErr
				}
				if len(unavailable) > 0 {
					return nil, fmt.Errorf("secret provider values are not loaded (%s)", strings.Join(unavailable, ", "))
				}
				return nil, nil
			}),
				workflow.WithItemsFrom("environments"),
				workflow.WithMaxParallel(refreshSyncParallelism),
				workflow.WithFailurePolicy(workflow.TolerateFailures)),
			workflow.Step("finalize", engine.Handler(func(_ context.Context, t flow.Task) (any, error) {
				var refreshError string
				if decodeErr := t.DecodeOutput("refresh", &refreshError); decodeErr != nil {
					return nil, decodeErr
				}
				var targets []string
				if decodeErr := t.DecodeOutput("environments", &targets); decodeErr != nil {
					return nil, decodeErr
				}
				slots, resultsErr := flow.Results[any](t, "sync")
				if resultsErr != nil {
					return nil, resultsErr
				}
				var failed []types.TargetOutcome
				for index, slot := range slots {
					if slot.Err != "" {
						failed = append(failed, types.TargetOutcome{
							ResourceType: "environment",
							ID:           targets[index],
							Status:       types.RunStatusFailed,
							Message:      slot.Err,
						})
					}
				}
				status := types.RunStatusSucceeded
				switch {
				case refreshError != "":
					status = types.RunStatusFailed
				case len(failed) > 0:
					status = types.RunStatusPartial
				}
				return types.SchedulerOutcome{
					Status:  status,
					Message: cmp.Or(refreshError, fmt.Sprintf("Secret providers refreshed: %d agents synced, %d failed", len(targets)-len(failed), len(failed))),
					Targets: failed,
				}, nil
			}), workflow.WithInputFrom("refresh", "environments")),
		},
	})
	if err != nil {
		return err
	}
	s.refreshWorkflow = refreshWorkflow
	s.engine = engine
	return nil
}

func (s *VariableService) RegisterProviderJobsOnStartup(ctx context.Context) error {
	scheduled, err := s.db.ListScheduledProviders(ctx)
	if err != nil {
		return fmt.Errorf("failed to load provider schedules: %w", err)
	}
	for _, record := range scheduled {
		s.rescheduleProvider(ctx, record.ID, record.RefreshInterval)
	}
	return nil
}

func (s *VariableService) rescheduleProvider(ctx context.Context, id, refreshInterval string) {
	if refreshInterval == "" {
		s.jobs.Unregister(ctx, id)
		return
	}
	s.jobs.Add(ctx, &flow.Job{
		Engine:   s.engine,
		Workflow: s.refreshWorkflow,
		JobName:  s.jobs.JobName(id),
		Payload:  id,
		ScheduleFn: func(context.Context) string {
			return refreshInterval
		},
	})
}

func (s *VariableService) RefreshWorkflow() *flow.Workflow { return s.refreshWorkflow }

func (s *VariableService) SyncEnvironment(ctx context.Context, envID string) error {
	return s.syncEnvironment(ctx, envID, s.batchLoader())
}

func (s *VariableService) ForgetSyncState(envID string) {
	s.syncGate.Forget(envID)
	s.statusMu.Lock()
	delete(s.syncStatus, envID)
	s.statusMu.Unlock()
}

func (s *VariableService) syncEnvironment(ctx context.Context, envID string, load variableLoader) error {
	// Wait for the previous sync, including provider fetches that can outlast the delivery timeout.
	unlock, err := s.syncLocks.LockContext(ctx, envID)
	if err == nil {
		defer unlock()
		err = s.applyVariables(ctx, envID, load)
	}
	s.recordSyncStatus(envID, err)
	return err
}

func (s *VariableService) applyVariables(ctx context.Context, envID string, load variableLoader) error {
	if envID != environmentInternal.LocalEnvironmentID {
		importCtx, cancel := context.WithTimeout(ctx, variableSyncTimeout)
		importErr := s.importRemoteLegacyVarsOnce(importCtx, envID)
		cancel()
		if importErr != nil {
			return fmt.Errorf("failed to import existing variables from environment %s: %w", envID, importErr)
		}
	}

	summary, err := s.resolveEffectiveVariables(ctx, envID, load)
	if err != nil {
		return err
	}

	// Cold provider fetches have their own timeout; give delivery its full budget.
	ctx, cancel := context.WithTimeout(ctx, variableSyncTimeout)
	defer cancel()
	if envID == environmentInternal.LocalEnvironmentID {
		return s.WriteLocalEnvFile(ctx, summary)
	}

	// Older agents reject unknown fields on the entire variable payload.
	if tunnel, ok := s.tunnels.Active(envID).Get(); !ok || !slices.Contains(tunnel.Capabilities, agent.TunnelCapabilityBuiltinVariables) {
		summary.Variables = slices.DeleteFunc(summary.Variables, func(v types.EnvVariable) bool { return v.Builtin })
	}
	body, err := json.Marshal(summary)
	if err != nil {
		return fmt.Errorf("failed to marshal variables for sync: %w", err)
	}
	unchanged, finishDelivery, err := s.syncGate.Begin(ctx, envID, agentVariablesPath, body)
	if err != nil {
		return fmt.Errorf("variable sync cancelled while waiting for an in-flight delivery: %w", err)
	}
	if unchanged {
		return nil
	}

	var out struct {
		Success bool `json:"success"`
	}
	err = s.environments.ProxyJSONRequest(ctx, envID, http.MethodPut, agentVariablesPath, body, &out)
	finishDelivery(err == nil)
	return err
}

func (s *VariableService) syncTargets(ctx context.Context) []string {
	remoteIDs, err := s.environments.ListEnabledRemoteEnvironmentIDs(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "Failed to list environments for global variable sync", "error", err)
	}
	return append([]string{environmentInternal.LocalEnvironmentID}, remoteIDs...)
}

func (s *VariableService) SyncAll(ctx context.Context) []types.EnvironmentSyncStatus {
	targets := s.syncTargets(ctx)
	// An explicit sync exists to repair agents, so every target is resent even
	// when the manager's payload has not changed.
	for _, target := range targets {
		s.ForgetSyncState(target)
	}
	s.syncEnvironments(ctx, targets, s.batchLoader())
	return s.SyncStatuses(ctx)
}

func (s *VariableService) SyncAllBackground(ctx context.Context) []types.EnvironmentSyncStatus {
	load := s.batchLoader()
	if err := s.syncEnvironment(ctx, environmentInternal.LocalEnvironmentID, load); err != nil {
		slog.WarnContext(ctx, "Failed to sync global variables locally", "error", err)
	}

	remotes := slices.DeleteFunc(s.syncTargets(ctx), func(target string) bool {
		return target == environmentInternal.LocalEnvironmentID
	})
	for _, target := range remotes {
		s.recordSyncPending(target)
	}

	bgCtx := context.WithoutCancel(ctx)
	go s.syncEnvironments(bgCtx, remotes, load)

	return s.SyncStatuses(ctx)
}

func (s *VariableService) syncEnvironments(ctx context.Context, targets []string, load variableLoader) {
	var wg sync.WaitGroup
	for _, target := range targets {
		wg.Go(func() {
			if err := s.deliver(ctx, target, load); err != nil {
				slog.WarnContext(ctx, "Failed to sync global variables to environment", "environmentId", target, "error", err)
			}
		})
	}
	wg.Wait()
}

// deliver syncs one environment; an unreachable agent stays pending and is synced when it reconnects.
func (s *VariableService) deliver(ctx context.Context, target string, load variableLoader) error {
	if target != environmentInternal.LocalEnvironmentID {
		acquireCtx, cancel := context.WithTimeout(ctx, variableSyncTimeout)
		_, err := s.tunnels.Acquire(acquireCtx, target, agent.AcquireOptions{})
		cancel()
		if err != nil {
			s.recordSyncPending(target)
			return nil
		}
	}
	return s.syncEnvironment(ctx, target, load)
}

func (s *VariableService) SyncStatuses(ctx context.Context) []types.EnvironmentSyncStatus {
	environments, err := s.db.ListEnvironmentNames(ctx)
	if err != nil {
		slog.WarnContext(ctx, "Failed to load agent names for the variable sync status", "error", err)
	}
	names := make(map[string]string, len(environments))
	for _, environment := range environments {
		names[environment.ID] = kit.FromPtr(environment.Name)
	}

	s.statusMu.RLock()
	defer s.statusMu.RUnlock()

	statuses := make([]types.EnvironmentSyncStatus, 0, len(s.syncStatus))
	for id, status := range s.syncStatus {
		statuses = append(statuses, types.EnvironmentSyncStatus{
			EnvironmentID:   id,
			EnvironmentName: environmentInternal.DisplayName(id, names[id]),
			Status:          status.Status,
			Error:           status.Error,
			LastSyncedAt:    status.LastSyncedAt,
		})
	}
	slices.SortFunc(statuses, func(a, b types.EnvironmentSyncStatus) int {
		return strings.Compare(a.EnvironmentID, b.EnvironmentID)
	})
	return statuses
}

func (s *VariableService) recordSyncPending(envID string) {
	s.statusMu.Lock()
	s.syncStatus[envID] = types.EnvironmentSyncStatus{
		EnvironmentID: envID,
		Status:        "pending",
		LastSyncedAt:  s.syncStatus[envID].LastSyncedAt,
	}
	s.statusMu.Unlock()
}

func (s *VariableService) recordSyncStatus(envID string, err error) {
	s.statusMu.Lock()
	if err != nil {
		s.syncStatus[envID] = types.EnvironmentSyncStatus{
			EnvironmentID: envID,
			Status:        "error",
			Error:         err.Error(),
			LastSyncedAt:  s.syncStatus[envID].LastSyncedAt,
		}
	} else {
		s.syncStatus[envID] = types.EnvironmentSyncStatus{
			EnvironmentID: envID,
			Status:        "synced",
			LastSyncedAt:  new(time.Now()),
		}
	}
	s.statusMu.Unlock()
}

func (s *VariableService) localEnvFilePath(ctx context.Context) (string, error) {
	projectsDirectory, err := paths.GetProjectsDirectory(ctx, s.settingsService.GetStringSetting(ctx, "projectsDirectory"))
	if err != nil {
		return "", fmt.Errorf("failed to get projects directory: %w", err)
	}

	return filepath.Join(projectsDirectory, projects.GlobalEnvFileName), nil
}

func (s *VariableService) ReadLocalEnvFile(ctx context.Context) ([]types.EnvVariable, error) {
	envPath, err := s.localEnvFilePath(ctx)
	if err != nil {
		return nil, err
	}

	content, err := acfs.Root{Path: filepath.Dir(envPath)}.ReadFile(ctx, "/"+projects.GlobalEnvFileName)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			slog.DebugContext(ctx, "Global variables file does not exist yet", "path", envPath)
			return nil, nil
		}
		return nil, fmt.Errorf("failed to open global variables file: %w", err)
	}

	noInject := projects.ParseNoInjectDirectives(string(content))
	var vars []types.EnvVariable
	scanner := bufio.NewScanner(bytes.NewReader(content))
	lineNum := 0

	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())

		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			slog.WarnContext(ctx, "Skipping invalid line in global variables file", "line", lineNum)
			continue
		}

		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		if len(value) >= 2 {
			if (strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`)) ||
				(strings.HasPrefix(value, `'`) && strings.HasSuffix(value, `'`)) {
				value = value[1 : len(value)-1]
			}
		}

		vars = append(vars, types.EnvVariable{
			Key:      key,
			Value:    value,
			NoInject: noInject[key],
		})
	}

	if readVariablesErr := scanner.Err(); readVariablesErr != nil {
		return nil, fmt.Errorf("error reading global variables file: %w", readVariablesErr)
	}

	return vars, nil
}

func (s *VariableService) WriteLocalEnvFile(ctx context.Context, summary types.EnvSummary) error {
	diskVars := make([]types.EnvVariable, 0, len(summary.Variables))
	memoryVars := make([]types.EnvVariable, 0)
	for _, v := range summary.Variables {
		key := strings.TrimSpace(v.Key)
		if key == "" {
			continue
		}
		if validateKeyErr := validateVariableKey(key); validateKeyErr != nil {
			return validateKeyErr
		}
		if v.InMemory {
			memoryVars = append(memoryVars, v)
		} else {
			diskVars = append(diskVars, v)
		}
	}

	envPath, err := s.localEnvFilePath(ctx)
	if err != nil {
		return err
	}

	projectsDirectory := filepath.Dir(envPath)
	if mkdirAllErr := (acfs.Host{}).MkdirAll(ctx, projectsDirectory, kitfs.DirPerm); mkdirAllErr != nil {
		return fmt.Errorf("failed to create projects directory: %w", mkdirAllErr)
	}

	var builder strings.Builder
	builder.WriteString("# Global Environment Variables\n")
	builder.WriteString("# These variables are available to all projects\n")

	for _, v := range diskVars {
		if v.NoInject {
			_, _ = fmt.Fprintf(&builder, "# %s %s\n", projects.GlobalEnvNoInjectDirective, strings.TrimSpace(v.Key))
		}
	}
	builder.WriteString("\n")

	for _, v := range diskVars {
		key := strings.TrimSpace(v.Key)

		// Preserve intentional whitespace inside the quoted value.
		value := v.Value

		if strings.ContainsAny(value, " \t\n\r#") {
			value = `"` + strings.ReplaceAll(value, `"`, `\"`) + `"`
		}

		_, _ = fmt.Fprintf(&builder, "%s=%s\n", key, value)
	}

	s.envFileMu.Lock()
	defer s.envFileMu.Unlock()
	projects.SetRuntimeGlobalEnv(memoryVars, summary.Unavailable)

	envRoot := acfs.Root{Path: projectsDirectory}
	existing, readErr := envRoot.ReadFile(ctx, "/"+projects.GlobalEnvFileName)
	if (readErr == nil && string(existing) == builder.String()) || (errors.Is(readErr, fs.ErrNotExist) && len(diskVars) == 0) {
		return nil
	}

	mode := kitfs.FilePerm
	if entry, statErr := envRoot.Stat(ctx, "/"+projects.GlobalEnvFileName, acfs.StatOptions{}); statErr == nil {
		mode = os.FileMode(entry.UnixMode).Perm()
	}
	writeErr := envRoot.Write(ctx, "/"+projects.GlobalEnvFileName, []byte(builder.String()), acfs.WriteOptions{Mode: mode})
	if errors.Is(writeErr, syscall.EBUSY) {
		writeErr = envRoot.Write(ctx, "/"+projects.GlobalEnvFileName, []byte(builder.String()), acfs.WriteOptions{
			Mode:    mode,
			InPlace: true,
		})
	}
	if errors.Is(writeErr, syscall.EROFS) {
		slog.WarnContext(ctx, "Skipping global variables file because the projects directory is read-only", "path", envPath, "count", len(diskVars))
		return nil
	}
	if writeErr != nil {
		return fmt.Errorf("failed to write global variables file: %w", writeErr)
	}

	slog.DebugContext(ctx, "Synchronized global variables file",
		"path", envPath,
		"count", len(diskVars),
		"inMemoryCount", len(memoryVars))

	return nil
}

func (s *VariableService) importRemoteLegacyVarsOnce(ctx context.Context, envID string) error {
	flag := globalVariablesImportedKVPrefix + envID
	imported, err := s.kvService.GetTyped(ctx, flag, false, strconv.ParseBool)
	if err != nil {
		return err
	}
	if imported {
		return nil
	}

	var out struct {
		Data    []types.EnvVariable `json:"data"`
		Success bool                `json:"success"`
	}
	if proxyEnvironmentJSONErr := s.environments.ProxyJSONRequest(ctx, envID, http.MethodGet, agentVariablesPath, nil, &out); proxyEnvironmentJSONErr != nil {
		return proxyEnvironmentJSONErr
	}

	return s.importVariables(ctx, out.Data, envID)
}

func (s *VariableService) importVariables(ctx context.Context, vars []types.EnvVariable, envID string) error {
	var imported []string
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		//exhaustruct:enforce
		created, err := tx.CreateKVEntryIfAbsent(ctx, database.CreateKVEntryIfAbsentParams{
			Key:   globalVariablesImportedKVPrefix + envID,
			Value: "true",
			Now:   time.Now().UTC(),
		})
		if err != nil {
			return fmt.Errorf("failed to record the legacy variable import: %w", err)
		}
		if created == 0 {
			s.variableRevision.Add(1)
			return nil
		}
		if len(vars) == 0 {
			return nil
		}
		names := make([]string, 0, len(vars))
		for _, entry := range vars {
			names = append(names, strings.TrimSpace(entry.Key))
		}
		slices.Sort(names)
		for _, name := range names {
			if lockErr := s.lockKey(ctx, tx, name); lockErr != nil {
				return lockErr
			}
		}
		keys, err := tx.ListGlobalVariableKeysForEnvironment(ctx, envID)
		if err != nil {
			return fmt.Errorf("failed to load global variables: %w", err)
		}
		covered := make(map[string]bool, len(keys))
		for _, key := range keys {
			covered[key] = true
		}
		for _, entry := range vars {
			key := strings.TrimSpace(entry.Key)
			if key == "" || covered[key] || !projects.EnvKeyPattern.MatchString(key) {
				continue
			}
			id := uuid.New().String()
			now := time.Now()
			//exhaustruct:enforce
			if err = tx.CreateGlobalVariable(ctx, database.CreateGlobalVariableParams{
				ID:                   id,
				CreatedAt:            now,
				UpdatedAt:            new(now.UTC()),
				Key:                  key,
				Value:                entry.Value,
				IsSecret:             false,
				AllEnvironments:      false,
				InjectIntoContainers: !entry.NoInject,
			}); err != nil {
				return fmt.Errorf("failed to import legacy variable %q: %w", key, err)
			}
			if err = addVariableEnvironments(ctx, tx, id, []string{envID}); err != nil {
				return fmt.Errorf("failed to import legacy variable %q: %w", key, err)
			}
			covered[key] = true
			imported = append(imported, key)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(imported) > 0 {
		s.variableRevision.Add(1)
		slog.InfoContext(ctx, "Imported legacy global variables", "keys", imported, "environmentId", envID)
	}
	return nil
}

func (s *VariableService) loadVariables(ctx context.Context) ([]database.ListGlobalVariablesRow, error) {
	variables, err := s.db.ListGlobalVariables(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to load global variables: %w", err)
	}
	slices.SortFunc(variables, func(a, b database.ListGlobalVariablesRow) int {
		return cmp.Or(a.GlobalVariable.CreatedAt.Compare(b.GlobalVariable.CreatedAt), strings.Compare(a.GlobalVariable.Key, b.GlobalVariable.Key))
	})
	return variables, nil
}

func (s *VariableService) lockKey(ctx context.Context, tx *database.Queries, key string) error {
	if s.db.Name() != "postgres" {
		return nil
	}
	if err := tx.LockGlobalVariableKey(ctx, key); err != nil {
		return fmt.Errorf("failed to lock global variable name: %w", err)
	}
	return nil
}

func (s *VariableService) claimKey(ctx context.Context, tx *database.Queries, variable database.GlobalVariable, envIDs []string) error {
	if err := s.lockKey(ctx, tx, variable.Key); err != nil {
		return err
	}
	//exhaustruct:enforce
	taken, err := tx.HasGlobalVariableConflict(ctx, database.HasGlobalVariableConflictParams{
		Key:             variable.Key,
		ID:              variable.ID,
		AllEnvironments: variable.AllEnvironments,
		EnvironmentIds:  envIDs,
	})
	if err != nil {
		return fmt.Errorf("failed to check for conflicting variables: %w", err)
	}
	if taken {
		return common.Classify(common.ErrGlobalVariableConflict, fmt.Errorf("a variable named %q already exists for an overlapping agent scope", variable.Key))
	}
	return nil
}

func addVariableEnvironments(ctx context.Context, tx *database.Queries, id string, envIDs []string) error {
	rows := make([]database.CreateGlobalVariableEnvironmentParams, len(envIDs))
	for i, envID := range envIDs {
		//exhaustruct:enforce
		rows[i] = database.CreateGlobalVariableEnvironmentParams{GlobalVariableID: id, EnvironmentID: envID}
	}
	if err := tx.InsertRows(ctx, (*database.Queries).CreateGlobalVariableEnvironment, rows); err != nil {
		return fmt.Errorf("failed to set global variable scope: %w", err)
	}
	return nil
}

func wrapVariableMutationError(err error) error {
	if err == nil || errors.Is(err, common.ErrGlobalVariableConflict) || errors.Is(err, common.ErrGlobalVariableNotFound) || errors.Is(err, common.ErrValidation) {
		return err
	}
	return fmt.Errorf("failed to update global variables: %w", err)
}

func globalVariableToDTO(variable database.GlobalVariable, envIDs []string) types.GlobalVariable {
	value := kit.Ternary(variable.IsSecret, "", variable.Value)
	return types.GlobalVariable{ //exhaustruct:enforce
		ID:                   variable.ID,
		Key:                  variable.Key,
		Value:                value,
		IsSecret:             variable.IsSecret,
		AllEnvironments:      variable.AllEnvironments,
		InjectIntoContainers: variable.InjectIntoContainers,
		EnvironmentIDs:       envIDs,
		CreatedAt:            variable.CreatedAt,
		UpdatedAt:            variable.UpdatedAt,
	}
}
