package plugin

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"sync"
	"weak"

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
		PublicRoutes          []string  `json:"publicRoutes,omitzero"`
		Replaces              []string  `json:"replaces,omitempty"`
		AllowRoles            bool      `json:"allowRoles"`
		Disabled              bool      `json:"disabled,omitzero"`
		Sync                  bool      `json:"sync,omitzero"`
	}
	delivery struct {
		ID      string         `json:"id"`
		Archive []byte         `json:"archive"`
		Options installOptions `json:"options"`
	}
	storedDelivery struct {
		file    *os.File
		body    *[]byte
		shared  weak.Pointer[[]byte]
		options installOptions
		size    int
		mu      sync.Mutex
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
	case !s.manager && opts.Disabled:
		return s.disableAgentCopy(ctx, pkg)
	case !s.manager:
		b, err = s.stage(pkg.Archive, id, nil)
	case opts.Sync && prior.delivery == nil:
		return errUnavailable
	case opts.Sync && !prior.info.Enabled:
		return nil
	case opts.SHA256 != "" && prior.info.ID != "" && (prior.info.Version == "" || prior.info.Version == opts.Version):
		return common.Classify(common.ErrConflict, errors.New("plugin ID already in use, refresh the store"))
	case opts.SHA256 != "" && opts.RegistryURL == "":
		b = s.uploads[id]
		if b.ID != id || b.digest() != opts.SHA256 {
			return errPackageChanged
		}
	case opts.SHA256 != "":
		b, err = s.download(ctx, id, opts)
	case prior.info.Enabled && prior.delivery != nil:
		return s.reload(ctx, id)
	case prior.info.Available:
		b, err = s.localBundle(id)
	default:
		return errUnavailable
	}
	if err != nil {
		return err
	}
	if prior.info.ID != "" && (!s.manager || opts.SHA256 != "") {
		return s.replace(ctx, b, opts)
	}
	return s.activate(ctx, b, opts)
}

func (s *Service) replace(ctx context.Context, b bundle, opts installOptions) error {
	id := b.ID
	old, err := s.localBundle(id)
	switch {
	case !s.manager && err == nil && old.digest() == b.digest():
		return s.activate(ctx, b, opts)
	case !s.manager && old.digest() != b.digest() && !slices.Contains(opts.Replaces, old.digest()):
		return errDifferentPackage
	case !s.manager && err != nil && old.fullDigest == "":
		return errDifferentPackage
	case s.manager && err != nil:
		return err
	}
	_, doc, err := readConfig[pluginSettings]()
	if err != nil {
		return err
	}
	existing := doc.Plugins[id]
	replaces := existing.Replaces
	if digest := s.lookup(id).digest; s.manager && !slices.Contains(replaces, digest) {
		replaces = append(replaces, digest)
	}
	//exhaustruct:enforce
	settings := pluginSettings{
		BackgroundPermissions: existing.BackgroundPermissions,
		Config:                existing.Config,
		Permissions:           existing.Permissions,
		PublicRoutes:          existing.PublicRoutes,
		Replaces:              replaces,
		Distribute:            existing.Distribute,
		AllowRoles:            existing.AllowRoles,
		Enabled:               existing.Enabled,
	}
	var node yaml.Node
	if encodeErr := node.Dump(settings); encodeErr != nil {
		return encodeErr
	}
	if saveErr := updateConfig(func(doc *document[yaml.Node]) { doc.Plugins[id] = node }); saveErr != nil {
		return fmt.Errorf("save plugin settings: %w", saveErr)
	}
	if writeErr := s.write(b, true); writeErr != nil {
		return writeErr
	}
	err = s.activate(ctx, b, opts)
	if err == nil {
		replaced := filepath.Join(directory, replacedPrefix+id)
		if removeErr := os.RemoveAll(replaced); removeErr != nil {
			slog.WarnContext(ctx, "Old plugin files left behind after update", "pluginId", id, "path", replaced, "error", removeErr)
		}
		delete(s.uploads, id)
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	err = errors.Join(err, updateConfig(func(doc *document[yaml.Node]) { doc.Plugins[id] = node }), restoreReplaced(id))
	if settings.Enabled {
		err = errors.Join(err, s.start(ctx, old, settings, false))
	} else {
		err = errors.Join(err, s.replaceStopped(old, settings))
	}
	s.refreshSignInProvider(doc.SignInProvider)
	return err
}

// reload applies the settings file without a restart and retries stopped workers. Callers hold installMu.
// It never writes the file, which an admin may be editing.
func (s *Service) reload(ctx context.Context, id string) error {
	_, doc, err := readConfig[pluginSettings]()
	if err != nil {
		return err
	}
	defer s.refreshSignInProvider(doc.SignInProvider)
	settings, found := doc.Plugins[id]
	item := s.lookup(id)
	if !found || (!item.info.Available && !settings.Enabled) {
		return nil
	}
	available := item.liveInfo().Available
	if !s.manager && item.info.Available {
		// The manager controls state and grants, and restarts stopped agent copies.
		if !available {
			return nil
		}
		//exhaustruct:enforce
		settings = pluginSettings{
			BackgroundPermissions: item.info.BackgroundPermissions,
			Config:                settings.Config,
			Permissions:           settings.Permissions,
			PublicRoutes:          settings.PublicRoutes,
			Replaces:              settings.Replaces,
			Distribute:            settings.Distribute,
			AllowRoles:            settings.AllowRoles,
			Enabled:               item.info.Enabled,
		}
	}
	if s.manager && item.allowRoles && !settings.AllowRoles {
		if syncErr := s.syncRoles(ctx, id, nil, false); syncErr != nil {
			slog.WarnContext(ctx, "Cannot remove plugin roles", "pluginId", id, "error", syncErr)
		} else {
			//exhaustruct:enforce
			item = installed{
				rbac:       item.rbac,
				delivery:   item.delivery,
				config:     item.config,
				html:       item.html,
				digest:     item.digest,
				worker:     item.worker,
				info:       item.info,
				allowRoles: false,
			}
			s.mu.Lock()
			s.plugins[id] = item
			s.mu.Unlock()
		}
	}
	var rejected error
	if settings.Enabled && item.info.Available {
		if grantErr := (manifest{Permissions: item.info.Permissions, PublicRoutes: item.info.PublicRoutes}).checkGrants(settings); grantErr != nil {
			rejected = common.Classify(common.ErrValidation, grantErr)
			//exhaustruct:enforce
			settings = pluginSettings{
				BackgroundPermissions: settings.BackgroundPermissions,
				Config:                settings.Config,
				Permissions:           settings.Permissions,
				PublicRoutes:          settings.PublicRoutes,
				Replaces:              settings.Replaces,
				Distribute:            settings.Distribute,
				AllowRoles:            settings.AllowRoles,
				Enabled:               false,
			}
		}
	}
	if available && item.runsWith(settings) {
		return rejected
	}
	if !settings.Enabled {
		s.stopPlugin(ctx, item)
	}
	b, err := s.bundle(item)
	if err != nil {
		return err
	}
	if !settings.Enabled {
		return errors.Join(rejected, s.replaceStopped(b, settings))
	}
	if item.info.Available && (b.Version != item.info.Version || !slices.Equal(b.Permissions, item.info.Permissions)) {
		return errPackageChanged
	}
	return s.start(ctx, b, settings, false)
}

// bundle prefers the distributed package, so unreadable local files cannot keep stale grants or state on agents.
func (s *Service) bundle(p installed) (bundle, error) {
	if p.delivery == nil {
		return s.localBundle(p.info.ID)
	}
	body, err := p.delivery.read()
	if err != nil {
		return bundle{}, err
	}
	var pkg delivery
	if unmarshalErr := json.Unmarshal(*body, &pkg); unmarshalErr != nil {
		return bundle{}, unmarshalErr
	}
	return readArchive(pkg.Archive, p.info.ID)
}

func (s *Service) reloadAll(ctx context.Context) error {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	s.mu.RLock()
	ids := slices.Collect(maps.Keys(s.plugins))
	s.mu.RUnlock()
	var failures []error
	for _, id := range ids {
		if err := s.reload(ctx, id); err != nil {
			failures = append(failures, fmt.Errorf("reload %s: %w", id, err))
		}
	}
	return errors.Join(failures...)
}

func (s *Service) replaceStopped(b bundle, settings pluginSettings) error {
	id := b.ID
	prior := s.lookup(id)
	item, err := s.load(b, settings)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.plugins[id] = item
	s.mu.Unlock()
	if s.manager && len(prior.rbac.Permissions) > 0 {
		s.deps.Roles.UnregisterPluginPermissions(id)
	}
	return nil
}

// refreshSignInProvider applies the file's selection while that plugin is enabled. The file keeps it otherwise.
func (s *Service) refreshSignInProvider(selected string) {
	if !s.manager {
		return
	}
	if s.lookup(selected).hook(signInHook) == "" {
		selected = ""
	}
	if previous := kit.FromPtr(s.deps.Config.SignInProvider.Swap(&selected)); previous != selected {
		slog.WarnContext(s.deps.Context, "Plugin sign-in provider changed", "previous", previous, "pluginId", selected)
	}
}

func (s *Service) disableAgentCopy(ctx context.Context, pkg delivery) error {
	id := pkg.ID
	prior := s.lookup(id)
	if !prior.info.Enabled {
		return nil
	}
	// A different package installed locally under the same ID must keep running.
	b, err := readArchive(pkg.Archive, id)
	if err != nil {
		return common.Classify(common.ErrValidation, err)
	}
	if b.digest() != prior.digest && !slices.Contains(pkg.Options.Replaces, prior.digest) {
		return errDifferentPackage
	}
	// Stop before anything that can fail. The manager retries until the change is saved.
	s.stopPlugin(ctx, prior)
	_, doc, err := readConfig[pluginSettings]()
	if err != nil {
		return err
	}
	existing := doc.Plugins[id]
	//exhaustruct:enforce
	settings := pluginSettings{
		BackgroundPermissions: existing.BackgroundPermissions,
		Config:                existing.Config,
		Permissions:           existing.Permissions,
		PublicRoutes:          existing.PublicRoutes,
		Replaces:              existing.Replaces,
		Distribute:            existing.Distribute,
		AllowRoles:            existing.AllowRoles,
		Enabled:               false,
	}
	var node yaml.Node
	if encodeErr := node.Dump(settings); encodeErr != nil {
		return encodeErr
	}
	if saveErr := updateConfig(func(doc *document[yaml.Node]) { doc.Plugins[id] = node }); saveErr != nil {
		return fmt.Errorf("save plugin settings: %w", saveErr)
	}
	return s.replaceStopped(b, settings)
}

func (s *Service) activate(ctx context.Context, b bundle, opts installOptions) error {
	id := b.ID
	prior := s.lookup(id)
	if prior.info.Enabled && s.manager && opts.SHA256 == "" {
		opts = installOptions{
			Version:     prior.info.Version,
			Permissions: prior.info.Permissions,
		}
	}
	if (s.manager && !prior.info.Available) || b.Version != opts.Version || !slices.Equal(b.Permissions, opts.Permissions) {
		return errPackageChanged
	}
	if prior.info.Enabled && !s.manager && prior.digest == b.digest() && prior.liveInfo().Available && prior.hasGrants(opts.BackgroundPermissions) {
		return nil
	}
	_, doc, err := readConfig[pluginSettings]()
	if err != nil {
		return err
	}
	existing := doc.Plugins[id]
	background, allowRoles, publicRoutes := opts.BackgroundPermissions, opts.AllowRoles, opts.PublicRoutes
	if s.manager && prior.info.Enabled {
		allowRoles = existing.AllowRoles
		if opts.SHA256 == "" {
			background, publicRoutes = existing.BackgroundPermissions, existing.PublicRoutes
		}
	}
	settings := pluginSettings{
		Config:                existing.Config,
		Permissions:           opts.Permissions,
		PublicRoutes:          publicRoutes,
		Replaces:              existing.Replaces,
		AllowRoles:            s.manager && allowRoles,
		Distribute:            s.manager,
		Enabled:               true,
		BackgroundPermissions: background,
	}
	defer s.refreshSignInProvider(doc.SignInProvider)
	return s.start(ctx, b, settings, true)
}

func (s *Service) start(ctx context.Context, b bundle, settings pluginSettings, save bool) error {
	id := b.ID
	prior := s.lookup(id)
	item, err := s.load(b, settings)
	if err != nil {
		return common.Classify(common.ErrValidation, err)
	}
	var node yaml.Node
	if encodeErr := node.Dump(settings); encodeErr != nil {
		return encodeErr
	}
	apply := func() {
		s.mu.Lock()
		s.plugins[id] = item
		s.mu.Unlock()
	}
	if item.worker != prior.worker {
		// Revoked grants must end here and on agents even if the replacement cannot start.
		s.stopPlugin(ctx, prior)
		if prior.worker != nil {
			apply()
		}
		if launchErr := s.launch(ctx, item); launchErr != nil {
			return fmt.Errorf("launch plugin: %w", launchErr)
		}
	}
	if save {
		if saveErr := updateConfig(func(doc *document[yaml.Node]) { doc.Plugins[id] = node }); saveErr != nil {
			if item.worker != prior.worker {
				item.worker.stop()
			}
			return fmt.Errorf("save plugin settings: %w", saveErr)
		}
	}
	apply()
	if item.worker != prior.worker {
		updated := prior.digest != item.digest
		hooksErr := s.startHooks(ctx, item)
		if (updated && hooksErr == nil) || (!updated && prior.worker == nil) {
			if s.manager {
				s.deps.Roles.UnregisterPluginPermissions(id)
			}
			s.registerRoles(item, settings, save && prior.worker == nil)
		}
		return hooksErr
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
		return s.deliver(ctx, envID, id)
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
func (b bundle) delivery(ctx context.Context, options installOptions) (*storedDelivery, error) {
	data, err := b.files.Archive()
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(delivery{
		ID:      b.ID,
		Options: options,
		Archive: data,
	})
	if err != nil {
		return nil, err
	}
	file, err := os.CreateTemp("", "arcane-plugin-*")
	if err == nil {
		if err = os.Remove(file.Name()); err == nil {
			_, err = file.Write(body)
		}
		if err != nil {
			_ = file.Close()
			_ = os.Remove(file.Name())
		}
	}
	if err != nil {
		slog.WarnContext(ctx, "Plugin package stays in memory because it cannot be stored on disk", "pluginId", b.ID, "error", err)
		return &storedDelivery{body: &body, options: options}, nil
	}
	return &storedDelivery{
		file:    file,
		shared:  weak.Make(&body),
		options: options,
		size:    len(body),
	}, nil
}

func (d *storedDelivery) read() (*[]byte, error) {
	if d.body != nil {
		return d.body, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if body := d.shared.Value(); body != nil {
		return body, nil
	}
	body := new(make([]byte, d.size))
	if _, err := d.file.ReadAt(*body, 0); err != nil {
		return nil, fmt.Errorf("read stored plugin package: %w", err)
	}
	d.shared = weak.Make(body)
	return body, nil
}

// deliver repeats when settings change during a transfer, so an agent never keeps an outdated state.
func (s *Service) deliver(ctx context.Context, envID, id string) error {
	for {
		item := s.lookup(id)
		if item.delivery == nil {
			return nil
		}
		body, err := item.delivery.read()
		if err != nil {
			return err
		}
		var out types.ApiResponse[types.PluginInfo]
		err = s.deps.Environments.ProxyJSONRequest(ctx, envID, http.MethodPut, agentPlugins, *body, &out)
		runtime.KeepAlive(body)
		if err != nil {
			return err
		}
		if !item.matches(out.Data) {
			return errors.New("agent did not apply the requested plugin state")
		}
		if s.lookup(id).matches(out.Data) {
			return nil
		}
	}
}

func (p installed) matches(remote types.PluginInfo) bool {
	if !p.info.Enabled {
		return !remote.Enabled
	}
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
	if !p.info.Enabled || !settings.Enabled {
		return p.info.Enabled == settings.Enabled
	}
	return p.hasGrants(settings.BackgroundPermissions) && slices.Equal(p.info.ApprovedRoutes, settings.PublicRoutes) && reflect.DeepEqual(p.config, settings.Config)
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
	if err := s.reloadAll(ctx); err != nil {
		failures = append(failures, err)
	}
	s.mu.RLock()
	var ids []string
	for id, item := range s.plugins {
		if _, blocked := doc.PendingRemovals[id]; !blocked && item.delivery != nil {
			ids = append(ids, id)
		}
	}
	s.mu.RUnlock()
	if len(ids) == 0 {
		return errors.Join(failures...)
	}
	var remote types.ApiResponse[[]types.PluginInfo]
	if err := s.deps.Environments.ProxyJSONRequest(ctx, envID, http.MethodGet, agentPlugins, nil, &remote); err != nil {
		return err
	}
	for _, id := range ids {
		var current types.PluginInfo
		if index := slices.IndexFunc(remote.Data, func(p types.PluginInfo) bool { return p.ID == id }); index >= 0 {
			current = remote.Data[index]
		}
		if s.lookup(id).matches(current) {
			continue
		}
		if err := s.deliver(ctx, envID, id); err != nil {
			failures = append(failures, fmt.Errorf("sync %s: %w", id, err))
		}
	}
	return errors.Join(failures...)
}

func (s *Service) setSignInProvider(id string) error {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	if id != "" && s.lookup(id).hook(signInHook) == "" {
		return errUnavailable
	}
	if err := updateConfig(func(doc *document[yaml.Node]) { doc.SignInProvider = id }); err != nil {
		return fmt.Errorf("save sign-in provider: %w", err)
	}
	s.refreshSignInProvider(id)
	return nil
}
