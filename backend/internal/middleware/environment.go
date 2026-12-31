package middleware

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/labstack/echo/v5"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/ws"
	"getarcane.dev/types/v3"
)

type (
	EnvResolver func(ctx context.Context, id string) (*string, bool, error)

	// Sudo permission sets (internal agent proxies) bypass authorization.
	AuthValidator func(ctx context.Context, c *echo.Context) (perms *authz.PermissionSet, user *types.Actor, boundEnvID *string, authenticated bool)

	// SessionCheck fails once a session may no longer keep a proxied WebSocket open.
	SessionCheck func(ctx context.Context, userID, sessionID string) error

	EnvironmentMiddleware struct {
		resolver      EnvResolver
		authValidator AuthValidator
		sessionCheck  SessionCheck
		registry      *agent.TunnelRegistry
		matcher       *authz.PermissionMatcher
		// checkOrigin is the local WebSocket Origin validator, so proxied upgrades cannot ride a cross-origin session.
		checkOrigin         func(*http.Request) bool
		followsAgentRollout func(ctx context.Context, envID string) bool
		localID             string
		paramName           string
	}

	proxyRoute struct {
		perms       *authz.PermissionSet
		accessToken *string
		envID       string
		suffix      string
		canRetry    bool
	}

	EnvironmentProxyConfig struct {
		Resolver      EnvResolver
		AuthValidator AuthValidator
		SessionCheck  SessionCheck
		Matcher       *authz.PermissionMatcher
		Registry      *agent.TunnelRegistry
		CheckOrigin   func(*http.Request) bool
		// FollowsAgentRollout reports whether the manager streams this agent's upgrade progress itself.
		FollowsAgentRollout func(ctx context.Context, envID string) bool
		LocalID             string
		ParamName           string
	}
)

const (
	apiEnvironmentsPrefix  = "/api/agents/"
	environmentsPathMarker = "/agents/"

	proxyForbiddenMessage = "You don't have permission to perform this action on this agent"
)

var managementEndpointSet = map[string]struct{}{
	"/test":       {},
	"/sync":       {},
	"/deployment": {},
	"/version":    {},
	"/settings":   {},
	"/jobs":       {},
}

func NewEnvironmentProxyMiddleware(cfg EnvironmentProxyConfig) echo.MiddlewareFunc {
	m := &EnvironmentMiddleware{
		localID:             cfg.LocalID,
		paramName:           cfg.ParamName,
		resolver:            cfg.Resolver,
		authValidator:       cfg.AuthValidator,
		sessionCheck:        cfg.SessionCheck,
		registry:            cfg.Registry,
		matcher:             cfg.Matcher,
		checkOrigin:         cfg.CheckOrigin,
		followsAgentRollout: cfg.FollowsAgentRollout,
	}
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			return m.Handle(c, next)
		}
	}
}

func (m *EnvironmentMiddleware) Handle(c *echo.Context, next echo.HandlerFunc) error {
	req := c.Request()
	ctx := req.Context()
	if _, ok := httpx.EnvironmentScopeFromContext(ctx); ok {
		return next(c)
	}

	_, rest, hasMarker := strings.Cut(req.URL.Path, environmentsPathMarker)
	pathEnvID, _, _ := strings.Cut(rest, "/")
	envID := cmp.Or(c.Param(m.paramName), pathEnvID)
	if !hasMarker || envID == "" || envID == m.localID {
		return next(c)
	}

	suffix, ok := strings.CutPrefix(req.URL.Path, apiEnvironmentsPrefix+envID)
	if !ok || len(suffix) <= 1 || suffix[0] != '/' || IsManagerLocalPath(req.Method, suffix) {
		return next(c)
	}
	if escaped, found := strings.CutPrefix(req.URL.EscapedPath(), apiEnvironmentsPrefix+envID); found && strings.HasPrefix(escaped, "/") {
		suffix = escaped
	}

	// SECURITY: Validate authentication BEFORE proxying to remote environments.
	perms, user, boundEnvID, authenticated := m.authValidator(ctx, c)
	if !authenticated {
		return writeProxyError(c, http.StatusUnauthorized, "Authentication required to access remote agents")
	}
	// Environment keys are bound to one target even on public routes.
	if boundEnvID != nil && *boundEnvID != envID {
		return writeProxyError(c, http.StatusForbidden, proxyForbiddenMessage)
	}
	if user != nil {
		RecordAuthenticatedRequest(ctx, req.Header, user)
	}

	// SECURITY: forwarded identity headers are always cleared first; only server-resolved values are sent.
	req.Header.Del(HeaderIconCatalog)
	if iconCatalog := kit.FromPtr(kit.FromPtr(user).Preferences.IconCatalog); iconCatalog != "" {
		req.Header.Set(HeaderIconCatalog, iconCatalog)
	}
	req.Header.Del(HeaderUpdateInitiatorID)
	req.Header.Del(HeaderUpdateInitiatorName)
	req.Header.Del(HeaderUpdateInitiatorDisplayName)
	SetProxyInitiatorHeaders(req.Header, user)

	accessToken, enabled, err := m.resolver(ctx, envID)
	if err != nil {
		return writeProxyError(c, http.StatusNotFound, "Agent not found")
	}
	if !enabled {
		return writeProxyError(c, http.StatusBadRequest, "Agent is disabled")
	}

	allowed, status, message := m.proxyPermitted(c, perms, envID, suffix)
	if !allowed {
		return writeProxyError(c, status, message)
	}
	if req.Method == http.MethodGet && suffix == "/system/upgrade/progress" && m.followsAgentRollout != nil && m.followsAgentRollout(ctx, envID) {
		return next(c)
	}

	var lost *agent.AgentTunnel
	for {
		tunnel, acquireErr := m.registry.Acquire(ctx, envID, agent.AcquireOptions{Except: lost})
		if errors.Is(acquireErr, agent.ErrAgentNotResponding) {
			slog.WarnContext(ctx, "Agent tunnel is up but its readiness lease expired", "environmentId", envID)
			return writeProxyError(c, http.StatusServiceUnavailable, "Agent is connected, but its readiness check is not responding (its Docker daemon may be down or slow)")
		}
		if acquireErr != nil {
			slog.WarnContext(ctx, "No active agent tunnel for environment", "environmentId", envID)
			return writeProxyError(c, http.StatusServiceUnavailable, "Agent is not connected")
		}
		retry, forwardErr := m.forward(c, tunnel, proxyRoute{
			perms:       perms,
			accessToken: accessToken,
			envID:       envID,
			suffix:      suffix,
			canRetry:    lost == nil && !httpx.IsEnvironmentFanOutRequest(ctx),
		})
		if !retry {
			return forwardErr
		}
		lost = tunnel
	}
}

// SetProxyInitiatorHeaders sends the server-resolved user so the agent records them instead of its proxy identity.
func SetProxyInitiatorHeaders(header http.Header, user *types.Actor) {
	if kit.FromPtr(user).ID == "" {
		return
	}
	for name, value := range map[string]string{
		HeaderUpdateInitiatorID:          user.ID,
		HeaderUpdateInitiatorName:        user.Username,
		HeaderUpdateInitiatorDisplayName: kit.FromPtr(user.DisplayName),
	} {
		// Control characters (a newline in a display name) make Go reject the whole outgoing request.
		value = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, value)
		if value != "" {
			header.Set(name, value)
		}
	}
}

func (m *EnvironmentMiddleware) forward(c *echo.Context, tunnel *agent.AgentTunnel, route proxyRoute) (bool, error) {
	req := c.Request()
	ctx := req.Context()
	capabilities := tunnel.MetadataSnapshot().Capabilities
	if !kit.FromPtr(route.perms).Sudo && !slices.Contains(capabilities, agent.TunnelCapabilityForwardedPermissions) {
		slog.WarnContext(ctx, "Refusing to proxy to agent without forwarded permissions support", "environmentId", route.envID)
		return false, writeProxyError(c, http.StatusBadGateway, "This agent must be upgraded before you can use it")
	}

	req.Header.Del(HeaderForwardedPermissions)
	if !kit.FromPtr(route.perms).Sudo {
		forwardedPermissions := authz.ForwardedPermissions{GlobalAdmin: true}
		if !route.perms.IsGlobalAdmin() || !slices.Contains(capabilities, agent.TunnelCapabilityForwardedGlobalAdmin) {
			forwardedPermissions = route.perms.ForwardedPermissions(route.envID)
		}
		forwarded, marshalErr := json.Marshal(forwardedPermissions)
		if marshalErr != nil {
			return false, writeProxyError(c, http.StatusInternalServerError, "Failed to encode forwarded permissions")
		}
		req.Header.Set(HeaderForwardedPermissions, string(forwarded))
	}

	slog.DebugContext(ctx, "Routing request through agent tunnel", "environmentId", route.envID, "path", strings.ReplaceAll(strings.ReplaceAll(req.URL.Path, "\n", ""), "\r", ""))
	target := agent.MuxAgentBaseURL + path.Join(apiEnvironmentsPrefix, m.localID) + route.suffix + kit.Ternary(req.URL.RawQuery != "", "?"+req.URL.RawQuery, "")
	if httpx.IsWebSocketUpgradeRequest(req) {
		if isExec, _ := path.Match("/ws/containers/*/exec", route.suffix); isExec && !slices.Contains(capabilities, agent.TunnelCapabilityContainerExec) {
			slog.WarnContext(ctx, "Refusing to run a container command on an agent that does not support it", "environmentId", route.envID)
			return false, writeProxyError(c, http.StatusBadGateway, "This agent is too old to run commands in containers. Update the agent.")
		}
		if perm := m.matcher.Lookup(req.Method, route.suffix, req.URL.Query()).OrElse(""); !route.perms.Allows(perm, route.envID) && !slices.Contains(capabilities, agent.TunnelCapabilityScopedWebSockets) {
			slog.WarnContext(ctx, "Refusing to proxy a resource-scoped websocket to an agent that cannot enforce it", "environmentId", route.envID)
			return false, writeProxyError(c, http.StatusBadGateway, "This agent must be upgraded before you can use it")
		}
		wsHeaders := http.Header{HeaderForwardedPermissions: req.Header.Values(HeaderForwardedPermissions)}
		agent.SetAgentToken(wsHeaders, kit.FromPtr(route.accessToken))
		// Cancelling the request context ends both proxy pumps.
		wsCtx, wsCancel := context.WithCancel(ctx)
		defer wsCancel()
		if sessionID, _ := c.Get(string(ContextKeyCurrentSessionID)).(string); sessionID != "" {
			userID, _ := c.Get(string(ContextKeyUserID)).(string)
			go ws.WatchAccess(wsCtx, wsCancel, func(checkCtx context.Context) error {
				return m.sessionCheck(checkCtx, userID, sessionID)
			})
		}
		if proxyErr := ws.ProxyHTTP(c.Response(), req.WithContext(wsCtx), agent.HTTPToWebSocketURL(target), wsHeaders, m.checkOrigin, tunnel.HTTPClient); proxyErr != nil {
			slog.ErrorContext(ctx, "websocket proxy failed", "err", proxyErr)
		}
		return false, nil
	}

	targetURL, err := httpx.ValidateOutboundHTTPURL(target)
	if err != nil {
		return false, writeProxyError(c, http.StatusInternalServerError, "Invalid proxy target URL: "+err.Error())
	}

	// Stream the body unbuffered (uploads reach gigabytes); ContentLength 0 means no body, -1 means chunked.
	if req.Body != nil && req.ContentLength == 0 {
		_ = req.Body.Close()
	}

	// The body is never logged: it can carry compose files and registry credentials.
	slog.DebugContext(ctx, "Creating proxy request", "method", req.Method, "target", target, "contentLength", req.ContentLength, "contentType", req.Header.Get("Content-Type"))

	proxyReq := (&http.Request{
		Method:        req.Method,
		URL:           targetURL,
		Host:          targetURL.Host,
		Header:        make(http.Header),
		Body:          kit.Ternary(req.ContentLength != 0, req.Body, nil),
		ContentLength: kit.Ternary(req.Body != nil, req.ContentLength, 0),
	}).WithContext(ctx)

	agent.CopyRequestHeaders(req.Header, proxyReq.Header)
	agent.SetAgentToken(proxyReq.Header, kit.FromPtr(route.accessToken))
	proxyReq.Header.Set("X-Forwarded-For", c.RealIP())
	proxyReq.Header.Set("X-Forwarded-Host", req.Host)

	if proxyReq.Body != nil {
		if fullDuplexErr := http.NewResponseController(c.Response()).EnableFullDuplex(); fullDuplexErr != nil {
			slog.DebugContext(ctx, "Failed to enable full duplex for proxied request", "error", fullDuplexErr)
		}
	}

	resp, err := tunnel.HTTPClient.Do(proxyReq)
	if err != nil && route.canRetry && tunnel.RetryAfterLoss(proxyReq, err) {
		slog.InfoContext(ctx, "Agent tunnel dropped mid-request; retrying on the next session", "environmentId", route.envID, "error", err)
		return true, nil
	}
	if err != nil {
		netErr, isNetErr := errors.AsType[net.Error](err)
		return false, writeProxyError(c, kit.Ternary(isNetErr && netErr.Timeout(), http.StatusGatewayTimeout, http.StatusBadGateway), "Proxy request failed: "+err.Error())
	}
	defer func() { _ = resp.Body.Close() }()

	// An upstream 401 means the agent rejected the manager's credentials; a 502 keeps browsers from dropping the session.
	if resp.StatusCode == http.StatusUnauthorized {
		slog.WarnContext(ctx, "Remote environment rejected the manager's credentials", "target", resp.Request.URL.Host)
		return false, writeProxyError(c, http.StatusBadGateway, "The agent rejected the manager's credentials")
	}
	w := c.Response()
	agent.CopyResponseHeaders(resp.Header, w.Header())
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.WriteHeader(resp.StatusCode)
	if req.Method != http.MethodHead {
		if copyErr := agent.CopyResponseBody(w, resp); copyErr != nil {
			slog.WarnContext(ctx, "Proxied response ended early", "environmentId", route.envID, "error", copyErr)
			// Headers are already sent, so abort the connection instead of ending a truncated response as complete.
			panic(http.ErrAbortHandler)
		}
	}
	return false, nil
}

// proxyPermitted reports whether the request may be proxied, with the status and
// message to refuse it. It never writes, so Handle answers exactly once and a
// malformed action (400) cannot be followed by a second 403.
func (m *EnvironmentMiddleware) proxyPermitted(c *echo.Context, ps *authz.PermissionSet, envID, suffix string) (bool, int, string) {
	if kit.FromPtr(ps).Sudo {
		return true, 0, ""
	}

	req := c.Request()
	ctx := req.Context()
	method := req.Method
	segments := strings.Split(strings.Trim(suffix, "/"), "/")

	// Upload-session routes derive their permission from the {kind} segment; unknown kinds fail closed.
	if len(segments) >= 2 && segments[0] == "uploads" && segments[1] != "" {
		download := method == http.MethodGet && (len(segments) == 4 && segments[3] == "download" || len(segments) == 5 && segments[3] == "chunks")
		if download || len(segments) == 2 && method == http.MethodPost ||
			len(segments) == 3 && (method == http.MethodGet || method == http.MethodDelete) ||
			len(segments) == 5 && method == http.MethodPut && segments[3] == "chunks" {
			allowed := func(conditions authz.PermissionConditions) bool {
				perms := conditions.Required("kind", segments[1])
				return len(perms) > 0 && !slices.ContainsFunc(perms, func(perm string) bool { return !ps.AllowsRoute(perm, envID) })
			}
			if (download || method == http.MethodDelete) && allowed(authz.UploadDownloadConditions) {
				return true, 0, ""
			}
			if download || !allowed(authz.UploadKindConditions) {
				slog.DebugContext(ctx, "Denying proxied upload session request: permission denied",
					"method", method, "path", strings.ReplaceAll(strings.ReplaceAll(suffix, "\n", ""), "\r", ""), "environmentId", envID)
				return false, http.StatusForbidden, proxyForbiddenMessage
			}
			return true, 0, ""
		}
	}

	perm, ok := m.matcher.Lookup(method, suffix, req.URL.Query()).Get()
	if !ok {
		// The route matched but its action value did not: that is a malformed
		// request (the local environment answers 400), not a permission denial.
		if param := m.matcher.ActionParam(method, suffix); param != "" {
			return false, http.StatusBadRequest, "invalid " + param + ": " + req.URL.Query().Get(param)
		}
		// Still refused, but a route that does not exist is not a permission problem.
		pathKnown, methodKnown := m.matcher.Registered(method, suffix)
		if !pathKnown {
			return false, http.StatusNotFound, "Not found"
		}
		if !methodKnown {
			return false, http.StatusMethodNotAllowed, "Method not allowed"
		}
		slog.WarnContext(ctx, "Denying proxied request with no known permission mapping", "method", method, "path", suffix, "environmentId", envID)
		return false, http.StatusForbidden, proxyForbiddenMessage
	}
	if perm == "" {
		return true, 0, ""
	}
	if !ps.AllowsRoute(perm, kit.Ternary(authz.IsEnvScoped(perm), envID, "")) {
		slog.DebugContext(ctx, "Denying proxied request: permission denied", "method", method, "path", suffix, "permission", perm, "environmentId", envID)
		return false, http.StatusForbidden, proxyForbiddenMessage
	}
	return true, 0, ""
}

func IsManagerLocalPath(method, suffix string) bool {
	if _, ok := managementEndpointSet[suffix]; ok {
		return true
	}
	// Webhooks live in the manager DB and their public trigger endpoint resolves tokens there.
	for _, prefix := range []string{"/jobs", "/activities", "/webhooks"} {
		if suffix == prefix || strings.HasPrefix(suffix, prefix+"/") {
			return true
		}
	}
	if strings.HasPrefix(suffix, "/deployment/mtls/") {
		return true
	}

	switch method + " " + suffix {
	case "POST /swarm/init", "POST /swarm/join", "POST /swarm/leave",
		"GET /events", "GET /swarm/join/candidates", "GET /swarm/nodes", "POST /swarm/join/agents", "POST /swarm/nodes/agents/reconcile",
		"GET /system/upgrade/check", "POST /system/upgrade", "POST /system/upgrade/jobs", "GET /system/upgrade/jobs/current", "POST /tunnel/restart":
		return true
	}

	parts := strings.Split(strings.Trim(suffix, "/"), "/")
	if len(parts) == 4 && parts[0] == "volumes" && parts[1] != "" && parts[2] == "backups" && parts[3] == "policy" {
		return method == http.MethodGet || method == http.MethodPut
	}
	if len(parts) >= 3 && parts[0] == "projects" && parts[1] != "" && parts[2] == "transfer" {
		return method == http.MethodPost && (len(parts) == 3 || (len(parts) == 4 && (parts[3] == "preflight" || parts[3] == "resources")))
	}
	if len(parts) < 3 || parts[0] != "swarm" || parts[1] != "nodes" {
		return false
	}
	switch {
	case len(parts) == 3:
		return method == http.MethodGet
	case len(parts) == 5 && parts[3] == "agent" && parts[4] == "binding":
		return method == http.MethodPut || method == http.MethodDelete
	case len(parts) == 5 && parts[3] == "agent" && parts[4] == "deployment":
		return method == http.MethodPost || method == http.MethodDelete
	}
	return false
}

func writeProxyError(c *echo.Context, status int, message string) error {
	return c.JSON(status, map[string]any{
		"success": false,
		"data":    map[string]any{"error": message},
	})
}
