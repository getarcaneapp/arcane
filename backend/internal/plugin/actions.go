package plugin

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
)

type actionHookKey struct{}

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
		// Never forward the requesting user's session or credentials into background work.
		background := context.WithValue(s.deps.Context, actionHookKey{}, true)
		run, cancel := context.WithCancel(background)
		defer cancel()
		defer context.AfterFunc(ctx.Context(), cancel)()
		for _, plugin := range plugins {
			result, err := s.runHook(run, plugin, before, params)
			if err != nil {
				_ = huma.WriteErr(s.api, ctx, http.StatusServiceUnavailable, "plugin check failed: "+plugin.info.ID)
				return
			}
			if reason, ok := result["deny"].(string); ok && reason != "" {
				_ = huma.WriteErr(s.api, ctx, http.StatusForbidden, plugin.info.ID+": "+reason)
				return
			}
		}
		next(ctx)
		params["status"] = ctx.Status()
		go func() {
			for _, plugin := range plugins {
				_, _ = s.runHook(background, plugin, after, params)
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
