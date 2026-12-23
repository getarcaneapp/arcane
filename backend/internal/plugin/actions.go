package plugin

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
)

type (
	actionHookKey struct{}
	hookBody      struct {
		value   any
		present bool
	}
)

// Plugin messages are limited to 8 MiB.
const maxHookBody = 4 << 20

// ActionPermissions identifies the operations exposed to both hooks and the API bridge.
func ActionPermissions(op *huma.Operation) (string, map[string]string) {
	if op == nil || strings.HasPrefix(op.Path, "/agents/{id}/plugins") || strings.HasPrefix(op.Path, "/plugins") {
		return "", nil
	}
	required, _ := op.Metadata[authz.MetaRequiredPermission].(string)
	perms, _ := op.Metadata[authz.MetaActionPermissions].(map[string]string)
	return required, perms
}

// Append after the operation's permission checks on the host that executes it.
func (s *Service) registerActionHooks(_ *huma.OpenAPI, op *huma.Operation) {
	required, perms := ActionPermissions(op)
	param, _ := op.Metadata[authz.MetaActionParam].(string)
	if required == "" && len(perms) == 0 {
		return
	}
	before, after := "action.before."+op.OperationID, "action.after."+op.OperationID
	op.Middlewares = append(op.Middlewares, func(ctx huma.Context, next func(huma.Context)) {
		// Aggregate requests dispatch one request per environment, and each host runs its own hooks.
		_, aggregate := httpx.EnvironmentScopeFromContext(ctx.Context())
		if aggregate || ctx.Context().Value(actionHookKey{}) != nil {
			next(ctx)
			return
		}
		var action string
		if param != "" {
			action = ctx.Query(param)
		}
		permission := cmp.Or(required, perms[action])
		plugins := s.actionPlugins(permission, before, after)
		if len(plugins) == 0 {
			next(ctx)
			return
		}

		path := map[string]string{}
		for _, entry := range humaecho.Unwrap(ctx).PathValues() {
			path[entry.Name] = entry.Value
		}
		params := map[string]any{"operation": op.OperationID, "method": op.Method, "permission": permission, "action": action, "path": path}
		body, status, bodyErr := s.hookBody(ctx, plugins, before, after)
		if bodyErr != nil {
			_ = huma.WriteErr(s.api, ctx, status, bodyErr.Error())
			return
		}
		// Never forward the requesting user's session or credentials into background work.
		background := context.WithValue(s.deps.Context, actionHookKey{}, true)
		run, cancel := context.WithCancel(background)
		defer cancel()
		defer context.AfterFunc(ctx.Context(), cancel)()
		for _, plugin := range plugins {
			result, err := s.runHook(run, plugin, before, body.params(plugin, before, params))
			if err != nil {
				_ = huma.WriteErr(s.api, ctx, http.StatusServiceUnavailable, "plugin check failed: "+plugin.info.ID)
				return
			}
			if reason, ok := result["deny"].(string); ok && reason != "" {
				_ = huma.WriteErr(s.api, ctx, http.StatusForbidden, plugin.info.ID+": "+reason)
				return
			}
			if value, changed := result["body"]; changed && body.readable(plugin, before) {
				if replaceErr := body.replace(ctx, value); replaceErr != nil {
					_ = huma.WriteErr(s.api, ctx, http.StatusServiceUnavailable, "plugin returned an invalid body: "+plugin.info.ID)
					return
				}
			}
		}
		next(ctx)
		params["status"] = ctx.Status()
		go func() {
			for _, plugin := range plugins {
				_, _ = s.runHook(background, plugin, after, body.params(plugin, after, params))
			}
		}()
	})
}

func (s *Service) actionPlugins(permission, before, after string) []installed {
	if !s.manager && authz.IsOrgLevel(permission) {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var matches []installed
	for _, plugin := range s.plugins {
		if slices.Contains(kit.FromPtr(plugin.info.BackgroundPermissions), permission) && (plugin.hook(before) != "" || plugin.hook(after) != "") {
			matches = append(matches, plugin)
		}
	}
	slices.SortFunc(matches, func(a, b installed) int { return strings.Compare(a.info.ID, b.info.ID) })
	return matches
}

// hookBody reads the JSON request once for the plugins that asked for it and leaves it in place for Arcane.
func (s *Service) hookBody(ctx huma.Context, plugins []installed, hooks ...string) (*hookBody, int, error) {
	op := ctx.Operation()
	body := &hookBody{present: op.RequestBody != nil && op.RequestBody.Content["application/json"] != nil}
	wanted := slices.ContainsFunc(plugins, func(p installed) bool {
		return slices.ContainsFunc(hooks, func(name string) bool { return body.readable(p, name) })
	})
	if !wanted {
		return body, 0, nil
	}
	if op.BodyReadTimeout > 0 {
		_ = ctx.SetReadDeadline(time.Now().Add(op.BodyReadTimeout))
		defer func() { _ = ctx.SetReadDeadline(time.Time{}) }()
	}
	request := humaecho.Unwrap(ctx).Request()
	data, err := io.ReadAll(http.MaxBytesReader(nil, request.Body, maxHookBody))
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		return nil, http.StatusRequestEntityTooLarge, errors.New("request is too large for a plugin to check")
	}
	if err != nil {
		return nil, http.StatusBadRequest, errors.New("cannot read request body")
	}
	if len(data) > 0 {
		if parseErr := json.Unmarshal(data, &body.value); parseErr != nil {
			return nil, http.StatusBadRequest, errors.New("invalid JSON request body")
		}
	}
	request.Body = io.NopCloser(bytes.NewReader(data))
	return body, 0, nil
}

func (b *hookBody) readable(p installed, hook string) bool {
	return b.present && p.hook(hook) != "" && p.info.HookOptions[p.matchHook(hook)].Body
}

func (b *hookBody) params(p installed, hook string, params map[string]any) map[string]any {
	params = maps.Clone(params)
	if b.readable(p, hook) {
		params["body"] = b.value
	}
	return params
}

func (b *hookBody) replace(ctx huma.Context, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	//exhaustruct:enforce
	*b = hookBody{value: value, present: b.present}
	request := humaecho.Unwrap(ctx).Request()
	request.Body = io.NopCloser(bytes.NewReader(data))
	request.ContentLength = int64(len(data))
	return nil
}
