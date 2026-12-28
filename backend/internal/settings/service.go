package settings

import (
	"cmp"
	"context"
	"crypto/mldsa"
	"crypto/rand"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/fx"
	"go.yaml.in/yaml/v4"
	"gorm.io/gorm"

	kit "kit.getarcane.app"
	"kit.getarcane.app/acfs"
	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker"
	"kit.getarcane.app/normalization"
	"kit.getarcane.app/sys/crypto"
	"kit.getarcane.app/updater/labels"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	searchInternal "getarcane.dev/arcane/v3/internal/search"
	"getarcane.dev/arcane/v3/pkg/containerlabel"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/paths"
	"getarcane.dev/arcane/v3/pkg/validation"
	"getarcane.dev/types/v3"
)

type (
	Source string

	LockReason string

	// ContainerListChange turns an automation on or off for one container by editing its container list,
	// which skips the listed containers in exclude mode and acts only on them in include mode.
	ContainerListChange struct {
		ListKey       string
		ModeKey       string
		ContainerName string
		Enabled       bool
	}

	// ContainerSelection decides which containers an automation acts on. Listed holds the names from
	// the automation's container list, which excludes them or, with Include, is the list to act on.
	ContainerSelection struct {
		Listed  map[string]bool
		Label   string
		Include bool
	}

	snapshot struct {
		values  *Settings
		sources []Source
	}

	SettingsService struct {
		lifecycleCtx  context.Context
		db            *database.DB
		appConfig     *config.Config
		env           Env
		snapshot      atomic.Pointer[snapshot]
		effectsWake   chan struct{}
		effectsDone   chan struct{}
		changes       *concurrency.Signal[[]types.SettingUpdate]
		effects       []func()
		writes        sync.Mutex
		effectsMu     sync.Mutex
		QNAPDocker    atomic.Bool
		effectsClosed bool
	}

	SettingsSearchService struct {
		categories []types.Category
	}

	SettingsServiceParams struct {
		fx.In

		Ctx    context.Context
		DB     *database.DB
		Config *config.Config
		Env    Env
	}
)

const (
	browserSessionSigningKeySize  = 64
	minCiphertextBytes            = 28
	sensitiveSettingsEncryptedKey = "sensitiveSettingsEncrypted"

	// ContainerModeInclude makes an automation act only on listed or labelled containers. Any other
	// mode value, including the default "exclude", skips the listed containers instead.
	ContainerModeInclude = "include"

	SourceDefault Source = "default"
	SourceDB      Source = "db"
	SourceEnv     Source = "env"

	LockReasonEnv      LockReason = "env"
	LockReasonReadOnly LockReason = "readOnly"
)

var (
	dockerAPITimeoutHeirs = []string{
		"containerOperationTimeout",
		"imageOperationTimeout",
		"volumeOperationTimeout",
		"networkOperationTimeout",
		"swarmOperationTimeout",
		"projectOperationTimeout",
	}

	jobScheduleKeys = []string{
		"environmentHealthInterval",
		"eventCleanupInterval",
		"expiredSessionsCleanupInterval",
		"autoUpdateInterval",
		"dockerClientRefreshInterval",
		"pollingInterval",
		"scheduledPruneInterval",
		"vulnerabilityScanInterval",
		"imageAutoPatchInterval",
		"autoHealInterval",
	}
)

func NewSettingsService(p SettingsServiceParams) (*SettingsService, error) {
	svc := &SettingsService{
		db:           p.DB,
		appConfig:    p.Config,
		env:          p.Env,
		effectsWake:  make(chan struct{}, 1),
		effectsDone:  make(chan struct{}),
		lifecycleCtx: p.Ctx,
		changes:      concurrency.NewSignal[[]types.SettingUpdate](),
	}
	if len(p.Env) > 0 {
		slog.InfoContext(p.Ctx, "Loaded environment settings", "count", len(p.Env))
	}

	if _, err := EnsureInstanceID(p.Ctx, p.DB); err != nil {
		return nil, fmt.Errorf("failed to setup instance ID: %w", err)
	}
	if err := svc.LoadDatabaseSettings(p.Ctx); err != nil {
		return nil, fmt.Errorf("failed to load settings: %w", err)
	}

	go func() {
		defer close(svc.effectsDone)
		for {
			svc.effectsMu.Lock()
			if len(svc.effects) > 0 {
				effect := svc.effects[0]
				svc.effects[0] = nil
				svc.effects = svc.effects[1:]
				svc.effectsMu.Unlock()
				func() { defer concurrency.RecoverToError(nil, "settings effect"); effect() }()
				continue
			}
			closed := svc.effectsClosed
			svc.effectsMu.Unlock()
			if closed {
				return
			}
			select {
			case <-svc.effectsWake:
			case <-svc.lifecycleCtx.Done():
				svc.effectsMu.Lock()
				svc.effectsClosed = true
				svc.effectsMu.Unlock()
			}
		}
	}()
	return svc, nil
}

func (s *SettingsService) SubscribeSettingsChanges(keys []string, callback func([]types.SettingUpdate)) func() {
	if callback == nil || len(keys) == 0 {
		return func() {}
	}
	subscribed := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		subscribed[key] = struct{}{}
	}
	return s.changes.Subscribe(func(updates []types.SettingUpdate) {
		matching := make([]types.SettingUpdate, 0, len(updates))
		for _, update := range updates {
			if _, ok := subscribed[update.Key]; ok {
				matching = append(matching, update)
			}
		}
		if len(matching) > 0 {
			if err := s.enqueueEffect(func() { callback(matching) }); err != nil && s.lifecycleCtx.Err() == nil {
				slog.ErrorContext(s.lifecycleCtx, "Failed to queue settings change effects", "error", err)
			}
		}
	})
}

func (s *SettingsService) NotifySettingsChanges(ctx context.Context, keys ...string) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	updates := make([]types.SettingUpdate, 0, len(keys))
	cfg := s.GetSettingsConfig()
	for _, key := range keys {
		value, _, _, err := cfg.FieldByKey(key)
		if err != nil {
			return fmt.Errorf("load changed setting '%s': %w", key, err)
		}
		updates = append(updates, types.SettingUpdate{Key: key, Value: value})
	}
	s.publishSettingsChanges(updates)
	return nil
}

func (s *SettingsService) GetSettingsConfig() *Settings {
	current := s.snapshot.Load()
	if current == nil {
		panic("GetSettingsConfig called before Settings has been loaded")
	}

	return current.values
}

func (s *SettingsService) LoadDatabaseSettings(ctx context.Context) error {
	var stored []SettingVariable
	queryCtx, queryCancel := context.WithTimeout(ctx, 10*time.Second)
	defer queryCancel()
	if err := s.db.WithContext(queryCtx).Find(&stored).Error; err != nil {
		return fmt.Errorf("failed to load configuration from the database: %w", err)
	}

	fields, byKey := settingsFields()
	storedValues := make(map[string]string, len(stored))
	for _, setting := range stored {
		storedValues[setting.Key] = setting.Value
		if !byKey[setting.Key].isEncrypted || setting.Value == "" {
			continue
		}
		plain, decryptErr := crypto.Decrypt(setting.Value)
		switch {
		case decryptErr == nil:
			storedValues[setting.Key] = plain
		case looksLikeCiphertext(setting.Value, decryptErr):
			slog.WarnContext(ctx, "Failed to decrypt stored sensitive setting with the current encryption key", "key", setting.Key)
		}
	}

	values := DefaultSettingsConfig()
	sources := make([]Source, len(fields))
	rv := reflect.ValueOf(values).Elem()
	for _, field := range fields {
		storedValue, inDB := storedValues[field.key]
		envValue, inEnv := s.env[field.key]
		dbErr := validateValue(field, storedValue)
		if inDB && dbErr != nil {
			slog.WarnContext(ctx, "Ignoring invalid stored setting value; using default", "key", field.key, "error", dbErr)
		}
		switch {
		case inEnv && !field.isInternal:
			sources[field.position] = SourceEnv
			rv.Field(field.index).FieldByName("Value").SetString(envValue)
		case inDB && dbErr == nil:
			sources[field.position] = SourceDB
			rv.Field(field.index).FieldByName("Value").SetString(storedValue)
		default:
			sources[field.position] = SourceDefault
			// These calls used dockerApiTimeout before they got their own settings, so an env override still applies until they are set.
			if inherited, ok := s.env["dockerApiTimeout"]; ok && slices.Contains(dockerAPITimeoutHeirs, field.key) {
				rv.Field(field.index).FieldByName("Value").SetString(inherited)
			}
		}
	}

	if err := validateProjectsDirectoriesOverlap(ctx, values.ProjectsDirectories.Value, values.ProjectsDirectory.Value, values.TemplatesDirectory.Value); err != nil {
		return fmt.Errorf("invalid projects directories configuration: %w", err)
	}

	s.snapshot.Store(&snapshot{
		values:  values,
		sources: sources,
	})
	return nil
}

func DefaultSettingsConfig() *Settings {
	cfg := &Settings{}
	rv := reflect.ValueOf(cfg).Elem()
	fields, _ := settingsFields()
	for _, field := range fields {
		rv.Field(field.index).FieldByName("Value").SetString(field.defaultValue)
	}
	return cfg
}

func (s *SettingsService) IsConfigured(key string) bool {
	_, byKey := settingsFields()
	field, ok := byKey[key]
	return ok && s.snapshot.Load().sources[field.position] != SourceDefault
}

func (s *SettingsService) IsLocked(key string) (bool, LockReason) {
	_, byKey := settingsFields()
	field, ok := byKey[key]
	switch {
	case !ok || field.isInternal:
		return false, ""
	case s.snapshot.Load().sources[field.position] == SourceEnv:
		return true, LockReasonEnv
	case s.appConfig.UIConfigurationDisabled:
		return true, LockReasonReadOnly
	default:
		return false, ""
	}
}

func (s *SettingsService) UpdateSetting(ctx context.Context, key, value string) error {
	_, byKey := settingsFields()
	if err := validateValue(byKey[key], value); err != nil {
		return err
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	return s.persistSettings(ctx, []SettingVariable{{Key: key, Value: value}})
}

func (s *SettingsService) UpdateSettingWithChanges(ctx context.Context, key, value string, changes func(tx *gorm.DB) error) error {
	if s.appConfig.UIConfigurationDisabled {
		return common.Classify(common.ErrValidation, errors.New("this cannot be changed because UI configuration is disabled"))
	}
	_, byKey := settingsFields()
	if err := validateValue(byKey[key], value); err != nil {
		return err
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := changes(tx); err != nil {
			return err
		}
		if err := tx.Save(&SettingVariable{Key: key, Value: value}).Error; err != nil {
			return fmt.Errorf("failed to update setting %s: %w", key, err)
		}
		return nil
	}); err != nil {
		return err
	}

	if err := s.LoadDatabaseSettings(context.WithoutCancel(ctx)); err != nil {
		return fmt.Errorf("failed to refresh settings cache: %w", err)
	}
	return nil
}

func (s *SettingsService) UpdateSettingValues(ctx context.Context, updates []types.SettingUpdate) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	values, err := s.prepareUpdateValues(updates)
	if err != nil {
		return err
	}
	return s.persistSettings(ctx, values)
}

func (s *SettingsService) ValidateScope(scope SettingScope, updates types.SettingsUpdate) error {
	names := map[SettingScope]string{
		SettingScopeManager:        "manager",
		SettingScopeAuthentication: "authentication",
		SettingScopeEnvironment:    "agent",
	}
	_, byKey := settingsFields()
	for _, key := range slices.Sorted(maps.Keys(updates)) {
		if field, ok := byKey[key]; ok && !field.isInternal && field.scope != scope {
			return common.Classify(common.ErrValidation, &types.FieldError{
				Field: key,
				Err:   fmt.Errorf("%s belongs to the %s settings and cannot be updated through the %s settings", key, names[field.scope], names[scope]),
			})
		}
	}
	return nil
}

func (s *SettingsService) UpdateSettings(ctx context.Context, updates types.SettingsUpdate) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	_, byKey := settingsFields()
	fieldErr := func(key string, err error) error {
		return common.Classify(common.ErrValidation, &types.FieldError{Field: key, Err: err})
	}
	pending := make(map[string]string, len(updates))
	for _, key := range slices.Sorted(maps.Keys(updates)) {
		field, ok := byKey[key]
		switch {
		case !ok || field.isInternal:
			return fieldErr(key, fmt.Errorf("unknown setting %s", key))
		case slices.Contains(jobScheduleKeys, key):
			return fieldErr(key, fmt.Errorf("%s is a job schedule and must be updated through job schedules", key))
		case !field.isSensitive || updates[key] != redactionMask:
			pending[key] = updates[key]
		}
	}
	submittedValue := func(key string) *string {
		value, ok := pending[key]
		return kit.Ternary(ok, &value, nil)
	}

	cfg := s.GetSettingsConfig()
	effectiveValue := func(key string) string {
		if locked, reason := s.IsLocked(key); locked && reason == LockReasonEnv {
			current, _, _, _ := cfg.FieldByKey(key)
			return current
		}
		if value, ok := pending[key]; ok {
			return cmp.Or(value, byKey[key].defaultValue)
		}
		current, _, _, _ := cfg.FieldByKey(key)
		return current
	}
	projectsDir := kit.Ternary(pending["projectsDirectory"] != cfg.ProjectsDirectory.Value, pending["projectsDirectory"], "")
	projectsContainerDir, _, projectsDirIsMapping := strings.Cut(projectsDir, ":")
	swarmDir := kit.Ternary(pending["swarmStackSourcesDirectory"] != cfg.SwarmStackSourcesDirectory.Value, pending["swarmStackSourcesDirectory"], "")
	var trivyConfig map[string]any
	trivyConfigErr := yaml.Unmarshal([]byte(pending["trivyConfig"]), &trivyConfig)

	switch {
	case projectsDir != "" && !paths.IsWindowsDrivePath(projectsDir) && !strings.HasPrefix(projectsContainerDir, "/"):
		return fieldErr("projectsDirectory", errors.New(kit.Ternary(projectsDirIsMapping,
			"projectsDirectory mapping format: container path must be absolute",
			"projectsDirectory must be an absolute path starting with '/'")))
	case swarmDir != "" && !paths.IsWindowsDrivePath(swarmDir) && !strings.HasPrefix(swarmDir, "/"):
		return fieldErr("swarmStackSourcesDirectory", errors.New("swarmStackSourcesDirectory must be an absolute path"))
	case strings.TrimSpace(pending["trivyConfig"]) != "" && trivyConfigErr != nil:
		return fieldErr("trivyConfig", fmt.Errorf("trivyConfig must be a YAML mapping: %w", trivyConfigErr))
	case strings.TrimSpace(pending["trivyConfig"]) != "" && trivyConfig == nil:
		return fieldErr("trivyConfig", errors.New("trivyConfig must be a YAML mapping"))
	}

	if submittedValue("projectsDirectories") != nil || submittedValue("projectsDirectory") != nil || submittedValue("templatesDirectory") != nil {
		if err := validateProjectsDirectoriesOverlap(ctx, effectiveValue("projectsDirectories"), effectiveValue("projectsDirectory"), effectiveValue("templatesDirectory")); err != nil {
			return fieldErr("projectsDirectories", err)
		}
	}

	if projectsDir != "" {
		resolved, err := paths.GetProjectsDirectory(ctx, strings.TrimSpace(projectsDir))
		if err != nil {
			return fieldErr("projectsDirectory", fmt.Errorf("cannot use projects directory %q: %w", projectsDir, err))
		}
		if _, listErr := (acfs.Host{}).List(ctx, resolved); listErr != nil {
			return fieldErr("projectsDirectory", fmt.Errorf("cannot read projects directory %q: %w", resolved, listErr))
		}
	}

	normalizeTargetURL := func(value string) string {
		normalized, err := httpx.NormalizeBaseURL(value)
		if err != nil {
			return strings.TrimSpace(value)
		}
		return normalized
	}

	for _, target := range []struct {
		key    string
		name   string
		secret string
	}{
		{
			key:    "oidcIssuerUrl",
			name:   "OIDC issuer URL",
			secret: "oidcClientSecret",
		},
		{
			key:    "oidcAuthorizationEndpoint",
			name:   "OIDC authorization endpoint",
			secret: "oidcClientSecret",
		},
		{
			key:    "oidcTokenEndpoint",
			name:   "OIDC token endpoint",
			secret: "oidcClientSecret",
		},
		{
			key:    "oidcUserinfoEndpoint",
			name:   "OIDC userinfo endpoint",
			secret: "oidcClientSecret",
		},
		{
			key:    "oidcJwksEndpoint",
			name:   "OIDC JWKS endpoint",
			secret: "oidcClientSecret",
		},
		{
			key:    "oidcDeviceAuthorizationEndpoint",
			name:   "OIDC device authorization endpoint",
			secret: "oidcClientSecret",
		},
		{
			key:    "ldapUrl",
			name:   "LDAP URL",
			secret: "ldapBindPassword",
		},
	} {
		current, _, _, _ := cfg.FieldByKey(target.key)
		storedSecret, _, _, _ := cfg.FieldByKey(target.secret)
		if err := validation.ValidateCredentialTargetChange(
			target.name,
			current,
			submittedValue(target.key),
			normalizeTargetURL,
			map[string]bool{target.secret: storedSecret != ""},
			map[string]bool{target.secret: submittedValue(target.secret) != nil},
		); err != nil {
			return err
		}
	}

	for _, key := range []string{"authLocalEnabled", "oidcEnabled", "ldapEnabled"} {
		if submittedValue(key) != nil &&
			effectiveValue("authLocalEnabled") != "true" && effectiveValue("oidcEnabled") != "true" && effectiveValue("ldapEnabled") != "true" {
			return fieldErr(key, errors.New("local authentication, OIDC, and LDAP cannot all be disabled"))
		}
	}

	for _, required := range []struct {
		toggle string
		key    string
	}{
		{toggle: "oidcEnabled", key: "oidcClientId"},
		{toggle: "oidcEnabled", key: "oidcClientSecret"},
		{toggle: "oidcEnabled", key: "oidcIssuerUrl"},
		{toggle: "ldapEnabled", key: "ldapUrl"},
		{toggle: "ldapEnabled", key: "ldapBindDn"},
		{toggle: "ldapEnabled", key: "ldapBindPassword"},
		{toggle: "ldapEnabled", key: "ldapBase"},
		{toggle: "ldapEnabled", key: "ldapAttributeUserUniqueIdentifier"},
		{toggle: "ldapEnabled", key: "ldapAttributeUserUsername"},
	} {
		if effectiveValue(required.toggle) == "true" && strings.TrimSpace(effectiveValue(required.key)) == "" {
			return fieldErr(required.key, fmt.Errorf("%s is required when %s is on", required.key, required.toggle))
		}
	}

	if err := validation.ValidateCredentialTargetChange(
		"Trivy server URL",
		cfg.TrivyServerUrl.Value,
		submittedValue("trivyServerUrl"),
		normalizeTargetURL,
		map[string]bool{"trivyServerToken": cfg.TrivyServerToken.Value != ""},
		map[string]bool{"trivyServerToken": submittedValue("trivyServerToken") != nil},
	); err != nil {
		return err
	}

	submitted := make([]types.SettingUpdate, 0, len(pending))
	for _, key := range slices.Sorted(maps.Keys(pending)) {
		submitted = append(submitted, types.SettingUpdate{Key: key, Value: pending[key]})
	}
	valuesToUpdate, err := s.prepareUpdateValues(submitted)
	if err != nil {
		return err
	}

	if persistSettingsErr := s.persistSettings(ctx, valuesToUpdate); persistSettingsErr != nil {
		return persistSettingsErr
	}

	changes := make([]types.SettingUpdate, 0, len(valuesToUpdate))
	for _, value := range valuesToUpdate {
		changes = append(changes, types.SettingUpdate{Key: value.Key, Value: value.Value})
	}
	s.publishSettingsChanges(changes)
	return nil
}

func (s *SettingsService) publishSettingsChanges(updates []types.SettingUpdate) {
	safe := make([]types.SettingUpdate, 0, len(updates))
	cfg := s.GetSettingsConfig()
	for _, update := range updates {
		_, _, sensitive, err := cfg.FieldByKey(update.Key)
		if err != nil {
			slog.WarnContext(s.lifecycleCtx, "Skipping settings change notification for unknown key", "key", update.Key, "error", err)
			continue
		}
		if !sensitive {
			safe = append(safe, update)
		}
	}
	if len(safe) > 0 {
		s.changes.Publish(safe)
	}
}

func (s *SettingsService) prepareUpdateValues(updates []types.SettingUpdate) ([]SettingVariable, error) {
	cfg := s.GetSettingsConfig()
	_, byKey := settingsFields()
	valuesToUpdate := make([]SettingVariable, 0, len(updates))
	for _, update := range updates {
		field, ok := byKey[update.Key]
		if !ok {
			return nil, SettingKeyNotFoundError{field: update.Key}
		}
		if err := validateValue(field, update.Value); err != nil {
			return nil, err
		}
		if update.Key == "depotToken" && strings.TrimSpace(update.Value) == "" {
			continue
		}
		value := cmp.Or(update.Value, field.defaultValue)
		current, _, _, _ := cfg.FieldByKey(update.Key)
		if s.disabledByEngineDefault(update.Key) && !s.IsConfigured(update.Key) {
			current = "false"
		}
		// Saving a Git limit makes it agent-wide even when it equals the built-in default.
		gitLimit := update.Key == "gitSyncMaxFiles" || update.Key == "gitSyncMaxTotalSizeMb" || update.Key == "gitSyncMaxBinarySizeMb"
		if value == current && (!gitLimit || s.IsConfigured(update.Key)) {
			continue
		}
		locked, reason := s.IsLocked(update.Key)
		switch {
		case locked && reason == LockReasonEnv:
			return nil, common.Classify(common.ErrValidation, &types.FieldError{
				Field: update.Key,
				Err:   fmt.Errorf("%s is set by environment variable %s and cannot be changed", update.Key, field.envName),
			})
		case locked:
			return nil, common.Classify(common.ErrValidation, &types.FieldError{
				Field: update.Key,
				Err:   fmt.Errorf("%s cannot be changed because UI configuration is disabled", update.Key),
			})
		}
		if update.Key == "buildsDirectory" {
			if err := s.ValidateBuildsDirectory(value); err != nil {
				return nil, common.Classify(common.ErrValidation, &types.FieldError{Field: update.Key, Err: err})
			}
		}
		valuesToUpdate = append(valuesToUpdate, SettingVariable{Key: update.Key, Value: value})
	}

	return valuesToUpdate, nil
}

func (s *SettingsService) persistSettings(ctx context.Context, values []SettingVariable) error {
	_, byKey := settingsFields()
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, setting := range values {
			if setting.Key == "oidcProviderName" || setting.Key == "instanceName" {
				setting.Value = normalization.Text(setting.Value, normalization.TextOptions{Trim: true, NFC: true})
			}
			if byKey[setting.Key].isEncrypted && setting.Value != "" {
				encrypted, encryptErr := crypto.Encrypt(setting.Value)
				if encryptErr != nil {
					return fmt.Errorf("failed to encrypt setting %s: %w", setting.Key, encryptErr)
				}
				setting.Value = encrypted
			}
			if err := tx.Save(&setting).Error; err != nil {
				return fmt.Errorf("failed to update setting %s: %w", setting.Key, err)
			}
		}
		return nil
	}); err != nil {
		return err
	}

	if err := s.LoadDatabaseSettings(context.WithoutCancel(ctx)); err != nil {
		return fmt.Errorf("failed to refresh settings cache: %w", err)
	}
	return nil
}

func (s *SettingsService) PruneUnknownSettings(ctx context.Context) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	fields, _ := settingsFields()
	keys := make([]string, 0, len(fields)+1)
	for _, field := range fields {
		keys = append(keys, field.key)
	}
	keys = append(keys, "encryptionKey")

	result := s.db.WithContext(ctx).Where("key NOT IN ?", keys).Delete(&SettingVariable{})
	if result.Error != nil {
		return fmt.Errorf("failed to prune unknown settings: %w", result.Error)
	}
	if result.RowsAffected > 0 {
		slog.InfoContext(ctx, "Pruned unknown settings", "count", result.RowsAffected)
	}
	return nil
}

func (s *SettingsService) EncryptStoredSensitiveSettings(ctx context.Context) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	fields, _ := settingsFields()
	keys := make([]string, 0, len(fields))
	for _, field := range fields {
		if field.isEncrypted {
			keys = append(keys, field.key)
		}
	}

	encryptedCount := 0
	completed := false
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var marker SettingVariable
		if findErr := tx.Where("key = ?", sensitiveSettingsEncryptedKey).Limit(1).Find(&marker).Error; findErr != nil {
			return fmt.Errorf("load sensitive settings marker: %w", findErr)
		}
		if marker.Value == "true" {
			completed = true
			return nil
		}
		var stored []SettingVariable
		if findErr := tx.Where("key IN ? AND value <> ''", keys).Find(&stored).Error; findErr != nil {
			return fmt.Errorf("load sensitive settings: %w", findErr)
		}
		for _, setting := range stored {
			if _, decryptErr := crypto.Decrypt(setting.Value); decryptErr == nil {
				continue
			}
			encrypted, encryptErr := crypto.Encrypt(setting.Value)
			if encryptErr != nil {
				return fmt.Errorf("encrypt setting %s: %w", setting.Key, encryptErr)
			}
			if updateErr := tx.Model(&SettingVariable{}).Where("key = ?", setting.Key).Update("value", encrypted).Error; updateErr != nil {
				return fmt.Errorf("update setting %s: %w", setting.Key, updateErr)
			}
			encryptedCount++
		}
		if saveErr := tx.Save(&SettingVariable{Key: sensitiveSettingsEncryptedKey, Value: "true"}).Error; saveErr != nil {
			return fmt.Errorf("save sensitive settings marker: %w", saveErr)
		}
		return nil
	}); err != nil {
		return err
	}
	if completed {
		return nil
	}
	slog.InfoContext(ctx, "Encrypted stored sensitive settings", "count", encryptedCount)
	return s.LoadDatabaseSettings(context.WithoutCancel(ctx))
}

func looksLikeCiphertext(value string, decryptErr error) bool {
	_, isDecryptErr := errors.AsType[*crypto.DecryptError](decryptErr)
	decoded, decodeErr := base64.StdEncoding.DecodeString(value)
	return isDecryptErr && decodeErr == nil && len(decoded) >= minCiphertextBytes
}

func (s *SettingsService) SettingsSnapshot(visibility SettingVisibility, scopes ...SettingScope) types.SettingsSnapshot {
	current := s.snapshot.Load()
	values := reflect.ValueOf(current.values).Elem()
	fields, _ := settingsFields()
	states := make([]types.SettingState, 0, len(fields))
	for _, field := range fields {
		if (field.isInternal && !field.isPublic) || !fieldVisibleForSettingVisibility(field, visibility) || len(scopes) > 0 && !slices.Contains(scopes, field.scope) {
			continue
		}
		value := values.Field(field.index).FieldByName("Value").String()
		defaultValue := field.defaultValue
		if s.disabledByEngineDefault(field.key) {
			defaultValue = "false"
			if current.sources[field.position] == SourceDefault {
				value = defaultValue
			}
		}
		locked, reason := s.IsLocked(field.key)
		states = append(states, types.SettingState{
			Key:        field.key,
			Value:      kit.Ternary(field.isSensitive && value != "", redactionMask, value),
			Type:       field.valueType,
			Default:    defaultValue,
			Source:     string(current.sources[field.position]),
			Locked:     locked,
			LockReason: string(reason),
			Sensitive:  field.isSensitive,
			Scope:      string(field.scope),
			EnvName:    field.envName,
		})
	}
	return types.SettingsSnapshot{
		Settings: states,
		ReadOnly: s.appConfig.UIConfigurationDisabled,
	}
}

func (s *SettingsService) AggregateEnvironmentSettings(ctx context.Context) (types.SettingsSnapshot, error) {
	collection, err := httpx.CollectEnvironments[types.SettingsSnapshot](ctx, nil)
	if err != nil {
		return types.SettingsSnapshot{}, err
	}
	environments := make([]types.EnvironmentData[types.SettingsSnapshot], 0, len(collection.Results))
	for _, result := range collection.Results {
		environments = append(environments, types.EnvironmentData[types.SettingsSnapshot]{
			Environment: result.Environment,
			Data:        result.Value,
		})
	}
	return types.SettingsSnapshot{
		Environments:       environments,
		FailedEnvironments: collection.Failures,
	}, nil
}

func (s *SettingsService) settingValue[T any](ctx context.Context, key string, parse func(string) (T, error)) T {
	_, byKey := settingsFields()
	value, _, _, lookupErr := s.GetSettingsConfig().FieldByKey(key)
	parsed, parseErr := parse(value)
	if lookupErr == nil && parseErr == nil {
		return parsed
	}
	slog.WarnContext(ctx, "Failed to read setting; using default", "key", key, "error", errors.Join(lookupErr, parseErr))
	fallback, _ := parse(byKey[key].defaultValue)
	return fallback
}

func (s *SettingsService) GetBoolSetting(ctx context.Context, key string) bool {
	return s.settingValue(ctx, key, strconv.ParseBool)
}

func (s *SettingsService) GetIntSetting(ctx context.Context, key string) int {
	return s.settingValue(ctx, key, strconv.Atoi)
}

func (s *SettingsService) ProjectsDirectories() ([]types.ProjectsDirectoryEntry, error) {
	var entries []types.ProjectsDirectoryEntry
	if raw := strings.TrimSpace(s.GetSettingsConfig().ProjectsDirectories.Value); raw != "" {
		if err := json.Unmarshal([]byte(raw), &entries); err != nil {
			return nil, fmt.Errorf("decode additional projects directories: %w", err)
		}
	}
	return entries, nil
}

func (s *SettingsService) GetStringSetting(ctx context.Context, key string) string {
	return s.settingValue(ctx, key, func(value string) (string, error) {
		return value, nil
	})
}

func (s *SettingsService) SetBoolSetting(ctx context.Context, key string, value bool) error {
	return s.UpdateSetting(ctx, key, strconv.FormatBool(value))
}

func (s *SettingsService) SetIntSetting(ctx context.Context, key string, value int) error {
	return s.UpdateSetting(ctx, key, strconv.Itoa(value))
}

// SetContainerListed updates a container list for a container's automation setting. The mode is read
// under the same lock as the list, so a concurrent mode change cannot flip the entry's meaning.
func (s *SettingsService) SetContainerListed(ctx context.Context, change ContainerListChange) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	listed := change.Enabled == (s.GetStringSetting(ctx, change.ModeKey) == ContainerModeInclude)
	ordered := kit.Unique(kit.TrimNonEmpty(strings.Split(s.GetStringSetting(ctx, change.ListKey), ",")))
	if listed {
		ordered = kit.Unique(append(ordered, change.ContainerName))
	} else {
		ordered = slices.DeleteFunc(ordered, func(name string) bool { return name == change.ContainerName })
	}

	values, err := s.prepareUpdateValues([]types.SettingUpdate{{Key: change.ListKey, Value: strings.Join(ordered, ",")}})
	if err != nil {
		return err
	}
	return s.persistSettings(ctx, values)
}

// AutoUpdatePolicy returns which containers auto-update may install updates for. The
// updater=false label is checked separately because it also applies in exclude mode.
func (s *SettingsService) AutoUpdatePolicy(ctx context.Context) ContainerSelection {
	// One snapshot keeps the list and the mode from the same saved configuration.
	cfg := s.GetSettingsConfig()
	return ContainerSelection{
		Listed:  docker.ExcludedContainerNameSet(cfg.AutoUpdateExcludedContainers.Value),
		Label:   labels.LabelUpdater,
		Include: cfg.AutoUpdateMode.Value == ContainerModeInclude,
	}
}

// AutoHealPolicy returns which containers auto-heal may restart.
func (s *SettingsService) AutoHealPolicy(ctx context.Context) ContainerSelection {
	cfg := s.GetSettingsConfig()
	return ContainerSelection{
		Listed:  docker.ExcludedContainerNameSet(cfg.AutoHealExcludedContainers.Value),
		Label:   containerlabel.AutoHealLabel,
		Include: cfg.AutoHealMode.Value == ContainerModeInclude,
	}
}

// Allows reports whether the selection covers a container. In include mode the container must carry
// Label=true or be listed. In exclude mode every container that is not listed qualifies.
func (p ContainerSelection) Allows(containerLabels map[string]string, names []string) bool {
	// ContainerNameExcluded is a generic name-set lookup despite its name.
	listed := docker.ContainerNameExcluded(names, p.Listed)
	if p.Include {
		return listed || containerlabel.IsEnabled(containerLabels, p.Label)
	}
	return !listed
}

func (s *SettingsService) EnsureJwtSigningKey(ctx context.Context) (*mldsa.PrivateKey, error) {
	seed, err := s.ensureEncryptedKey(ctx, "jwtSigningKeySeed", mldsa.PrivateKeySize)
	if err != nil {
		return nil, err
	}
	key, err := mldsa.NewPrivateKey(mldsa.MLDSA87(), seed)
	if err != nil {
		return key, fmt.Errorf("failed to load jwt signing key: %w", err)
	}
	return key, nil
}

func (s *SettingsService) EnsureBrowserSessionSigningKey(ctx context.Context) ([]byte, error) {
	return s.ensureEncryptedKey(ctx, "browserSessionSigningKey", browserSessionSigningKeySize)
}

func (s *SettingsService) ensureEncryptedKey(ctx context.Context, keyName string, size int) ([]byte, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var generated []byte
	stored, err := ensureSettingValue(ctx, s.db, keyName, "signing key", func() (string, error) {
		generated = make([]byte, size)
		if _, genErr := rand.Read(generated); genErr != nil {
			return "", fmt.Errorf("failed to generate signing key: %w", genErr)
		}
		encrypted, encErr := crypto.Encrypt(base64.StdEncoding.EncodeToString(generated))
		if encErr != nil {
			return "", fmt.Errorf("failed to encrypt signing key: %w", encErr)
		}
		return encrypted, nil
	})
	if err != nil {
		return nil, err
	}
	if generated != nil {
		return generated, nil
	}

	decoded, err := crypto.Decrypt(stored)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt signing key: %w", err)
	}
	key, err := base64.StdEncoding.DecodeString(decoded)
	if err != nil {
		return nil, fmt.Errorf("failed to decode signing key: %w", err)
	}
	if len(key) != size {
		return nil, fmt.Errorf("invalid signing key length: got %d, want %d", len(key), size)
	}
	return key, nil
}

func (s *SettingsService) NormalizeProjectsDirectory(ctx context.Context) error {
	if envVal, ok := s.env["projectsDirectory"]; ok {
		slog.DebugContext(ctx, "Projects directory environment variable is set, skipping normalization", "value", envVal)
		return nil
	}
	return s.normalizeDirectorySetting(ctx, "projectsDirectory")
}

func (s *SettingsService) NormalizeBuildsDirectory(ctx context.Context) error {
	if envVal, ok := s.env["buildsDirectory"]; ok {
		slog.DebugContext(ctx, "Builds directory environment variable is set, skipping normalization", "value", envVal)
		return nil
	}
	return s.normalizeDirectorySetting(ctx, "buildsDirectory")
}

func (s *SettingsService) ValidateBuildsDirectory(root string) error {
	if !filepath.IsAbs(root) {
		return errors.New("builds directory must be an absolute path")
	}
	reserved := []string{"data"}
	if strings.HasPrefix(s.appConfig.DatabaseURL, "file:") {
		databasePath, err := kit.SQLitePathFromDSN(s.appConfig.DatabaseURL)
		if err != nil {
			return fmt.Errorf("failed to parse database URL: %w", err)
		}
		if databasePath != "" && !strings.HasPrefix(databasePath, ":memory:") {
			reserved = append(reserved, filepath.Dir(databasePath))
		}
	}
	resolvedRoot, err := resolveSymlinks(root)
	if err != nil {
		return fmt.Errorf("failed to resolve builds directory %q: %w", root, err)
	}
	for _, dataDirectory := range reserved {
		resolvedData, dataErr := resolveSymlinks(dataDirectory)
		if dataErr != nil {
			return fmt.Errorf("failed to resolve the Arcane data directory: %w", dataErr)
		}
		if paths.IsSafeSubdirectory(resolvedData, resolvedRoot) || paths.IsSafeSubdirectory(resolvedRoot, resolvedData) {
			return fmt.Errorf("builds directory %q overlaps the Arcane data directory", root)
		}
	}
	return nil
}

func (s *SettingsService) normalizeDirectorySetting(ctx context.Context, key string) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	var setting SettingVariable
	err := s.db.WithContext(ctx).Where("key = ?", key).First(&setting).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		slog.DebugContext(ctx, "No directory setting found, skipping normalization", "key", key)
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to load %s setting: %w", key, err)
	}

	value := strings.TrimSpace(setting.Value)
	isMapping := strings.Contains(value, ":") && (strings.HasPrefix(value, "/") || paths.IsWindowsDrivePath(value))
	if value == "" || filepath.IsAbs(value) || isMapping {
		slog.DebugContext(ctx, "Directory setting already normalized, custom, or empty, skipping", "key", key, "value", setting.Value)
		return nil
	}

	cwd, _ := os.Getwd()
	absPath, err := filepath.Abs(value)
	if err != nil {
		return fmt.Errorf("failed to resolve relative path to absolute: %w", err)
	}
	slog.InfoContext(ctx, "Normalizing directory setting from relative to absolute path", "key", key, "from", value, "to", absPath, "base", cwd)
	if persistSettingsErr := s.persistSettings(ctx, []SettingVariable{{Key: key, Value: absPath}}); persistSettingsErr != nil {
		return persistSettingsErr
	}
	slog.InfoContext(ctx, "Successfully normalized directory setting", "key", key)
	s.publishSettingsChanges([]types.SettingUpdate{{Key: key, Value: absPath}})
	return nil
}

func (s *SettingsService) enqueueEffect(effect func()) error {
	s.effectsMu.Lock()
	defer s.effectsMu.Unlock()
	if s.effectsClosed {
		return errors.New("settings effects stopped")
	}
	s.effects = append(s.effects, effect)
	select {
	case s.effectsWake <- struct{}{}:
	default:
	}
	return nil
}

func (s *SettingsService) Stop(ctx context.Context) error {
	s.writes.Lock()
	s.effectsMu.Lock()
	s.effectsClosed = true
	s.effectsMu.Unlock()
	s.writes.Unlock()
	select {
	case s.effectsWake <- struct{}{}:
	default:
	}
	select {
	case <-s.effectsDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *SettingsService) disabledByEngineDefault(key string) bool {
	return s.QNAPDocker.Load() && (key == types.FeatureDockerDiskUsageSettingKey || key == types.FeatureContainerStatsSettingKey)
}

func (s *SettingsService) IsFeatureEnabled(ctx context.Context, id types.FeatureID) bool {
	definition, ok := types.LookupFeature(id)
	if !ok {
		return false
	}
	if s.disabledByEngineDefault(definition.SettingKey) && !s.IsConfigured(definition.SettingKey) {
		return false
	}
	cfg := s.GetSettingsConfig()
	value, _, _, err := cfg.FieldByKey(definition.SettingKey)
	if err != nil || value == "" {
		return definition.DefaultEnabled
	}
	enabled, err := strconv.ParseBool(value)
	return kit.Ternary(err != nil, definition.DefaultEnabled, enabled)
}

func (s *SettingsService) RequireFeature(ctx context.Context, id types.FeatureID) error {
	if s.IsFeatureEnabled(ctx, id) {
		return nil
	}
	return fmt.Errorf("feature %s is disabled: %w", id, common.ErrFeatureDisabled)
}

func NewSettingsSearchService() *SettingsSearchService {
	return &SettingsSearchService{categories: searchInternal.BuildCategories[Settings]()}
}

func (s *SettingsSearchService) GetSettingsCategories() []types.Category {
	return s.categories
}
