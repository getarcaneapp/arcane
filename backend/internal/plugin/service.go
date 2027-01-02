package plugin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"sync"

	"go.uber.org/fx"

	"kit.getarcane.app/concurrency"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/config"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	roleInternal "getarcane.dev/arcane/v3/internal/role"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
	"getarcane.dev/types/v3/plugin"
)

type (
	Params struct {
		fx.In
		Context      context.Context
		Lifecycle    fx.Lifecycle
		Config       *config.Config
		Environments *environmentInternal.EnvironmentService
		Scheduler    types.DynamicScheduler
		Activities   *activityInternal.ActivityService
		Events       *eventInternal.EventService
		Roles        *roleInternal.RoleService
		KV           *kvInternal.KVService
		HTTPClient   *http.Client
	}

	Service struct {
		deps Params

		client  *http.Client
		plugins map[string]installed
		api     *authz.OperationRecorder

		stops      map[string]func()
		uploads    map[string]bundle
		syncLocks  concurrency.KeyedMutex
		registries []types.PluginRegistry
		fleetMu    sync.RWMutex
		mu         sync.RWMutex
		storageMu  sync.RWMutex
		installMu  sync.Mutex
		manager    bool
	}

	installed struct {
		rbac     plugin.RBAC
		delivery *storedDelivery
		config   map[string]any
		html     string
		digest   string // Identifies the loaded package, even if its files change.
		worker   *process
		info     types.PluginInfo

		allowRoles bool
	}

	pluginRole struct {
		ID          string   `json:"id"`
		Permissions []string `json:"permissions"`
	}

	manifest plugin.Package
)

const (
	directory       = "data/plugins"
	replacedPrefix  = ".replaced-"
	currentPlatform = runtime.GOOS + "-" + runtime.GOARCH
)

var (
	errUnsupportedPlatform = errors.New("plugin does not include " + currentPlatform)
	validHook              = regexp.MustCompile(`^(auth\.signIn|lifecycle\.(start|stop)|event\.(\*|[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+)*)|action\.(before|after)\.(\*|[a-zA-Z0-9_-]+))$`)
	errDifferentPackage    = common.Classify(common.ErrConflict, errors.New("agent has a different package with this ID"))
	errPackageChanged      = common.Classify(common.ErrConflict, errors.New("plugin changed, review the package again"))
	errUnavailable         = common.Classify(common.ErrNotFound, errors.New("plugin is unavailable"))
)

func NewService(p Params) (*Service, error) {
	client, clientErr := httpx.NewSafeOutboundHTTPClient(&http.Client{Transport: p.HTTPClient.Transport}, nil)
	if clientErr != nil {
		return nil, fmt.Errorf("configure plugin registry client: %w", clientErr)
	}
	_, doc, err := readConfig[pluginSettings]()
	if err != nil {
		slog.ErrorContext(p.Context, "Plugins disabled due to invalid configuration", "error", err)
	}
	s := &Service{
		deps:       p,
		client:     client,
		plugins:    make(map[string]installed),
		stops:      make(map[string]func()),
		uploads:    make(map[string]bundle),
		manager:    !p.Config.AgentEnabled,
		registries: doc.registries(),
	}
	s.discover(doc.Plugins)
	if s.manager {
		if id := doc.SignInProvider; id != "" && doc.Plugins[id].Enabled {
			if s.plugins[id].hook(signInHook) == "" {
				slog.WarnContext(p.Context, "Sign-in provider unavailable", "pluginId", id)
			} else {
				p.Config.SignInProvider.Store(&id)
				slog.WarnContext(p.Context, "Plugin handles sign-in for unauthenticated visitors", "pluginId", id)
			}
		}
		p.Environments.RegisterResourceSync("plugins", s.syncEnvironment)
	}
	s.registerHooks()
	return s, nil
}

func (s *Service) discover(configured map[string]pluginSettings) {
	ctx := s.deps.Context
	for id, settings := range configured {
		replaced := filepath.Join(directory, replacedPrefix+id)
		if _, statErr := os.Lstat(replaced); !plugin.ValidID.MatchString(id) || statErr != nil {
			continue
		}
		b, err := s.localBundle(id)
		if err == nil {
			_, err = s.load(b, settings)
		}
		if err == nil {
			if removeErr := os.RemoveAll(replaced); removeErr != nil {
				slog.WarnContext(ctx, "Old plugin files left behind after update", "pluginId", id, "path", replaced, "error", removeErr)
			}
			continue
		}
		if restoreErr := restoreReplaced(id); restoreErr != nil {
			slog.ErrorContext(ctx, "Cannot restore plugin after an interrupted update", "pluginId", id, "error", restoreErr)
			continue
		}
		slog.WarnContext(ctx, "Restored plugin after an interrupted update", "pluginId", id)
	}
	entries, err := os.ReadDir(directory)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.ErrorContext(ctx, "Cannot read plugins directory", "error", err)
	}
	found := make(map[string]bool, len(entries))
	for id := range configured {
		found[id] = false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			found[entry.Name()] = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(found)) {
		if !plugin.ValidID.MatchString(id) {
			continue
		}
		settings := configured[id]
		var digest string
		if found[id] {
			b, loadErr := s.localBundle(id)
			digest = b.fullDigest
			if loadErr == nil {
				digest = b.digest()
				if !s.manager {
					if trimErr := b.trim(filepath.Join(directory, id)); trimErr != nil {
						slog.WarnContext(ctx, "Cannot remove plugin files for other platforms", "pluginId", id, "error", trimErr)
					}
				}
				//exhaustruct:enforce
				s.plugins[id], loadErr = s.load(bundle{
					files:      b.files,
					fullDigest: digest,
					manifest:   b.manifest,
				}, settings)
			}
			if loadErr == nil {
				if _, ok := configured[id]; ok {
					s.registerRoles(s.plugins[id], settings, false)
				}
				continue
			}
			slog.WarnContext(ctx, "Plugin unavailable", "pluginId", id, "error", loadErr)
		} else if settings.Enabled {
			slog.WarnContext(ctx, "Plugin directory missing", "pluginId", id)
		}
		s.plugins[id] = installed{info: types.PluginInfo{
			ID:          id,
			Name:        id,
			Enabled:     settings.Enabled,
			Distributed: settings.Distribute,
		}, digest: digest}
	}
}

func (s *Service) load(b bundle, settings pluginSettings) (installed, error) {
	m := b.manifest
	info := m.info(settings, "", "")
	digest := b.digest()
	prior := s.lookup(m.ID)
	var body *storedDelivery
	if s.manager && settings.Distribute {
		options := installOptions{
			Version:               m.Version,
			Permissions:           m.Permissions,
			BackgroundPermissions: settings.BackgroundPermissions,
			Replaces:              settings.Replaces,
			Disabled:              !settings.Enabled,
		}
		body = prior.delivery
		if body == nil || prior.digest != digest || !reflect.DeepEqual(body.options, options) {
			var err error
			body, err = b.delivery(s.deps.Context, options)
			if err != nil {
				return installed{}, err
			}
		}
	}
	if !settings.Enabled {
		return installed{info: info, delivery: body, digest: digest, allowRoles: settings.AllowRoles}, nil
	}
	if info.UnsupportedPlatform != "" {
		return installed{}, errUnsupportedPlatform
	}
	if err := m.checkGrants(settings); err != nil {
		return installed{}, err
	}
	worker := prior.worker
	// Running workers, jobs and event subscriptions keep the settings they started with.
	if worker == nil || worker.current.Load() == nil || prior.digest != digest || !prior.runsWith(settings) {
		worker = &process{dir: filepath.Join(directory, m.ID), target: currentPlatform, done: make(chan struct{})}
	}
	return installed{
		//exhaustruct:enforce
		info:       info,
		html:       string(b.files[m.Frontend.Entry]),
		digest:     digest,
		worker:     worker,
		config:     settings.Config,
		rbac:       m.RBAC,
		delivery:   body,
		allowRoles: settings.AllowRoles,
	}, nil
}

func (s *Service) lookup(id string) installed {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.plugins[id]
}

func (p installed) liveInfo() types.PluginInfo {
	//exhaustruct:enforce
	return types.PluginInfo{
		BackgroundPermissions: p.info.BackgroundPermissions,
		UnsupportedPlatform:   p.info.UnsupportedPlatform,
		RegistryURL:           p.info.RegistryURL,
		Activities:            p.info.Activities,
		Hooks:                 p.info.Hooks,
		HookOptions:           p.info.HookOptions,
		Form:                  p.info.Form,
		SHA256:                p.info.SHA256,
		RoleNames:             p.info.RoleNames,
		PublicRoutes:          p.info.PublicRoutes,
		ApprovedRoutes:        p.info.ApprovedRoutes,
		HTTP:                  p.info.HTTP,
		BackgroundChoices:     p.info.BackgroundChoices,
		ID:                    p.info.ID,
		Name:                  p.info.Name,
		Version:               p.info.Version,
		Description:           p.info.Description,
		Author:                p.info.Author,
		Title:                 p.info.Title,
		Icon:                  p.info.Icon,
		Permissions:           p.info.Permissions,
		Enabled:               p.info.Enabled,
		Available:             p.info.Available && (p.worker == nil || p.worker.current.Load() != nil),
		Worker:                p.info.Worker,
		Frontend:              p.info.Frontend,
		Distributed:           p.info.Distributed,
	}
}

func (s *Service) List() []types.PluginInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]types.PluginInfo, 0, len(s.plugins))
	for _, id := range slices.Sorted(maps.Keys(s.plugins)) {
		result = append(result, s.plugins[id].liveInfo())
	}
	return result
}

func (m manifest) info(settings pluginSettings, checksum, registryURL string) types.PluginInfo {
	var roleNames []string
	var unsupportedPlatform string
	if !slices.Contains(m.Targets, currentPlatform) {
		unsupportedPlatform = currentPlatform
	}
	for _, role := range m.RBAC.Roles {
		roleNames = append(roleNames, role.Name)
	}
	choices := m.Permissions
	if slices.Contains(m.Permissions, "*") {
		choices = authz.AllPermissions()
		for _, permission := range m.Permissions {
			if permission != "*" && !slices.Contains(choices, permission) {
				choices = append(choices, permission)
			}
		}
	}
	//exhaustruct:enforce
	return types.PluginInfo{
		BackgroundPermissions: settings.BackgroundPermissions,
		UnsupportedPlatform:   unsupportedPlatform,
		Hooks:                 m.Hooks,
		HookOptions:           m.HookOptions,
		Activities:            m.Activities,
		Worker:                m.Worker,
		RegistryURL:           registryURL,
		Form:                  m.Frontend.Form,
		ID:                    m.ID,
		Name:                  m.Name,
		Version:               m.Version,
		Description:           m.Description,
		Author:                m.Author,
		Title:                 cmp.Or(m.Frontend.Navigation.Title, m.Name),
		Icon:                  m.Frontend.Navigation.Icon,
		Permissions:           m.Permissions,
		Enabled:               settings.Enabled,
		SHA256:                checksum,
		Available:             true,
		Frontend:              m.Frontend.Entry != "" || m.Frontend.Form != nil,
		Distributed:           settings.Distribute,
		RoleNames:             roleNames,
		PublicRoutes:          m.PublicRoutes,
		ApprovedRoutes:        settings.PublicRoutes,
		HTTP:                  m.HTTP,
		BackgroundChoices:     choices,
	}
}
