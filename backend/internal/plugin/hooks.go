package plugin

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"go.uber.org/fx"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/internal/scheduler/schedule"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/types/v3"
	"getarcane.dev/types/v3/plugin"
)

const (
	signInHook     = "auth.signIn"
	rolesPrefix    = "plugin-roles:"
	maxHookSeconds = 1800
)

func reserved(hooks map[string]string, method string) bool {
	for name, value := range hooks {
		if name == method || name == "schedule."+method || (!strings.HasPrefix(name, "ui.") && value == method) {
			return true
		}
	}
	return false
}

func (p installed) hook(name string) string {
	if p.worker == nil || (name != signInHook && p.info.BackgroundPermissions == nil) {
		return ""
	}
	hooks := p.info.Hooks
	if method, scheduled := strings.CutPrefix(name, "schedule."); scheduled {
		return method
	}
	return hooks[p.matchHook(name)]
}

// matchHook falls back to the wildcard hook that covers the name.
func (p installed) matchHook(name string) string {
	switch {
	case p.info.Hooks[name] != "":
		return name
	case strings.HasPrefix(name, "event."):
		return "event.*"
	case strings.HasPrefix(name, "action."):
		return name[:strings.LastIndexByte(name, '.')] + ".*"
	default:
		return name
	}
}

// Only the explicitly selected manager plugin receives this private input.
func (s *Service) SignIn(ctx context.Context, meta types.SessionMeta) (types.AuthLogin, error) {
	id := kit.FromPtr(s.deps.Config.SignInProvider.Load())
	if id == "" {
		return types.AuthLogin{}, errUnavailable
	}
	secret, _, _ := kit.LookupEnvOrFile("ARCANE_PLUGIN_" + strings.ToUpper(id) + "_SECRET")
	result, err := s.runHook(ctx, s.lookup(id), signInHook, map[string]any{"ip": meta.IPAddress, "userAgent": meta.UserAgent, "secret": secret})
	if err != nil {
		return types.AuthLogin{}, err
	}
	username, _ := result["username"].(string)
	password, _ := result["password"].(string)
	if username == "" || password == "" || kit.FromPtr(s.deps.Config.SignInProvider.Load()) != id {
		return types.AuthLogin{}, errUnavailable
	}
	return types.AuthLogin{Username: username, Password: password}, nil
}

func (m manifest) checkGrants(settings pluginSettings) error {
	for _, permission := range m.Permissions {
		if !slices.Contains(settings.Permissions, "*") && !slices.Contains(settings.Permissions, permission) {
			return fmt.Errorf("ungranted permission %q", permission)
		}
	}
	for _, permission := range kit.FromPtr(settings.BackgroundPermissions) {
		if !authz.IsKnownPermission(permission) || (!slices.Contains(m.Permissions, "*") && !slices.Contains(m.Permissions, permission)) {
			return fmt.Errorf("invalid background permission %q", permission)
		}
	}
	for _, route := range settings.PublicRoutes {
		if !slices.Contains(m.PublicRoutes, route) {
			return fmt.Errorf("invalid public route %q", route)
		}
	}
	return nil
}

func (m manifest) validateHooks() error {
	for method, title := range m.Activities {
		if !plugin.ValidID.MatchString(method) || reserved(m.Hooks, method) || strings.TrimSpace(title) == "" || len(title) > 128 {
			return fmt.Errorf("invalid activity %q", method)
		}
	}
	for name, value := range m.Hooks {
		if strings.HasPrefix(name, "ui.") {
			continue
		}
		if method, ok := strings.CutPrefix(name, "schedule."); ok {
			if !plugin.ValidID.MatchString(method) {
				return fmt.Errorf("invalid job method %q", method)
			}
			if _, err := schedule.Normalize(value, method); err != nil {
				return err
			}
			continue
		}
		if !plugin.ValidID.MatchString(value) || !validHook.MatchString(name) {
			return fmt.Errorf("invalid plugin hook %q", name)
		}
	}
	for name, option := range m.HookOptions {
		action := strings.HasPrefix(name, "action.")
		adjustable := action || strings.HasPrefix(name, "event.") || strings.HasPrefix(name, "schedule.")
		if m.Hooks[name] == "" || !adjustable || option.TimeoutSeconds < 0 || option.TimeoutSeconds > maxHookSeconds || (option.Body && !action) {
			return fmt.Errorf("invalid options for hook %q", name)
		}
	}
	for _, method := range m.RBAC.Permissions {
		if !plugin.ValidID.MatchString(method) || reserved(m.Hooks, method) {
			return fmt.Errorf("invalid permission method %q", method)
		}
	}
	for _, role := range m.RBAC.Roles {
		for _, permission := range role.Permissions {
			// The wildcard covers Arcane's own permissions, not those of other plugins.
			wildcard := slices.Contains(m.Permissions, "*") && slices.Contains(authz.AllPermissions(), permission)
			if !wildcard && !slices.Contains(m.RBAC.Permissions, permission) && (!authz.IsKnownPermission(permission) || !slices.Contains(m.Permissions, permission)) {
				return fmt.Errorf("undeclared role permission %q", permission)
			}
		}
	}
	return m.validateFrontend()
}

func (m manifest) validateFrontend() error {
	for name, value := range m.Hooks {
		target, ui := strings.CutPrefix(name, "ui.")
		if !ui {
			continue
		}
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("UI hook %q requires a title", name)
		}
		resource, method, direct := strings.Cut(target, ".actions.")
		if direct && slices.Contains([]string{"project", "container", "image", "network", "volume"}, resource) {
			if !plugin.ValidID.MatchString(method) || reserved(m.Hooks, method) {
				return fmt.Errorf("invalid action %q", name)
			}
			continue
		}
		if target == "app" && m.Frontend.Entry != "" {
			continue
		}
		if !slices.Contains([]string{"sidebar", "dashboard.widget", "container.tab", "container.actions"}, target) || (m.Frontend.Entry == "" && m.Frontend.Form == nil) {
			return fmt.Errorf("unknown UI hook or missing frontend for %q", name)
		}
	}

	if form := m.Frontend.Form; form != nil {
		if m.Frontend.Entry != "" || !plugin.ValidID.MatchString(form.Method) || form.Submit == "" || reserved(m.Hooks, form.Method) {
			return errors.New("frontend.form requires a backend command and submit label, and cannot be combined with frontend.entry")
		}
		fields := map[string]bool{}
		for _, field := range form.Fields {
			if !plugin.ValidID.MatchString(field.Key) || fields[field.Key] || field.Label == "" || (field.Type != "text" && field.Type != "number") {
				return fmt.Errorf("invalid or duplicate form field %q", field.Key)
			}
			fields[field.Key] = true
		}
	}
	return nil
}

func (s *Service) registerHooks() {
	s.deps.Lifecycle.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			s.installMu.Lock()
			defer s.installMu.Unlock()
			for _, p := range s.plugins {
				if p.worker == nil {
					continue
				}
				if err := s.launch(ctx, p); err != nil {
					slog.ErrorContext(ctx, "Cannot launch plugin", "pluginId", p.info.ID, "error", err)
					continue
				}
				if err := s.startHooks(ctx, p); err != nil {
					slog.ErrorContext(ctx, "Cannot start plugin", "pluginId", p.info.ID, "error", err)
				}
			}
			go s.watchSettings()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			s.installMu.Lock()
			defer s.installMu.Unlock()
			for _, p := range s.plugins {
				s.stopPlugin(ctx, p)
			}
			return nil
		},
	})
}

// Edits must apply even when no agent is online to trigger a sync.
func (s *Service) watchSettings() {
	ctx := s.deps.Context
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.reloadAll(ctx); err != nil {
				slog.WarnContext(ctx, "Cannot apply plugin settings", "error", err)
			}
		}
	}
}

func (s *Service) stopPlugin(ctx context.Context, p installed) {
	if p.worker == nil {
		return
	}
	id := p.info.ID
	if stop := s.stops[id]; stop != nil {
		stop()
		delete(s.stops, id)
	}
	if p.info.BackgroundPermissions != nil {
		for name := range p.info.Hooks {
			if method, ok := strings.CutPrefix(name, "schedule."); ok {
				s.deps.Scheduler.RemoveJob(ctx, "plugin-"+id+"."+method)
			}
		}
	}
	_, _ = s.runHook(ctx, p, "lifecycle.stop", nil)
	p.worker.stop()
}

func (s *Service) registerRoles(p installed, settings pluginSettings, install bool) {
	if !s.manager || (p.worker == nil && settings.AllowRoles) {
		return
	}
	id := p.info.ID
	if len(p.rbac.Permissions) > 0 {
		s.deps.Roles.RegisterPluginPermissions(id, p.info.Name, p.rbac.Permissions)
	}
	var declared map[string][]string
	if settings.AllowRoles {
		declared = make(map[string][]string, len(p.rbac.Roles))
		for _, role := range p.rbac.Roles {
			grants := []string{authz.PermPluginsExecute}
			for _, permission := range role.Permissions {
				if slices.Contains(p.rbac.Permissions, permission) {
					permission = "plugin:" + id + ":" + permission
				}
				grants = append(grants, permission)
			}
			slices.Sort(grants)
			declared[role.Name] = grants
		}
	}
	if err := s.syncRoles(s.deps.Context, id, declared, install); err != nil {
		slog.WarnContext(s.deps.Context, "Cannot sync plugin roles", "pluginId", id, "error", err)
	}
}

func (s *Service) syncRoles(ctx context.Context, id string, declared map[string][]string, install bool) error {
	key := rolesPrefix + id
	roles, err := s.deps.KV.GetTyped(ctx, key, nil, func(raw string) (map[string]pluginRole, error) {
		var saved map[string]pluginRole
		parseErr := json.Unmarshal([]byte(raw), &saved)
		return saved, parseErr
	})
	if err != nil {
		return err
	}
	if roles == nil {
		roles = make(map[string]pluginRole, len(declared))
		install = true
	}
	var failures []error
	for name, owned := range roles {
		if _, ok := declared[name]; ok {
			continue
		}
		if deleteErr := s.deps.Roles.DeleteRole(ctx, owned.ID); deleteErr != nil && !errors.Is(deleteErr, common.ErrRoleNotFound) {
			failures = append(failures, fmt.Errorf("delete role %q: %w", name, deleteErr))
			continue
		}
		delete(roles, name)
	}
	for name, grants := range declared {
		owned := roles[name]
		role, roleErr := s.deps.Roles.GetRole(ctx, owned.ID)
		switch {
		case roleErr == nil && slices.Equal(owned.Permissions, grants):
			continue
		case roleErr == nil:
			role, roleErr = s.deps.Roles.UpdateRole(ctx, role.ID, role.Name, role.Description, grants)
		case !errors.Is(roleErr, common.ErrRoleNotFound):
		case install, owned.ID == "":
			role, roleErr = s.deps.Roles.CreateRole(ctx, id+" / "+name, nil, grants)
		default:
			continue
		}
		if roleErr != nil {
			failures = append(failures, fmt.Errorf("sync role %q: %w", name, roleErr))
			continue
		}
		//exhaustruct:enforce
		roles[name] = pluginRole{ID: role.ID, Permissions: grants}
	}
	if declared == nil && len(roles) == 0 {
		return errors.Join(append(failures, s.deps.KV.Delete(ctx, key))...)
	}
	data, err := json.Marshal(roles)
	if err != nil {
		return err
	}
	return errors.Join(append(failures, s.deps.KV.Set(ctx, key, string(data)))...)
}

func (s *Service) startHooks(ctx context.Context, p installed) error {
	if p.info.BackgroundPermissions == nil {
		return nil
	}
	id := p.info.ID
	_, _ = s.runHook(ctx, p, "lifecycle.start", nil)
	var events bool
	for name, spec := range p.info.Hooks {
		if strings.HasPrefix(name, "event.") {
			events = true
			continue
		}
		method, ok := strings.CutPrefix(name, "schedule.")
		if !ok {
			continue
		}
		if err := s.deps.Scheduler.AddJob(ctx, &types.GenericJob{
			JobName:    "plugin-" + id + "." + method,
			ScheduleFn: func(context.Context) string { return spec },
			RunFn: func(ctx context.Context) (types.SchedulerOutcome, error) {
				if _, err := s.runHook(ctx, p, name, nil); err != nil {
					return types.SchedulerOutcome{}, err
				}
				return types.SchedulerOutcome{Status: types.RunStatusSucceeded}, nil
			},
		}); err != nil {
			// A stopped worker is retried. A running one without its hooks would look healthy.
			s.stopPlugin(ctx, p)
			return err
		}
	}
	if !events {
		return nil
	}
	queue := make(chan *eventInternal.Event, 32)
	worker, cancel := context.WithCancel(s.deps.Context)
	unsubscribe := s.deps.Events.Created.Subscribe(func(event *eventInternal.Event) {
		kind := string(event.Type)
		if p.hook("event."+kind) == "" || strings.HasPrefix(kit.FromPtr(event.UserID), "plugin:") {
			return
		}
		select {
		case queue <- event:
		default:
			slog.WarnContext(worker, "Plugin event queue full", "pluginId", id)
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-worker.Done():
				return
			case event := <-queue:
				kind := string(event.Type)
				_, _ = s.runHook(worker, p, "event."+kind, map[string]any{"type": kind, "id": event.ID, "resourceId": kit.FromPtr(event.ResourceID), "resourceName": kit.FromPtr(event.ResourceName)})
			}
		}
	}()
	s.stops[id] = func() { unsubscribe(); cancel(); <-done }
	return nil
}

func (s *Service) runHook(ctx context.Context, p installed, name string, params map[string]any) (map[string]any, error) {
	method := p.hook(name)
	if method == "" {
		return nil, nil
	}
	if name != signInHook {
		ctx = s.backgroundContext(ctx, p)
	}
	seconds := cmp.Or(p.info.HookOptions[p.matchHook(name)].TimeoutSeconds, 5)
	ctx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	result, err := s.execute(ctx, p, plugin.Context{
		Method: method,
		Hook:   name,
		Params: params,
		Config: p.config,
	}, "")
	if err != nil && name != signInHook {
		slog.WarnContext(ctx, "Plugin hook failed", "pluginId", p.info.ID, "hook", name, "error", err)
	}
	return result, err
}

func (s *Service) backgroundContext(ctx context.Context, p installed) context.Context {
	id := p.info.ID
	ps := authz.NewPermissionSet()
	for _, permission := range kit.FromPtr(p.info.BackgroundPermissions) {
		if authz.IsOrgLevel(permission) {
			if s.manager {
				ps.AddGlobal(permission)
			}
		} else {
			ps.AddEnv(types.LocalDockerEnvironmentID, permission)
		}
	}
	actor := &types.Actor{ID: "plugin:" + id, Username: id}
	ctx = context.WithValue(ctx, types.CurrentUserContextKey{}, actor)
	ctx = context.WithValue(ctx, middleware.ContextKeyUserID, actor.ID)
	return context.WithValue(ctx, middleware.ContextKeyUserPermissions, ps)
}
