package plugin

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
)

type (
	Handler func(Context) error

	Context struct {
		context.Context `json:"-"`
		session         *session
		Config          map[string]any `json:"config"`
		Params          map[string]any `json:"params"`
		Result          map[string]any `json:"-"`
		Hook            string         `json:"hook"`
		Method          string         `json:"method"`
	}

	HookOptions struct {
		// TimeoutSeconds replaces the default of 5 seconds, up to 1800.
		TimeoutSeconds int `json:"timeoutSeconds,omitzero" yaml:"timeoutSeconds,omitempty"`
		// Body adds the JSON request to Params["body"] of action hooks. Before hooks can change it with SetBody.
		Body bool `json:"body,omitzero" yaml:"body,omitempty"`
	}

	Hooks struct {
		Options                map[string]HookOptions // Hook name or cron expression to options.
		BeforeContainerRestart Handler
		On                     map[string]Handler // Hook name to callback, including event.* and action.after.*.
		Schedules              map[string]Handler // Cron expression to callback.
		UI                     map[string]string  // Target to display title.
	}

	Plugin struct {
		// Run runs once per process and stops when Arcane closes the plugin.
		Run Handler `json:"-" yaml:"-"`
		// HTTP serves /api/plugins/<id>/ on the manager, using web.Serve. Callers need an Arcane login except on PublicRoutes.
		HTTP func(ctx Context, socket string) error `json:"-" yaml:"-"`
		// Activities maps asynchronous command names to titles in Arcane Activities.
		Activities  map[string]string  `yaml:"activities,omitempty" json:"activities,omitzero"`
		Commands    map[string]Handler `json:"-" yaml:"-"`
		Hooks       Hooks              `json:"-" yaml:"-"`
		RBAC        RBAC               `yaml:"rbac,omitempty" json:"rbac,omitzero"`
		Frontend    Frontend           `yaml:"frontend,omitempty" json:"frontend,omitzero"`
		ID          string             `json:"id"`
		Name        string             `json:"name"`
		Version     string             `json:"version"`
		Author      string             `yaml:"author,omitempty" json:"author,omitempty"`
		Description string             `yaml:"description,omitempty" json:"description,omitempty"`
		Permissions []string           `yaml:"permissions,omitempty" json:"permissions,omitzero"`
		// PublicRoutes lists paths an admin can open without a login. A trailing slash covers everything below.
		PublicRoutes []string `yaml:"publicRoutes,omitempty" json:"publicRoutes,omitzero"`
	}

	// Manifest is the metadata emitted by the executable before packaging.
	Manifest struct {
		Hooks       map[string]string      `json:"hooks,omitempty" yaml:"hooks,omitempty"`
		HookOptions map[string]HookOptions `json:"hookOptions,omitempty" yaml:"hookOptions,omitempty"`
		Backend     string                 `json:"backend" yaml:"backend"`
		Plugin      `yaml:",inline"`
		APIVersion  int  `json:"apiVersion" yaml:"apiVersion"`
		Worker      bool `json:"worker,omitempty" yaml:"worker,omitempty"`
		HTTP        bool `json:"http,omitzero" yaml:"http,omitempty"`
	}
)

// Deny stops an action before Arcane executes it.
func (c Context) Deny(reason string) error {
	if !strings.HasPrefix(c.Hook, "action.before.") || reason == "" {
		return errors.New("deny requires a before hook and a reason")
	}
	c.Result["deny"] = reason
	return nil
}

// SetBody replaces the JSON request before Arcane validates and executes it.
func (c Context) SetBody(body any) error {
	if _, readable := c.Params["body"]; !readable || !strings.HasPrefix(c.Hook, "action.before.") {
		return errors.New("changing the body requires a before hook with the Body option")
	}
	c.Result["body"] = body
	return nil
}

// WithContext returns a copy that ends with ctx and keeps the same invocation.
func (c Context) WithContext(ctx context.Context) Context {
	//exhaustruct:enforce
	return Context{
		Context: ctx,
		session: c.session,
		Config:  c.Config,
		Params:  c.Params,
		Result:  c.Result,
		Hook:    c.Hook,
		Method:  c.Method,
	}
}

// Invocation identifies this call when a plugin opens a streamed response.
func (c Context) Invocation() uint64 { return c.session.id }

// Register describes the plugin at build time and serves commands concurrently for the life of the plugin.
func Register(p Plugin) {
	hooks := make(map[string]string)
	handlers := make(map[string]Handler)
	bind := func(name string, fn Handler) string {
		method := "hook" + strconv.Itoa(len(handlers))
		if fn == nil || p.Commands[method] != nil || hooks[name] != "" {
			panic("invalid or conflicting hook: " + name)
		}
		handlers[method] = fn
		return method
	}
	for _, name := range slices.Sorted(maps.Keys(p.Hooks.On)) {
		if strings.HasPrefix(name, "ui.") || strings.HasPrefix(name, "schedule.") {
			panic("use Hooks.UI or Hooks.Schedules for " + name)
		}
		hooks[name] = bind(name, p.Hooks.On[name])
	}
	permissions := p.Permissions
	if restart := p.Hooks.BeforeContainerRestart; restart != nil {
		const name = "action.before.container-action"
		hooks[name] = bind(name, func(c Context) error {
			if c.Params["action"] == "restart" {
				return restart(c)
			}
			return nil
		})
		if !slices.Contains(p.Permissions, "containers:restart") && !slices.Contains(p.Permissions, "*") {
			permissions = append(slices.Clone(p.Permissions), "containers:restart")
		}
	}
	options := maps.Clone(p.Hooks.Options)
	for _, spec := range slices.Sorted(maps.Keys(p.Hooks.Schedules)) {
		method := bind(spec, p.Hooks.Schedules[spec])
		hooks["schedule."+method] = spec
		if option, ok := options[spec]; ok {
			delete(options, spec)
			options["schedule."+method] = option
		}
	}
	for name := range options {
		if hooks[name] == "" {
			panic("options for unknown hook: " + name)
		}
	}
	for target, title := range p.Hooks.UI {
		hooks["ui."+target] = title
	}
	//exhaustruct:enforce
	normalized := Plugin{
		Run:          p.Run,
		HTTP:         p.HTTP,
		Activities:   p.Activities,
		Commands:     p.Commands,
		Hooks:        p.Hooks,
		RBAC:         p.RBAC,
		Frontend:     p.Frontend,
		ID:           cmp.Or(p.ID, strings.ToLower(strings.Join(strings.Fields(p.Name), "-"))),
		Name:         p.Name,
		Version:      p.Version,
		Author:       p.Author,
		Description:  p.Description,
		Permissions:  permissions,
		PublicRoutes: p.PublicRoutes,
	}
	if len(os.Args) == 2 && os.Args[1] == "--manifest" {
		for _, method := range p.RBAC.Permissions {
			if p.Commands[method] == nil {
				panic("no command registered for permission " + method)
			}
		}
		for method := range p.Activities {
			if p.Commands[method] == nil {
				panic("no command registered for activity " + method)
			}
		}
		for target := range p.Hooks.UI {
			if _, method, direct := strings.Cut(target, ".actions."); direct && p.Commands[method] == nil {
				panic("no command registered for action " + method)
			}
		}
		if form := p.Frontend.Form; form != nil && p.Commands[form.Method] == nil {
			panic("form has no matching command")
		}
		if err := json.MarshalWrite(os.Stdout, Manifest{
			//exhaustruct:enforce
			Plugin:      normalized,
			Hooks:       hooks,
			HookOptions: options,
			Backend:     "native",
			APIVersion:  1,
			Worker:      p.Run != nil,
			HTTP:        p.HTTP != nil,
		}, json.Deterministic(true)); err != nil {
			panic(err)
		}
		return
	}
	if err := serve(normalized, handlers); err != nil {
		panic(err)
	}
}
