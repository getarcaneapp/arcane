package plugin

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/activity"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
	"getarcane.dev/types/v3/plugin"
)

func failure(status int, message string) map[string]any {
	return map[string]any{"status": status, "body": map[string]any{"detail": message}}
}

func (s *Service) request(ctx context.Context, id string, input plugin.Request, activityID string) map[string]any {
	if input.Operation == "" {
		return failure(400, "invalid plugin request")
	}
	if ctx.Err() != nil {
		return failure(408, "plugin request timed out")
	}
	if id != "" {
		switch {
		case strings.HasPrefix(input.Operation, "storage."):
			return s.storage(ctx, id, input)

		case input.Operation == "activity.progress":
			progress := input.Progress
			if activityID == "" || progress == nil || progress.Percent < 0 || progress.Percent > 100 || strings.TrimSpace(progress.Message) == "" || len(progress.Message) > 4096 {
				return failure(400, "expected an active plugin activity, message and 0–100 percent progress")
			}
			_, err := s.deps.Activities.AppendMessage(ctx, activityID, activity.AppendMessageRequest{
				Level: types.ActivityMessageLevelInfo, Message: progress.Message, Progress: &progress.Percent,
			})
			if err != nil {
				return failure(500, "could not record activity progress")
			}
			return map[string]any{"status": 200, "body": nil}
		}
	}
	if op := s.api.ByID[input.Operation]; op != nil {
		for code, res := range op.Responses {
			if strings.HasPrefix(code, "2") && len(res.Content) > 0 && res.Content["application/json"] == nil {
				return failure(415, "only JSON responses are supported, use web.Open")
			}
		}
	}
	req, problem := s.operationRequest(ctx, input)
	if problem != nil {
		return problem
	}
	writer := &httpx.BoundedResponseWriter{Headers: make(http.Header), Limit: 1 << 20}
	s.api.Adapter().ServeHTTP(writer, req)
	var payload any
	if writer.Overflow || (writer.Body.Len() > 0 && json.Unmarshal(writer.Body.Bytes(), &payload) != nil) {
		return failure(502, "expected a JSON response up to 1 MiB, use web.Open for others")
	}
	return map[string]any{"status": cmp.Or(writer.Status, http.StatusOK), "body": payload}
}

// operationRequest builds an in-process request that carries the grants in ctx.
func (s *Service) operationRequest(ctx context.Context, input plugin.Request) (*http.Request, map[string]any) {
	op := s.api.ByID[input.Operation]
	if perm, actions := ActionPermissions(op); input.Operation == "syncEnvironment" || (perm == "" && len(actions) == 0) {
		return nil, failure(403, "operation unavailable to plugins")
	}
	if op.RequestBody != nil && len(op.RequestBody.Content) > 0 && op.RequestBody.Content["application/json"] == nil {
		return nil, failure(415, "only JSON bodies are supported")
	}
	if !s.manager && !strings.HasPrefix(op.Path, "/agents/{id}/") {
		return nil, failure(403, "manager operation unavailable on an agent")
	}
	parts := strings.Split(op.Path, "/")
	for i, part := range parts {
		if !strings.HasPrefix(part, "{") {
			continue
		}
		value := input.Path[strings.Trim(part, "{}")]
		if i == 2 && parts[1] == "agents" {
			value = types.LocalDockerEnvironmentID
		}
		if value == "" || value == "." || value == ".." || strings.ContainsAny(value, "/\\%\x00") {
			return nil, failure(400, "invalid path parameter "+part)
		}
		parts[i] = url.PathEscape(value)
	}
	query := url.Values{}
	for key, value := range input.Query {
		query.Set(key, value)
	}
	var body bytes.Buffer
	if input.Body != nil {
		if err := json.MarshalWrite(&body, input.Body); err != nil {
			return nil, failure(400, "invalid operation body")
		}
	}
	ctx = context.WithValue(ctx, middleware.ContextKeyPluginOperation, input.Operation)
	req, err := http.NewRequestWithContext(ctx, op.Method, "/api"+strings.Join(parts, "/")+"?"+query.Encode(), &body)
	if err != nil {
		return nil, failure(400, "invalid operation")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return req, nil
}

func (s *Service) storage(ctx context.Context, id string, input plugin.Request) map[string]any {
	name := input.Path["key"]
	if !plugin.ValidID.MatchString(name) {
		return failure(400, "invalid storage key")
	}
	s.storageMu.RLock()
	defer s.storageMu.RUnlock()
	if s.lookup(id).info.ID == "" {
		return failure(403, "plugin is uninstalled")
	}
	key := "plugin:" + id + ":" + name
	var value any
	var err error
	switch input.Operation {
	case "storage.get":
		var data string
		var found bool
		data, found, err = s.deps.KV.Get(ctx, key)
		if found && err == nil {
			err = json.Unmarshal([]byte(data), &value)
		}
	case "storage.set":
		data, encodeErr := json.Marshal(input.Body)
		if encodeErr != nil || len(data) > 64<<10 {
			return failure(400, "expected at most 64 KiB")
		}
		err = s.deps.KV.Set(ctx, key, string(data))
	case "storage.delete":
		err = s.deps.KV.Delete(ctx, key)
	default:
		return failure(400, "invalid storage operation")
	}
	if err != nil {
		return failure(500, "plugin storage failed")
	}
	return map[string]any{"status": 200, "body": value}
}

// Preserve resource grants and restrict secondary checks inside Arcane handlers.
func restrict(ctx context.Context, grants []string) context.Context {
	caller, _ := middleware.PermissionsFromContext(ctx)
	ps := authz.NewPermissionSet()
	if slices.Contains(grants, "*") {
		grants = authz.AllPermissions()
	}
	for _, grant := range grants {
		switch {
		case caller.Allows(grant, ""):
			ps.AddGlobal(grant)
		case authz.IsOrgLevel(grant):
			continue
		case caller.Allows(grant, types.LocalDockerEnvironmentID):
			ps.AddEnv(types.LocalDockerEnvironmentID, grant)
		case caller != nil:
			for key, perms := range caller.PerResource[types.LocalDockerEnvironmentID] {
				if _, ok := perms[grant]; ok {
					ps.AddResource(types.LocalDockerEnvironmentID, key.Type, key.ID, grant)
				}
			}
		}
	}
	return context.WithValue(ctx, middleware.ContextKeyUserPermissions, ps)
}
