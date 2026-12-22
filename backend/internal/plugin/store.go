package plugin

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"sync"

	"go.yaml.in/yaml/v4"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/types/v3"
	"getarcane.dev/types/v3/plugin"
)

type (
	installOptions struct {
		BackgroundPermissions *[]string `json:"backgroundPermissions,omitzero"`
		RegistryURL           string    `json:"registryUrl,omitempty"`
		Version               string    `json:"version"`
		SHA256                string    `json:"sha256,omitempty"`
		Permissions           []string  `json:"permissions"`
		AllowRoles            bool      `json:"allowRoles"`
	}
	delivery struct {
		ID      string         `json:"id"`
		Archive []byte         `json:"archive"`
		Options installOptions `json:"options"`
	}
)

const agentPlugins = "/api/agents/0/plugins"

func (s *Service) install(ctx context.Context, pkg delivery) error {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	id, opts := pkg.ID, pkg.Options
	prior := s.lookup(id)
	var b bundle
	var err error
	switch {
	case !plugin.ValidID.MatchString(id):
		return errUnavailable
	case !s.manager:
		b, err = s.stage(pkg.Archive, id, nil)
	case opts.SHA256 != "" && prior.info.ID != "":
		return common.Classify(common.ErrConflict, errors.New("plugin ID already in use, refresh the store"))
	case opts.SHA256 != "":
		b, err = s.download(ctx, id, opts)
	case prior.delivery != nil && prior.liveInfo().Available:
		return s.reload(ctx, id)
	case prior.info.Available:
		b, err = localBundle(id)
	default:
		return errUnavailable
	}
	if err != nil {
		return err
	}
	return s.activate(ctx, b, opts)
}

// reload applies edits to the settings file without a restart. Callers hold installMu.
func (s *Service) reload(ctx context.Context, id string) error {
	_, doc, err := readConfig[pluginSettings]()
	if err != nil {
		return err
	}
	settings, item := doc.Plugins[id], s.lookup(id)
	if item.delivery == nil || !settings.Enabled || item.runsWith(settings) {
		return nil
	}
	b, err := localBundle(id)
	if err != nil {
		return err
	}
	return s.activate(ctx, b, installOptions{})
}

func (s *Service) activate(ctx context.Context, b bundle, opts installOptions) error {
	id := b.ID
	prior := s.lookup(id)
	if prior.info.Enabled && s.manager {
		opts = installOptions{
			Version:     prior.info.Version,
			Permissions: prior.info.Permissions,
		}
	}
	if !prior.info.Available || b.Version != opts.Version || !slices.Equal(b.Permissions, opts.Permissions) {
		return common.Classify(common.ErrConflict, errors.New("plugin changed, review the package again"))
	}
	if prior.info.Enabled && !s.manager && prior.liveInfo().Available && prior.hasGrants(opts.BackgroundPermissions) {
		return nil
	}
	_, doc, err := readConfig[pluginSettings]()
	if err != nil {
		return err
	}
	existing := doc.Plugins[id]
	background := opts.BackgroundPermissions
	if s.manager {
		background = cmp.Or(background, existing.BackgroundPermissions)
	}
	settings := pluginSettings{
		Config:                existing.Config,
		Permissions:           opts.Permissions,
		AllowRoles:            s.manager && (opts.AllowRoles || existing.AllowRoles),
		Distribute:            s.manager,
		Enabled:               true,
		BackgroundPermissions: background,
	}
	item, err := s.load(b, settings)
	if err != nil {
		return common.Classify(common.ErrValidation, err)
	}
	var node yaml.Node
	if encodeErr := node.Dump(settings); encodeErr != nil {
		return encodeErr
	}
	if item.worker != prior.worker {
		// Stop first so revoked grants end even if the replacement cannot start.
		s.stopPlugin(ctx, prior)
		if launchErr := s.launch(ctx, item); launchErr != nil {
			return fmt.Errorf("launch plugin: %w", launchErr)
		}
	}
	if saveErr := updateConfig(func(doc *document[yaml.Node]) {
		doc.Plugins[id] = node
	}); saveErr != nil {
		if item.worker != prior.worker {
			item.worker.stop()
		}
		return fmt.Errorf("save plugin settings: %w", saveErr)
	}
	s.mu.Lock()
	s.plugins[id] = item
	s.mu.Unlock()
	if item.worker != prior.worker {
		if prior.worker == nil {
			s.registerRoles(item, settings)
		}
		return s.startHooks(ctx, item)
	}
	return nil
}

func (s *Service) distribute(ctx context.Context, id string, opts installOptions) ([]types.EnvironmentSyncStatus, error) {
	s.fleetMu.Lock()
	defer s.fleetMu.Unlock()
	ids, err := s.deps.Environments.ListEnabledRemoteEnvironmentIDs(ctx)
	if err != nil {
		return nil, err
	}
	if installErr := s.install(ctx, delivery{ID: id, Options: opts}); installErr != nil {
		return nil, installErr
	}
	item := s.lookup(id)
	_, doc, err := readConfig[pluginSettings]()
	if err != nil {
		return nil, err
	}
	return s.syncAgents(ctx, ids, func(envID string) error {
		if digest := doc.PendingRemovals[id].digestFor(envID); digest != "" {
			if removeErr := s.removeRemote(ctx, envID, id, digest); removeErr != nil {
				return removeErr
			}
		}
		return s.send(ctx, envID, item)
	}), nil
}

func (s *Service) syncAgents(ctx context.Context, ids []string, apply func(string) error) []types.EnvironmentSyncStatus {
	results := make([]types.EnvironmentSyncStatus, len(ids)+1)
	results[0] = types.EnvironmentSyncStatus{EnvironmentID: types.LocalDockerEnvironmentID, EnvironmentName: "Manager", Status: "synced"}
	var wg sync.WaitGroup
	for index, envID := range ids {
		wg.Go(func() {
			name := s.deps.Environments.ResolveEnvironmentName(ctx, envID)
			if syncErr := apply(envID); syncErr != nil {
				results[index+1] = types.EnvironmentSyncStatus{EnvironmentID: envID, EnvironmentName: name, Status: "error", Error: syncErr.Error()}
				return
			}
			results[index+1] = types.EnvironmentSyncStatus{EnvironmentID: envID, EnvironmentName: name, Status: "synced"}
		})
	}
	wg.Wait()
	return results
}

// Reconnects must receive the same code and grants that the manager activated.
func (b bundle) delivery(background *[]string) ([]byte, error) {
	data, err := b.files.Archive()
	if err != nil {
		return nil, err
	}
	return json.Marshal(delivery{
		ID: b.ID,
		Options: installOptions{
			Version:               b.Version,
			Permissions:           b.Permissions,
			BackgroundPermissions: background,
		},
		Archive: data,
	})
}

func (s *Service) send(ctx context.Context, envID string, item installed) error {
	var out types.ApiResponse[types.PluginInfo]
	if err := s.deps.Environments.ProxyJSONRequest(ctx, envID, http.MethodPut, agentPlugins, item.delivery, &out); err != nil {
		return err
	}
	if !item.matches(out.Data) {
		return errors.New("agent did not activate the requested plugin")
	}
	return nil
}

func (p installed) matches(remote types.PluginInfo) bool {
	return remote.Enabled && remote.Available && remote.ID == p.info.ID &&
		remote.Version == p.info.Version && slices.Equal(remote.Permissions, p.info.Permissions) &&
		p.hasGrants(remote.BackgroundPermissions)
}

// An empty grant list still enables hooks, so it differs from no background access.
func (p installed) hasGrants(background *[]string) bool {
	active := p.info.BackgroundPermissions
	return (active == nil) == (background == nil) && slices.Equal(kit.FromPtr(active), kit.FromPtr(background))
}

func (p installed) runsWith(settings pluginSettings) bool {
	return p.hasGrants(settings.BackgroundPermissions) && reflect.DeepEqual(p.config, settings.Config)
}

func (s *Service) syncEnvironment(ctx context.Context, envID string) error {
	// A second sync must not replay a removal after the replacement is installed.
	unlock, lockErr := s.syncLocks.LockContext(ctx, envID)
	if lockErr != nil {
		return lockErr
	}
	defer unlock()
	s.fleetMu.RLock()
	defer s.fleetMu.RUnlock()
	_, doc, configErr := readConfig[pluginSettings]()
	if configErr != nil {
		return configErr
	}
	var failures []error
	for id, removal := range doc.PendingRemovals {
		if digest := removal.digestFor(envID); digest != "" {
			if err := s.removeRemote(ctx, envID, id, digest); err != nil {
				failures = append(failures, fmt.Errorf("uninstall %s: %w", id, err))
				continue
			}
		}
		delete(doc.PendingRemovals, id)
	}
	s.installMu.Lock()
	for id := range doc.Plugins {
		if err := s.reload(ctx, id); err != nil {
			failures = append(failures, fmt.Errorf("reload %s: %w", id, err))
		}
	}
	s.installMu.Unlock()
	s.mu.RLock()
	var items []installed
	for _, item := range s.plugins {
		if _, blocked := doc.PendingRemovals[item.info.ID]; !blocked && item.delivery != nil {
			items = append(items, item)
		}
	}
	s.mu.RUnlock()
	if len(items) == 0 {
		return errors.Join(failures...)
	}
	var remote types.ApiResponse[[]types.PluginInfo]
	if err := s.deps.Environments.ProxyJSONRequest(ctx, envID, http.MethodGet, agentPlugins, nil, &remote); err != nil {
		return err
	}
	for _, item := range items {
		if slices.ContainsFunc(remote.Data, item.matches) {
			continue
		}
		if err := s.send(ctx, envID, item); err != nil {
			failures = append(failures, fmt.Errorf("sync %s: %w", item.info.ID, err))
		}
	}
	return errors.Join(failures...)
}

func (s *Service) setSignInProvider(ctx context.Context, id string) error {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	if id != "" && s.lookup(id).hook(signInHook) == "" {
		return errUnavailable
	}
	if err := updateConfig(func(doc *document[yaml.Node]) { doc.SignInProvider = id }); err != nil {
		return fmt.Errorf("save sign-in provider: %w", err)
	}
	s.deps.Config.SignInProvider.Store(&id)
	slog.WarnContext(ctx, "Plugin sign-in provider changed", "pluginId", id)
	return nil
}
