package plugin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/labstack/echo/v5"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/cookie"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/ws"
	"getarcane.dev/types/v3"
)

type (
	ProxyOptions struct {
		Auth         echo.MiddlewareFunc
		CheckOrigin  func(*http.Request) bool
		SessionCheck middleware.SessionCheck
	}
	proxyRequest struct {
		transport http.RoundTripper
		user      types.ActorProvider
		prefix    string
		path      string
		rawPath   string
		public    bool
	}
)

const socketName = "http.sock"

func (s *Service) RegisterProxy(api huma.API, opts ProxyOptions) {
	// Embedded web apps load many files at once, so this is looser than Arcane's own anonymous endpoints.
	allow := middleware.NewPerIPRateLimiter(1200, 300)
	handle := func(c *echo.Context) error {
		p := s.lookup(c.Param("pluginId"))
		prefix := "/api/plugins/" + p.info.ID
		path, found := strings.CutPrefix(c.Request().URL.Path, prefix)
		rawPath, rawFound := strings.CutPrefix(c.Request().URL.EscapedPath(), prefix)
		transport := p.transport()
		if transport == nil || !found || !rawFound {
			return c.JSON(http.StatusNotFound, common.APIError{Code: common.APIErrorCodeNotFound, Message: errUnavailable.Error()})
		}
		// Browsers send cookies on cross-origin WebSocket handshakes, including those a plugin sets on public routes.
		if httpx.IsWebSocketUpgradeRequest(c.Request()) && !opts.CheckOrigin(c.Request()) {
			return c.JSON(http.StatusForbidden, common.APIError{Code: common.APIErrorCodeForbidden, Message: "Cross-origin request blocked"})
		}
		if publicPath(p.info.ApprovedRoutes, rawPath) {
			if !allow(c) {
				return c.JSON(http.StatusTooManyRequests, common.APIError{Code: common.APIErrorCodeTooManyRequests, Message: "rate limit exceeded"})
			}
			return proxyRequest{
				transport: transport,
				prefix:    prefix,
				path:      path,
				rawPath:   rawPath,
				public:    true,
			}.forward(c)
		}
		return opts.Auth(func(c *echo.Context) error {
			ps, _ := c.Get(string(middleware.ContextKeyUserPermissions)).(*authz.PermissionSet)
			if !ps.Allows(authz.PermPluginsExecute, types.LocalDockerEnvironmentID) {
				return c.JSON(http.StatusForbidden, common.APIError{Code: common.APIErrorCodeForbidden, Message: "permission denied: " + authz.PermPluginsExecute})
			}
			if httpx.IsWebSocketUpgradeRequest(c.Request()) {
				ctx, cancel := context.WithCancel(c.Request().Context())
				defer cancel()
				if sessionID, _ := c.Get(string(middleware.ContextKeyCurrentSessionID)).(string); sessionID != "" {
					userID, _ := c.Get(string(middleware.ContextKeyUserID)).(string)
					go ws.WatchAccess(ctx, cancel, func(checkCtx context.Context) error {
						return opts.SessionCheck(checkCtx, userID, sessionID)
					})
				}
				c.SetRequest(c.Request().WithContext(ctx))
			}
			user, _ := c.Get(string(middleware.ContextKeyCurrentUser)).(types.ActorProvider)
			return proxyRequest{
				transport: transport,
				user:      user,
				prefix:    prefix,
				path:      path,
				rawPath:   rawPath,
			}.forward(c)
		})(c)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		huma.Register(api, huma.Operation{
			OperationID: "plugin-http-" + strings.ToLower(method),
			Method:      method,
			Path:        "/plugins/{pluginId}/*",
			Summary:     "Forward a request to a plugin",
			Tags:        []string{"Plugins"},
			Hidden:      true,
			Security:    []map[string][]string{},
			// The handler checks access itself, because approved public routes need no login.
			Metadata: map[string]any{authz.MetaAccess: authz.EndpointAccessPermission, authz.MetaRequiredPermission: authz.PermPluginsExecute},
		}, middleware.EchoHandler(handle))
	}
}

// A trailing slash covers everything below the path. The path stays escaped, because routers
// such as http.ServeMux send /a%2Fb and /a/b to different handlers.
func publicPath(routes []string, rawPath string) bool {
	return slices.ContainsFunc(routes, func(route string) bool {
		route = (&url.URL{Path: route}).EscapedPath()
		return rawPath == route || (strings.HasSuffix(route, "/") && strings.HasPrefix(rawPath, route))
	})
}

func (p installed) transport() http.RoundTripper {
	if p.worker == nil {
		return nil
	}
	conn := p.worker.current.Load()
	if conn == nil || conn.http == nil {
		return nil
	}
	return conn.http
}

// httpSocket returns nothing for plugins that do not serve HTTP on this host.
func (s *Service) httpSocket(p installed) (*http.Transport, string, error) {
	if !s.manager || !p.info.HTTP {
		return nil, "", nil
	}
	path := filepath.Join(p.worker.dir, socketName)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", fmt.Errorf("remove old plugin socket: %w", err)
	}
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", path)
		},
		DisableCompression:  true,
		MaxIdleConnsPerHost: 32,
		// Shorter than the plugin server's limit, so a request never reuses a connection being closed.
		IdleConnTimeout:       time.Minute,
		ResponseHeaderTimeout: 10 * time.Minute,
	}, socketName, nil
}

func (r proxyRequest) forward(c *echo.Context) error {
	proxy := &httputil.ReverseProxy{
		Transport:     r.transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			out := pr.Out
			out.URL = &url.URL{
				Scheme:   "http",
				Host:     "plugin",
				Path:     r.path,
				RawPath:  r.rawPath,
				RawQuery: pr.In.URL.RawQuery,
			}
			out.Host = pr.In.Host
			for name := range out.Header {
				if strings.HasPrefix(name, "X-Arcane-") {
					out.Header.Del(name)
				}
			}
			// Public routes authenticate callers themselves. Elsewhere these are Arcane credentials.
			if !r.public {
				out.Header.Del("Authorization")
				out.Header.Del(middleware.HeaderApiKey)
			}
			out.Header.Del("Cookie")
			for _, sent := range pr.In.Cookies() {
				if !cookie.IsReserved(sent.Name) {
					out.AddCookie(sent)
				}
			}
			if r.user != nil {
				actor := r.user.Actor()
				out.Header.Set("X-Arcane-User-Id", actor.ID)
				out.Header.Set("X-Arcane-Username", actor.Username)
			}
			out.Header.Set("X-Forwarded-For", c.RealIP())
			out.Header.Set("X-Forwarded-Host", pr.In.Host)
			out.Header.Set("X-Forwarded-Proto", kit.Ternary(cookie.SecureCookieFromRequest(pr.In), "https", "http"))
			out.Header.Set("X-Forwarded-Prefix", r.prefix)
		},
		ModifyResponse: func(resp *http.Response) error {
			cookies := resp.Header.Values("Set-Cookie")
			resp.Header.Del("Set-Cookie")
			for _, value := range cookies {
				name, _, _ := strings.Cut(value, "=")
				if name = strings.TrimSpace(name); !cookie.IsReserved(name) {
					resp.Header.Add("Set-Cookie", r.scopeCookie(name, value))
				}
			}
			if location := resp.Header.Get("Location"); location != "" {
				resp.Header.Set("Location", r.externalPath(location))
			}
			return nil
		},
		ErrorHandler: func(_ http.ResponseWriter, req *http.Request, err error) {
			if req.Context().Err() != nil {
				return
			}
			slog.WarnContext(req.Context(), "Plugin request failed", "path", c.Request().URL.Path, "error", err)
			if writeErr := c.JSON(http.StatusBadGateway, common.APIError{Code: common.APIErrorCodeInternalServerError, Message: "plugin did not respond"}); writeErr != nil {
				slog.WarnContext(req.Context(), "Cannot write plugin error", "error", writeErr)
			}
		},
	}
	proxy.ServeHTTP(c.Response(), c.Request())
	return nil
}

// externalPath adds the prefix that plugins do not know about. Only absolute URLs lead elsewhere.
func (r proxyRequest) externalPath(path string) string {
	local := strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//")
	if !local || path == r.prefix || strings.HasPrefix(path, r.prefix+"/") {
		return path
	}
	return r.prefix + path
}

func (r proxyRequest) scopeCookie(name, value string) string {
	// Browsers reject these cookies with any path other than "/".
	if strings.HasPrefix(name, "__Host-") {
		return value
	}
	attributes := strings.Split(value, ";")
	for i, attribute := range attributes[1:] {
		key, path, _ := strings.Cut(attribute, "=")
		if strings.EqualFold(strings.TrimSpace(key), "Path") {
			attributes[i+1] = " Path=" + r.externalPath(strings.TrimSpace(path))
		}
	}
	return strings.Join(attributes, ";")
}
