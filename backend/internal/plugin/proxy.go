package plugin

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/labstack/echo/v5"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/cookie"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/types/v3"
)

type (
	ProxyOptions struct {
		Auth        echo.MiddlewareFunc
		CheckOrigin func(*http.Request) bool
	}
	proxyRequest struct {
		transport http.RoundTripper
		user      *types.Actor
		prefix    string
		path      string
		rawPath   string
		public    bool
	}
)

const socketName = "http.sock"

func ProxyRoutes() []authz.PermissionRoute {
	methods := []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
	routes := make([]authz.PermissionRoute, 0, len(methods))
	for _, method := range methods {
		routes = append(routes, authz.PermissionRoute{
			Method:     method,
			Path:       "/plugins/:pluginId/*",
			Permission: authz.PermPluginsExecute,
		})
	}
	return routes
}

func (s *Service) RegisterProxy(group *echo.Group, opts ProxyOptions) {
	handle := func(c *echo.Context) error {
		p := s.lookup(c.Param("pluginId"))
		prefix := "/api/plugins/" + p.info.ID
		path, found := strings.CutPrefix(c.Request().URL.Path, prefix)
		rawPath, rawFound := strings.CutPrefix(c.Request().URL.EscapedPath(), prefix)
		transport := p.transport()
		if transport == nil || !found || !rawFound {
			return c.JSON(http.StatusNotFound, common.APIError{Code: common.APIErrorCodeNotFound, Message: errUnavailable.Error()})
		}
		request := proxyRequest{
			transport: transport,
			prefix:    prefix,
			path:      path,
			rawPath:   rawPath,
			public:    publicPath(p.info.ApprovedRoutes, path),
		}
		if request.public {
			return request.forward(c)
		}
		return opts.Auth(func(c *echo.Context) error {
			ps, _ := c.Get(string(middleware.ContextKeyUserPermissions)).(*authz.PermissionSet)
			if !ps.Allows(authz.PermPluginsExecute, types.LocalDockerEnvironmentID) {
				return c.JSON(http.StatusForbidden, common.APIError{Code: common.APIErrorCodeForbidden, Message: "permission denied: " + authz.PermPluginsExecute})
			}
			// Browsers send session cookies on cross-origin WebSocket handshakes.
			if httpx.IsWebSocketUpgradeRequest(c.Request()) && !opts.CheckOrigin(c.Request()) {
				return c.JSON(http.StatusForbidden, common.APIError{Code: common.APIErrorCodeForbidden, Message: "Cross-origin request blocked"})
			}
			if provider, ok := c.Get(string(middleware.ContextKeyCurrentUser)).(types.ActorProvider); ok {
				request.user = provider.Actor()
			}
			return request.forward(c)
		})(c)
	}
	for _, route := range ProxyRoutes() {
		group.Add(route.Method, route.Path, handle)
	}
}

// A trailing slash covers everything below the path.
func publicPath(routes []string, path string) bool {
	return slices.ContainsFunc(routes, func(route string) bool {
		return path == route || (strings.HasSuffix(route, "/") && strings.HasPrefix(path, route))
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

func socketTransport(dir string) *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", filepath.Join(dir, socketName))
		},
		DisableCompression:  true,
		MaxIdleConnsPerHost: 32,
	}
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
				out.Header.Set("X-Arcane-User-Id", r.user.ID)
				out.Header.Set("X-Arcane-Username", r.user.Username)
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
				if !cookie.IsReserved(strings.TrimSpace(name)) {
					resp.Header.Add("Set-Cookie", value)
				}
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
