package provider

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	kit "kit.getarcane.app"
	"kit.getarcane.app/cache"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/sys/crypto"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/scheduler/schedule"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/projects"
	"getarcane.dev/arcane/v3/pkg/providers"
	"getarcane.dev/arcane/v3/resources"
	"getarcane.dev/types/v3"
)

type (
	Service struct {
		db         *database.DB
		engine     *providers.Engine
		entries    *cache.Cache[string, []types.EnvVariable]
		failures   *cache.Cache[string, error]
		reschedule func(ctx context.Context, id, refreshInterval string)
		fetchLocks concurrency.KeyedMutex
	}

	ServiceParams struct {
		DB           *database.DB
		HTTPClient   *http.Client
		DockerClient providers.DockerClientFunc
		Reschedule   func(ctx context.Context, id, refreshInterval string)
	}

	WriteRequest struct {
		Permissions *authz.PermissionSet
		Submitted   map[string]bool
		Input       types.ProviderInput
	}

	TestRequest struct {
		Permissions *authz.PermissionSet
		Submitted   map[string]bool
		Input       types.ProviderTestInput
	}

	providerConfig struct {
		inputs      map[string]string
		credentials map[string]string
		presetID    string
		path        string
		keyPrefix   string
		definition  types.ProviderDefinition
	}
)

const (
	presetsDir = "providers"
	// Background syncs wait this long before retrying a failed provider; Refresh and saves retry at once.
	fetchRetryDelay = 2 * time.Minute
)

var (
	ErrProviderNotFound       = common.Classify(common.ErrNotFound, errors.New("provider not found"))
	ErrProviderConflict       = common.Classify(common.ErrConflict, errors.New("a provider with this name already exists"))
	ErrProviderNameRequired   = common.Classify(common.ErrValidation, &types.FieldError{Field: "name", Err: errors.New("name is required")})
	ErrDefinitionChangeDenied = common.Classify(common.ErrForbidden, fmt.Errorf("testing a saved provider with changed settings requires %s", authz.PermVariablesProvidersUpdate))
	ErrUnsavedTestDenied      = common.Classify(common.ErrForbidden, fmt.Errorf("testing an unsaved provider requires %s", authz.PermVariablesProvidersCreate))
	ErrContainerKindDenied    = common.Classify(common.ErrForbidden, fmt.Errorf("container providers require %s on the local agent", authz.PermContainersCreate))
	providerScope             = environmentInternal.ScopeTable[Provider]{
		Table:       "provider_environments",
		OwnerColumn: "provider_id",
	}
)

func NewService(p ServiceParams) *Service {
	return &Service{
		db: p.DB,
		engine: providers.NewEngine(providers.EngineConfig{
			HTTPClient:   p.HTTPClient,
			DockerClient: p.DockerClient,
		}),
		entries:    &cache.Cache[string, []types.EnvVariable]{},
		failures:   &cache.Cache[string, error]{},
		reschedule: p.Reschedule,
	}
}

func (s *Service) Presets() ([]types.ProviderPreset, error) {
	return providers.LoadPresets(resources.FS, presetsDir)
}

func (s *Service) ValidateDefinition(source string) (types.ProviderDefinition, error) {
	definition, err := providers.ParseDefinition([]byte(source))
	if err != nil {
		return types.ProviderDefinition{}, common.Classify(common.ErrValidation, err)
	}
	return definition, nil
}

func (s *Service) List(ctx context.Context) ([]types.Provider, error) {
	records, err := providerScope.List(ctx, s.db, "created_at, id")
	if err != nil {
		return nil, fmt.Errorf("failed to list providers: %w", err)
	}
	presets, err := s.Presets()
	if err != nil {
		return nil, err
	}
	result := make([]types.Provider, 0, len(records))
	for _, record := range records {
		dto, dtoErr := toDTO(record, presets)
		if dtoErr != nil {
			return nil, dtoErr
		}
		result = append(result, dto)
	}
	return result, nil
}

func (s *Service) Get(ctx context.Context, id string) (types.Provider, error) {
	record, err := providerScope.Load(ctx, s.db, id, ErrProviderNotFound)
	if err != nil {
		return types.Provider{}, err
	}
	presets, err := s.Presets()
	if err != nil {
		return types.Provider{}, err
	}
	return toDTO(record, presets)
}

func (s *Service) Create(ctx context.Context, req WriteRequest) (types.Provider, error) {
	name := strings.TrimSpace(req.Input.Name)
	if name == "" {
		return types.Provider{}, ErrProviderNameRequired
	}
	config, err := s.mergeConfig(providerConfig{}, req.Input, req.Submitted)
	if err != nil {
		return types.Provider{}, err
	}
	if authErr := authorizeContainerKind(config.definition.Kind, req.Permissions); authErr != nil {
		return types.Provider{}, authErr
	}
	envIDs, err := environmentInternal.NormalizeScope(ctx, s.db, environmentInternal.Scope{
		AllEnvironments: req.Input.AllEnvironments,
		EnvironmentIDs:  req.Input.EnvironmentIDs,
	})
	if err != nil {
		return types.Provider{}, err
	}
	refreshInterval, err := normalizeRefreshInterval(req.Input.RefreshInterval)
	if err != nil {
		return types.Provider{}, err
	}
	definition, credentials, err := encodeConfig(config)
	if err != nil {
		return types.Provider{}, err
	}

	record := Provider{
		Name:                 name,
		Kind:                 config.definition.Kind,
		PresetID:             config.presetID,
		Definition:           definition,
		Inputs:               config.inputs,
		Credentials:          credentials,
		Path:                 config.path,
		KeyPrefix:            config.keyPrefix,
		RefreshInterval:      refreshInterval,
		LastKeys:             []string{},
		AllEnvironments:      len(envIDs) == 0,
		InjectIntoContainers: req.Input.InjectIntoContainers,
		Enabled:              !req.Submitted["enabled"] || req.Input.Enabled,
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if createErr := tx.Omit("Environments").Create(&record).Error; createErr != nil {
			if database.IsDuplicateKeyError(tx, createErr) {
				return ErrProviderConflict
			}
			return fmt.Errorf("failed to create provider: %w", createErr)
		}
		return providerScope.Replace(tx, record.ID, envIDs)
	})
	if err != nil {
		return types.Provider{}, err
	}

	unlock, err := s.fetchLocks.LockContext(ctx, record.ID)
	if err != nil {
		return types.Provider{}, err
	}
	defer unlock()
	s.reschedule(ctx, record.ID, kit.Ternary(record.Enabled, refreshInterval, ""))
	return s.refetch(ctx, record.ID, true)
}

func (s *Service) Update(ctx context.Context, id string, req WriteRequest) (types.Provider, error) {
	unlock, err := s.fetchLocks.LockContext(ctx, id)
	if err != nil {
		return types.Provider{}, err
	}
	defer unlock()

	record, err := providerScope.Load(ctx, s.db, id, ErrProviderNotFound)
	if err != nil {
		return types.Provider{}, err
	}
	base, err := configOf(record)
	if err != nil {
		return types.Provider{}, err
	}
	config, err := s.mergeConfig(base, req.Input, req.Submitted)
	if err != nil {
		return types.Provider{}, err
	}
	if authErr := authorizeContainerKind(config.definition.Kind, req.Permissions); authErr != nil {
		return types.Provider{}, authErr
	}
	name := kit.Ternary(req.Submitted["name"], strings.TrimSpace(req.Input.Name), record.Name)
	if name == "" {
		return types.Provider{}, ErrProviderNameRequired
	}
	envIDs, allEnvironments, err := environmentInternal.ResolveScope(ctx, s.db, environmentInternal.ScopeChange{
		Submitted: req.Submitted,
		Current:   record.Environments,
		Desired: environmentInternal.Scope{
			EnvironmentIDs:  req.Input.EnvironmentIDs,
			AllEnvironments: req.Input.AllEnvironments,
		},
		CurrentAll: record.AllEnvironments,
	})
	if err != nil {
		return types.Provider{}, err
	}
	refreshInterval, err := normalizeRefreshInterval(kit.Ternary(req.Submitted["refreshInterval"], req.Input.RefreshInterval, record.RefreshInterval))
	if err != nil {
		return types.Provider{}, err
	}
	definition, credentials, err := encodeConfig(config)
	if err != nil {
		return types.Provider{}, err
	}

	updated := Provider{ //exhaustruct:enforce
		BaseModel:            record.BaseModel,
		LastFetchedAt:        record.LastFetchedAt,
		Name:                 name,
		Kind:                 config.definition.Kind,
		PresetID:             config.presetID,
		Definition:           definition,
		Inputs:               config.inputs,
		Credentials:          credentials,
		Path:                 config.path,
		KeyPrefix:            config.keyPrefix,
		RefreshInterval:      refreshInterval,
		LastError:            record.LastError,
		Environments:         record.Environments,
		LastKeys:             kit.Ternary(record.LastKeys != nil, record.LastKeys, []string{}),
		LastKeyCount:         record.LastKeyCount,
		LastSkippedKeyCount:  record.LastSkippedKeyCount,
		AllEnvironments:      allEnvironments,
		InjectIntoContainers: kit.Ternary(req.Submitted["injectIntoContainers"], req.Input.InjectIntoContainers, record.InjectIntoContainers),
		Enabled:              kit.Ternary(req.Submitted["enabled"], req.Input.Enabled, record.Enabled),
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&Provider{}).Where("id = ?", id).Select("*").Omit("Environments").Updates(&updated)
		if result.Error != nil {
			if database.IsDuplicateKeyError(tx, result.Error) {
				return ErrProviderConflict
			}
			return fmt.Errorf("failed to update provider: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return ErrProviderNotFound
		}
		return providerScope.Replace(tx, id, envIDs)
	})
	if err != nil {
		return types.Provider{}, err
	}
	s.reschedule(ctx, id, kit.Ternary(updated.Enabled, refreshInterval, ""))
	if sameFetch(base, config) {
		return s.Get(ctx, id)
	}
	return s.refetch(ctx, id, true)
}

func (s *Service) Delete(ctx context.Context, id string) error {
	unlock, err := s.fetchLocks.LockContext(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()

	if deleteErr := providerScope.Delete(ctx, s.db, id, ErrProviderNotFound); deleteErr != nil {
		return deleteErr
	}
	s.reschedule(ctx, id, "")
	s.engine.ForgetProvider(id)
	s.entries.Delete(id)
	s.failures.Delete(id)
	return nil
}

func (s *Service) Refresh(ctx context.Context, id string) (types.Provider, error) {
	unlock, err := s.fetchLocks.LockContext(ctx, id)
	if err != nil {
		return types.Provider{}, err
	}
	defer unlock()
	return s.refetch(ctx, id, false)
}

// RefreshAll refetches every enabled provider without its own schedule; a provider that fails keeps its last values.
func (s *Service) RefreshAll(ctx context.Context) error {
	var ids []string
	if err := s.db.WithContext(ctx).Model(&Provider{}).Where("enabled = ? AND refresh_interval = ?", true, "").Order("created_at, id").Pluck("id", &ids).Error; err != nil {
		return fmt.Errorf("failed to load providers: %w", err)
	}
	var errs []error
	for _, id := range ids {
		if _, err := s.Refresh(ctx, id); err != nil && !errors.Is(err, ErrProviderNotFound) {
			errs = append(errs, err)
		}
	}
	for _, id := range kit.Unique(slices.Concat(s.entries.Keys(), s.failures.Keys())) {
		if slices.Contains(ids, id) {
			continue
		}
		unlock := s.fetchLocks.Lock(id)
		var count int64
		err := s.db.WithContext(ctx).Model(&Provider{}).Where("id = ?", id).Count(&count).Error
		if err == nil && count == 0 {
			s.engine.ForgetProvider(id)
			s.entries.Delete(id)
			s.failures.Delete(id)
		}
		unlock()
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to check provider: %w", err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) Test(ctx context.Context, req TestRequest) (types.ProviderTestResult, error) {
	id := strings.TrimSpace(req.Input.ID)
	base, err := s.testBase(ctx, id)
	if err != nil {
		return types.ProviderTestResult{}, err
	}
	config, err := s.mergeConfig(base, req.Input.ProviderInput, req.Submitted)
	if err != nil {
		return types.ProviderTestResult{}, err
	}
	if id == "" && !req.Permissions.Allows(authz.PermVariablesProvidersCreate, "") {
		return types.ProviderTestResult{}, ErrUnsavedTestDenied
	}
	if id != "" && !sameFetch(base, config) && !req.Permissions.Allows(authz.PermVariablesProvidersUpdate, "") {
		return types.ProviderTestResult{}, ErrDefinitionChangeDenied
	}
	if id == "" || !sameFetch(base, config) {
		if authErr := authorizeContainerKind(config.definition.Kind, req.Permissions); authErr != nil {
			return types.ProviderTestResult{}, authErr
		}
	}

	entries, skipped, err := s.fetchConfig(ctx, id, config)
	if err != nil {
		return types.ProviderTestResult{Error: err.Error()}, nil
	}
	keys := entryKeys(entries)
	return types.ProviderTestResult{ //exhaustruct:enforce
		Error:           "",
		Keys:            keys,
		KeyCount:        len(keys),
		SkippedKeyCount: skipped,
		Success:         true,
	}, nil
}

func (s *Service) testBase(ctx context.Context, id string) (providerConfig, error) {
	if id == "" {
		return providerConfig{}, nil
	}
	record, err := providerScope.Load(ctx, s.db, id, ErrProviderNotFound)
	if err != nil {
		return providerConfig{}, err
	}
	return configOf(record)
}

// EffectiveLayers returns the provider values for envID and the names of providers whose values could not be loaded.
func (s *Service) EffectiveLayers(ctx context.Context, envID string) ([][]types.EnvVariable, []string, error) {
	var records []Provider
	if err := s.db.WithContext(ctx).Select("id", "name").
		Where("enabled = ? AND (all_environments = ? OR id IN (?))", true, true, s.db.Table(providerScope.Table).Select(providerScope.OwnerColumn).Where("environment_id = ?", envID)).
		Order("created_at, id").
		Find(&records).Error; err != nil {
		return nil, nil, fmt.Errorf("failed to load providers: %w", err)
	}

	var global, scoped [][]types.EnvVariable
	var unavailable []string
	for _, record := range records {
		entries, allEnvironments, err := s.scopedEntries(ctx, record.ID, envID)
		if err != nil {
			slog.WarnContext(ctx, "Skipping provider without values", "providerId", record.ID, "error", err)
			unavailable = append(unavailable, record.Name)
			continue
		}
		if entries == nil {
			continue
		}
		if allEnvironments {
			global = append(global, entries)
		} else {
			scoped = append(scoped, entries)
		}
	}
	return append(global, scoped...), unavailable, nil
}

func (s *Service) refetch(ctx context.Context, id string, invalidate bool) (types.Provider, error) {
	record, err := providerScope.Load(ctx, s.db, id, ErrProviderNotFound)
	if err != nil {
		return types.Provider{}, err
	}
	if invalidate {
		s.engine.ForgetProvider(id)
		s.entries.Delete(id)
		if record.Enabled {
			// The save succeeded; fetch records provider failures in last_error for the returned item.
			_, _ = s.fetch(ctx, record)
		}
		return s.Get(ctx, id)
	}

	_, fetchErr := s.fetch(ctx, record)
	item, err := s.Get(ctx, id)
	if err != nil {
		return types.Provider{}, err
	}
	if fetchErr != nil {
		return item, common.Classify(common.ErrUnavailable, fmt.Errorf("failed to refresh provider %q: %w", record.Name, fetchErr))
	}
	return item, nil
}

func (s *Service) scopedEntries(ctx context.Context, id, envID string) ([]types.EnvVariable, bool, error) {
	unlock, err := s.fetchLocks.LockContext(ctx, id)
	if err != nil {
		return nil, false, err
	}
	defer unlock()

	var current Provider
	err = s.db.WithContext(ctx).
		Where("enabled = ? AND (all_environments = ? OR id IN (?))", true, true, s.db.Table(providerScope.Table).Select(providerScope.OwnerColumn).Where("environment_id = ?", envID)).
		First(&current, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("failed to load provider: %w", err)
	}
	entries, ok, _ := s.entries.Get(current.ID)
	if failErr, failed, _ := s.failures.Get(current.ID); !ok && failed {
		return nil, false, failErr
	}
	if !ok {
		if entries, err = s.fetch(context.WithoutCancel(ctx), current); err != nil {
			return nil, false, err
		}
	}

	result := make([]types.EnvVariable, 0, len(entries))
	for _, entry := range entries {
		result = append(result, types.EnvVariable{
			Key:      entry.Key,
			Value:    entry.Value,
			NoInject: !current.InjectIntoContainers,
			InMemory: true,
		})
	}
	return result, current.AllEnvironments, nil
}

func (s *Service) fetch(ctx context.Context, record Provider) ([]types.EnvVariable, error) {
	config, err := configOf(record)
	if err != nil {
		return nil, err
	}
	entries, skipped, err := s.fetchConfig(ctx, record.ID, config)
	status := map[string]any{"last_error": ""}
	if err != nil {
		status["last_error"] = err.Error()
		slog.WarnContext(ctx, "Provider fetch failed", "providerId", record.ID, "error", err)
	} else {
		keysJSON, marshalErr := json.Marshal(entryKeys(entries))
		if marshalErr != nil {
			return nil, fmt.Errorf("failed to encode provider keys: %w", marshalErr)
		}
		status = map[string]any{
			"last_error":             "",
			"last_fetched_at":        time.Now(),
			"last_keys":              string(keysJSON),
			"last_key_count":         len(entries),
			"last_skipped_key_count": skipped,
		}
	}
	if updateErr := s.db.WithContext(ctx).Model(&Provider{}).Where("id = ?", record.ID).UpdateColumns(status).Error; updateErr != nil {
		slog.WarnContext(ctx, "Failed to record provider fetch status", "providerId", record.ID, "error", updateErr)
	}
	if err != nil {
		s.failures.Set(cache.Entry[string, error]{
			Key:   record.ID,
			Value: err,
			TTL:   fetchRetryDelay,
		})
		return nil, err
	}
	s.failures.Delete(record.ID)
	s.entries.Set(cache.Entry[string, []types.EnvVariable]{
		Key:   record.ID,
		Value: entries,
	})
	return entries, nil
}

func (s *Service) fetchConfig(ctx context.Context, providerID string, config providerConfig) ([]types.EnvVariable, int, error) {
	entries, err := s.engine.Fetch(ctx, providers.Request{
		Definition:  config.definition,
		Inputs:      config.inputs,
		Credentials: config.credentials,
		ProviderID:  providerID,
		Path:        config.path,
	})
	if err != nil {
		return nil, 0, err
	}

	accepted := make([]types.EnvVariable, 0, len(entries))
	for _, entry := range entries {
		key := config.keyPrefix + entry.Key
		if entry.Key != "" && projects.EnvKeyPattern.MatchString(key) {
			accepted = append(accepted, types.EnvVariable{
				Key:   key,
				Value: entry.Value,
			})
		}
	}
	return accepted, len(entries) - len(accepted), nil
}

func (s *Service) mergeConfig(base providerConfig, input types.ProviderInput, submitted map[string]bool) (providerConfig, error) {
	definition := base.definition
	switch {
	case submitted["definition"] && strings.TrimSpace(input.Definition) != "":
		parsed, err := s.ValidateDefinition(input.Definition)
		if err != nil {
			return providerConfig{}, err
		}
		definition = parsed
	case submitted["presetId"] && strings.TrimSpace(input.PresetID) != "":
		presets, err := s.Presets()
		if err != nil {
			return providerConfig{}, err
		}
		index := slices.IndexFunc(presets, func(preset types.ProviderPreset) bool {
			return preset.Definition.ID == strings.TrimSpace(input.PresetID)
		})
		if index < 0 {
			return providerConfig{}, common.Classify(common.ErrValidation, &types.FieldError{Field: "presetId", Err: fmt.Errorf("unknown preset %q", input.PresetID)})
		}
		definition = presets[index].Definition
	}
	if definition.Kind == "" {
		return providerConfig{}, common.Classify(common.ErrValidation, &types.FieldError{Field: "definition", Err: errors.New("a presetId or definition is required")})
	}

	inputs := base.inputs
	if submitted["inputs"] {
		inputs = make(map[string]string, len(input.Inputs))
		for key, value := range input.Inputs {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				inputs[key] = trimmed
			}
		}
	}
	presetID := kit.Ternary(submitted["presetId"], strings.TrimSpace(input.PresetID), base.presetID)
	retargeted := presetID != base.presetID ||
		!sameDefinition(definition, base.definition) ||
		inputs[providers.BaseURLInput] != base.inputs[providers.BaseURLInput] ||
		(definition.Kind == providers.KindContainer && !maps.Equal(inputs, base.inputs))
	credentials := make(map[string]string, len(definition.Credentials))
	for _, field := range definition.Credentials {
		if stored, kept := base.credentials[field.Key]; kept && !retargeted {
			credentials[field.Key] = stored
		}
	}
	if submitted["credentials"] {
		for key, value := range input.Credentials {
			if value == "" {
				delete(credentials, key)
				continue
			}
			credentials[key] = value
		}
	}

	config := providerConfig{ //exhaustruct:enforce
		definition:  definition,
		inputs:      inputs,
		credentials: credentials,
		presetID:    presetID,
		path:        kit.Ternary(submitted["path"], strings.TrimSpace(input.Path), base.path),
		keyPrefix:   kit.Ternary(submitted["keyPrefix"], strings.TrimSpace(input.KeyPrefix), base.keyPrefix),
	}
	if err := providers.ValidateValues(providers.Request{
		Definition:  config.definition,
		Inputs:      config.inputs,
		Credentials: config.credentials,
		Path:        config.path,
	}); err != nil {
		return providerConfig{}, common.Classify(common.ErrValidation, err)
	}
	if config.keyPrefix != "" && !projects.EnvKeyPattern.MatchString(config.keyPrefix) {
		return providerConfig{}, common.Classify(common.ErrValidation, &types.FieldError{Field: "keyPrefix", Err: fmt.Errorf("invalid key prefix %q", config.keyPrefix)})
	}
	return config, nil
}

func normalizeRefreshInterval(value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", nil
	}
	normalized, err := schedule.Normalize(value, "refresh")
	if err != nil {
		return "", common.Classify(common.ErrValidation, &types.FieldError{Field: "refreshInterval", Err: err})
	}
	return normalized, nil
}

func configOf(record Provider) (providerConfig, error) {
	var definition types.ProviderDefinition
	if err := json.Unmarshal([]byte(record.Definition), &definition); err != nil {
		return providerConfig{}, fmt.Errorf("failed to decode provider definition: %w", err)
	}
	credentials := map[string]string{}
	if record.Credentials != "" {
		decrypted, decryptErr := crypto.Decrypt(record.Credentials)
		if decryptErr != nil {
			return providerConfig{}, fmt.Errorf("failed to decrypt provider credentials: %w", decryptErr)
		}
		if unmarshalErr := json.Unmarshal([]byte(decrypted), &credentials); unmarshalErr != nil {
			return providerConfig{}, fmt.Errorf("failed to decode provider credentials: %w", unmarshalErr)
		}
	}
	return providerConfig{ //exhaustruct:enforce
		definition:  definition,
		inputs:      record.Inputs,
		credentials: credentials,
		presetID:    record.PresetID,
		path:        record.Path,
		keyPrefix:   record.KeyPrefix,
	}, nil
}

func encodeConfig(config providerConfig) (string, string, error) {
	definition, err := json.Marshal(config.definition, json.Deterministic(true))
	if err != nil {
		return "", "", fmt.Errorf("failed to encode provider definition: %w", err)
	}
	if len(config.credentials) == 0 {
		return string(definition), "", nil
	}
	credentials, err := json.Marshal(config.credentials, json.Deterministic(true))
	if err != nil {
		return "", "", fmt.Errorf("failed to encode provider credentials: %w", err)
	}
	encrypted, err := crypto.Encrypt(string(credentials))
	if err != nil {
		return "", "", fmt.Errorf("failed to encrypt provider credentials: %w", err)
	}
	return string(definition), encrypted, nil
}

func authorizeContainerKind(kind string, permissions *authz.PermissionSet) error {
	if kind == providers.KindContainer && !permissions.Allows(authz.PermContainersCreate, "0") {
		return ErrContainerKindDenied
	}
	return nil
}

func withIcons(definition, icons types.ProviderDefinition) types.ProviderDefinition {
	return types.ProviderDefinition{ //exhaustruct:enforce
		ID:           definition.ID,
		Name:         definition.Name,
		Description:  definition.Description,
		Icon:         icons.Icon,
		IconLight:    icons.IconLight,
		IconDark:     icons.IconDark,
		Kind:         definition.Kind,
		Inputs:       definition.Inputs,
		Credentials:  definition.Credentials,
		Login:        definition.Login,
		Fetch:        definition.Fetch,
		Image:        definition.Image,
		Env:          definition.Env,
		Args:         definition.Args,
		Format:       definition.Format,
		Extract:      definition.Extract,
		Version:      definition.Version,
		PathRequired: definition.PathRequired,
	}
}

func sameDefinition(a, b types.ProviderDefinition) bool {
	encodedA, errA := json.Marshal(withIcons(a, b), json.Deterministic(true))
	encodedB, errB := json.Marshal(b, json.Deterministic(true))
	return errA == nil && errB == nil && bytes.Equal(encodedA, encodedB)
}

func sameFetch(a, b providerConfig) bool {
	return a.presetID == b.presetID &&
		sameDefinition(a.definition, b.definition) &&
		a.path == b.path &&
		a.keyPrefix == b.keyPrefix &&
		maps.Equal(a.inputs, b.inputs) &&
		maps.Equal(a.credentials, b.credentials)
}

func entryKeys(entries []types.EnvVariable) []string {
	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		keys = append(keys, entry.Key)
	}
	return keys
}

func toDTO(record Provider, presets []types.ProviderPreset) (types.Provider, error) {
	config, err := configOf(record)
	if err != nil {
		return types.Provider{}, err
	}
	definition := config.definition
	index := slices.IndexFunc(presets, func(preset types.ProviderPreset) bool {
		return preset.Definition.ID == record.PresetID
	})
	if index >= 0 && cmp.Or(definition.Icon, definition.IconLight, definition.IconDark) == "" {
		definition = withIcons(definition, presets[index].Definition)
	}
	return types.Provider{ //exhaustruct:enforce
		CreatedAt:            record.CreatedAt,
		UpdatedAt:            record.UpdatedAt,
		LastFetchedAt:        record.LastFetchedAt,
		ID:                   record.ID,
		Name:                 record.Name,
		Kind:                 record.Kind,
		PresetID:             record.PresetID,
		Definition:           definition,
		Inputs:               record.Inputs,
		CredentialKeys:       slices.Sorted(maps.Keys(config.credentials)),
		Path:                 record.Path,
		KeyPrefix:            record.KeyPrefix,
		RefreshInterval:      record.RefreshInterval,
		EnvironmentIDs:       environmentInternal.IDs(record.Environments),
		LastError:            record.LastError,
		LastKeys:             record.LastKeys,
		LastKeyCount:         record.LastKeyCount,
		LastSkippedKeyCount:  record.LastSkippedKeyCount,
		AllEnvironments:      record.AllEnvironments,
		InjectIntoContainers: record.InjectIntoContainers,
		Enabled:              record.Enabled,
	}, nil
}
