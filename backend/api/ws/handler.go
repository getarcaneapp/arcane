package ws

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/danielgtaylor/huma/v2"
	"github.com/labstack/echo/v5"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"kit.getarcane.app/concurrency"
	"kit.getarcane.app/docker/streams/agg"

	authInternal "getarcane.dev/arcane/v3/internal/auth"
	"getarcane.dev/arcane/v3/internal/config"
	containerInternal "getarcane.dev/arcane/v3/internal/container"
	diagnosticsInternal "getarcane.dev/arcane/v3/internal/diagnostics"
	"getarcane.dev/arcane/v3/internal/middleware"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	swarmInternal "getarcane.dev/arcane/v3/internal/swarm"
	systemInternal "getarcane.dev/arcane/v3/internal/system"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/jsonx"
	"getarcane.dev/arcane/v3/pkg/logging"
	"getarcane.dev/arcane/v3/pkg/ws"
	"getarcane.dev/types/v3"
)

type (
	WebSocketHandler struct {
		// ctx ends after open connections were closed with StatusGoingAway on app shutdown.
		ctx                context.Context
		authService        *authInternal.AuthService
		projectService     *projectInternal.ProjectService
		containerService   *containerInternal.ContainerService
		swarmService       *swarmInternal.SwarmService
		systemService      *systemInternal.SystemService
		settingsService    *settingsInternal.SettingsService
		diagnosticsService *diagnosticsInternal.DiagnosticsService
		checkWSOrigin      func(*http.Request) bool
		activeConnections  map[string]int
		logStreams         map[string]*wsLogStream
		cpuCache           concurrency.Snapshot[float64]
		containersStatsHub *agg.Hub[containersStatsResult]

		projectLogStreamer   func(ctx context.Context, projectID string, logsChan chan<- string, opts types.LogStreamOptions) error
		containerLogStreamer func(ctx context.Context, containerID string, logsChan chan<- string, opts types.LogStreamOptions) error
		systemStatsCollector func(ctx context.Context) types.SystemStats
		cpuUsageReader       func(interval time.Duration) (float64, bool)
		conns                sync.Map
		containerStatsHubs   sync.Map
		systemStatsSampler   systemStatsSampler
		activeConnectionsMu  sync.Mutex
		logStreamsMu         sync.Mutex
	}
	systemStatsSampler struct {
		latest            concurrency.Snapshot[systemStatsPayload]
		intervals         map[time.Duration]int
		cancel            context.CancelFunc
		ready             chan struct{}
		wake              chan struct{}
		clients           int
		effectiveInterval atomic.Int64
		lifecycleMu       sync.Mutex
		running           bool
	}
	systemStatsPayload struct {
		err  error
		body []byte
	}
	HandlerParams struct {
		AppCtx             context.Context
		Group              *echo.Group
		ProjectService     *projectInternal.ProjectService
		ContainerService   *containerInternal.ContainerService
		SwarmService       *swarmInternal.SwarmService
		SystemService      *systemInternal.SystemService
		DiagnosticsService *diagnosticsInternal.DiagnosticsService
		AuthMiddleware     *authInternal.AuthMiddleware
		AuthService        *authInternal.AuthService
		SettingsService    *settingsInternal.SettingsService
		Config             *config.Config
	}
)

var (
	defaultWebSocketMetrics     = ws.NewWebSocketMetrics()
	observeWebSocketMetricsOnce sync.Once
)

func NewWebSocketHandler(p HandlerParams) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(p.AppCtx))
	handler := &WebSocketHandler{
		ctx:                ctx,
		authService:        p.AuthService,
		projectService:     p.ProjectService,
		containerService:   p.ContainerService,
		swarmService:       p.SwarmService,
		systemService:      p.SystemService,
		settingsService:    p.SettingsService,
		diagnosticsService: p.DiagnosticsService,
		activeConnections:  make(map[string]int),
		logStreams:         make(map[string]*wsLogStream),
		systemStatsSampler: systemStatsSampler{intervals: make(map[time.Duration]int)},
		containersStatsHub: &agg.Hub[containersStatsResult]{},
		cpuUsageReader:     readHostCPUUsage,
		checkWSOrigin:      httpx.ValidateWebSocketOrigin(p.Config.GetAppURL()),
	}
	// Send the close frames before cancelling hubs, whose teardown closes connections without a handshake.
	context.AfterFunc(p.AppCtx, func() {
		var wg sync.WaitGroup
		handler.conns.Range(func(key, _ any) bool {
			wg.Go(func() {
				_ = key.(*websocket.Conn).Close(websocket.StatusGoingAway, "server shutting down")
			})
			return true
		})
		wg.Wait()
		cancel()
	})
	observeWebSocketMetricsOnce.Do(func() {
		if err := defaultWebSocketMetrics.ObserveConnections(otel.Meter(logging.InstrumentationName)); err != nil {
			otel.Handle(err)
		}
	})
	middleware.RegisterEchoRoutes(p.Group, slices.Concat(handler.proxiedRoutes(), handler.diagnosticsRoutes()), p.AuthMiddleware.WithAdminNotRequired().Add())
}

// The returned unregister func must be called exactly once when the connection ends.
func (h *WebSocketHandler) acceptWS(c *echo.Context, kind, resourceID string) (*websocket.Conn, func(), bool) {
	req := c.Request()
	conn, err := ws.Accept(c.Response(), req, h.checkWSOrigin)
	if err != nil {
		slog.DebugContext(req.Context(), "websocket accept failed", "kind", kind, "resourceId", resourceID, "error", err)
		return nil, nil, false
	}
	userID, _ := c.Get("userID").(string)
	info := types.WebSocketConnectionInfo{
		Kind:       kind,
		EnvID:      c.Param("id"),
		ResourceID: resourceID,
		ClientIP:   c.RealIP(),
		UserID:     userID,
		UserAgent:  req.Header.Get("User-Agent"),
	}
	connID := defaultWebSocketMetrics.RegisterConnection(info)
	h.conns.Store(conn, struct{}{})
	// Hub-served sockets outlive the request, so the watcher stops on unregister instead.
	watchCtx, stopWatch := context.WithCancel(context.WithoutCancel(req.Context()))
	// Only session logins are re-checked.
	if sessionID, _ := c.Get(string(middleware.ContextKeyCurrentSessionID)).(string); sessionID != "" {
		go ws.WatchAccess(watchCtx, func() {
			if closeErr := conn.Close(websocket.StatusPolicyViolation, "session ended"); closeErr != nil {
				slog.DebugContext(watchCtx, "Failed to close websocket after session ended", "error", closeErr)
			}
		}, func(ctx context.Context) error {
			return h.authService.CheckSessionActive(ctx, userID, sessionID)
		})
	}
	// The HTTP tracing middleware skips upgrades, so this is a root span unless the client sent a traceparent.
	parent := otel.GetTextMapPropagator().Extract(req.Context(), propagation.HeaderCarrier(req.Header))
	_, span := otel.Tracer(logging.InstrumentationName).Start(parent, "websocket "+kind,
		trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(
			attribute.String("arcane.websocket.kind", kind),
			attribute.String("arcane.websocket.connection_id", connID),
			attribute.String("arcane.environment.id", info.EnvID),
			attribute.String("arcane.websocket.resource_id", resourceID),
			attribute.String("http.route", c.Path()),
			attribute.String("client.address", info.ClientIP),
			attribute.String("user.id", userID),
			attribute.String("user_agent.original", info.UserAgent),
		))
	return conn, func() {
		stopWatch()
		h.conns.Delete(conn)
		defaultWebSocketMetrics.UnregisterConnection(connID)
		span.End()
	}, true
}

func requireWSParam(c *echo.Context, param, label string) (string, bool, error) {
	value := c.Param(param)
	if strings.TrimSpace(value) == "" {
		return "", false, c.JSON(http.StatusBadRequest, map[string]any{"success": false, "error": label + " is required"})
	}
	return value, true, nil
}

func writeAccessError(c *echo.Context, err error) error {
	status := http.StatusInternalServerError
	if statusErr, ok := errors.AsType[huma.StatusError](err); ok {
		status = statusErr.GetStatus()
	}
	return c.JSON(status, map[string]any{"success": false, "error": err.Error()})
}

func writeWSJSON(ctx context.Context, conn *websocket.Conn, v any) error {
	b, err := json.Marshal(v, jsonx.DurationNano)
	if err != nil {
		return err
	}
	return writeWSMessage(ctx, conn, b)
}

func writeWSMessage(ctx context.Context, conn *websocket.Conn, b []byte) error {
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, b)
}
