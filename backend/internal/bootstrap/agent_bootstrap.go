package bootstrap

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	kit "kit.getarcane.app"
	"kit.getarcane.app/concurrency"

	"getarcane.dev/arcane/v3/internal/config"
	"getarcane.dev/arcane/v3/internal/database"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/middleware"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/pkg/agent"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/standby"
	"getarcane.dev/types/v3"
)

type (
	agentConnectionChange struct {
		status      environmentInternal.EnvironmentStatus
		eventType   eventInternal.EventType
		severity    eventInternal.EventSeverity
		title       string
		description string
	}

	TunnelServerParams struct {
		fx.In

		Context             context.Context
		Lifecycle           fx.Lifecycle
		Config              *config.Config
		Registry            *agent.TunnelRegistry
		MTLS                *agent.MTLS
		EnvironmentService  *environmentInternal.EnvironmentService
		EventService        *eventInternal.EventService
		NotificationService *notificationInternal.NotificationService
		SettingsService     *settingsInternal.SettingsService
		Managers            *standby.Managers
	}
)

var agentConnectionChanges = map[agent.ConnectionState]agentConnectionChange{
	agent.ConnectionStateOnline: {
		status:      environmentInternal.EnvironmentStatusOnline,
		eventType:   eventInternal.EventTypeEnvironmentConnect,
		severity:    eventInternal.EventSeveritySuccess,
		title:       "Agent Connected",
		description: "Agent '%s' connected",
	},
	agent.ConnectionStateUnresponsive: {
		status:      environmentInternal.EnvironmentStatusError,
		eventType:   eventInternal.EventTypeEnvironmentDisconnect,
		severity:    eventInternal.EventSeverityWarning,
		title:       "Agent Readiness Unresponsive",
		description: "Agent '%s' is connected, but its readiness check is not responding (its Docker daemon may be down or slow)",
	},
	agent.ConnectionStateOffline: {
		status:      environmentInternal.EnvironmentStatusOffline,
		eventType:   eventInternal.EventTypeEnvironmentDisconnect,
		severity:    eventInternal.EventSeverityWarning,
		title:       "Agent Disconnected",
		description: "Agent '%s' disconnected",
	},
}

func newTunnelServer(p TunnelServerParams) *agent.TunnelServer {
	if p.Config.AgentEnabled {
		return nil
	}
	server := agent.NewTunnelServer(agent.TunnelServerOptions{
		Registry: p.Registry,
		Resolver: p.EnvironmentService.ResolveAgentEnvironmentByToken,
		StatusCallback: func(ctx context.Context, envID string, state agent.ConnectionState) {
			if state == agent.ConnectionStateOffline && p.Context.Err() != nil {
				return
			}
			handleAgentStatusChange(ctx, p.EnvironmentService, p.EventService, envID, state)
		},
		MTLS: p.MTLS,
		EventCallback: func(ctx context.Context, envID string, evt *agent.TunnelEvent) error {
			return handleAgentEvent(ctx, envID, evt, p.EventService, p.NotificationService)
		},
		StreamWindowMiB: func() int {
			return p.SettingsService.GetSettingsConfig().AgentTunnelStreamWindowMb.AsInt()
		},
		ManagerURLs: func() []string {
			known := kit.FromPtr(p.Managers.Known.Load())
			urls := make([]string, 0, len(known))
			for _, manager := range known {
				urls = append(urls, manager.URL)
			}
			return urls
		},
	})

	var stopCleanup func(context.Context) error

	p.Lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			stopCleanup = concurrency.Supervise(p.Context, concurrency.SuperviseConfig{
				Run: func(runCtx context.Context) error {
					server.StartCleanupLoop(runCtx)
					return nil
				},
				Name: "agent tunnel cleanup",
			}).Stop
			return nil
		},
		OnStop: func(stopCtx context.Context) error {
			if stopCleanup == nil {
				return nil
			}
			return stopCleanup(stopCtx)
		},
	})

	slog.InfoContext(p.Context, "Configured agent tunnel server", "grpcEnabled", true, "websocketEnabled", true)
	return server
}

func tunnelRoutes(server *agent.TunnelServer) []middleware.EchoRoute {
	return []middleware.EchoRoute{{
		Method:      http.MethodGet,
		Path:        "/tunnel/connect",
		Access:      authz.EndpointAccessAgentToken,
		Handler:     server.HandleConnect,
		Middlewares: []echo.MiddlewareFunc{middleware.PerIPRateLimit(60, 30), middleware.PerAgentTokenRateLimit(10, 3)},
	}}
}

func handleAgentStatusChange(ctx context.Context, environmentService *environmentInternal.EnvironmentService, eventService *eventInternal.EventService, envID string, state agent.ConnectionState) {
	env, getErr := environmentService.GetEnvironmentByID(ctx, envID)
	if getErr != nil {
		slog.WarnContext(ctx, "Failed to load environment before agent status update", "environmentId", envID, "error", getErr)
		env = &database.Environment{}
	}
	envName := kit.Ternary(env.Name != "", env.Name, envID)
	change := agentConnectionChanges[state]

	if err := environmentService.UpdateEnvironmentConnectionState(ctx, envID, change.status); err != nil {
		slog.WarnContext(ctx, "Failed to update environment status on agent connection change", "environmentId", envID, "state", state, "error", err)
	} else {
		slog.InfoContext(ctx, "Updated agent environment connection state", "environmentId", envID, "state", state)
	}

	if env.Status != string(change.status) {
		if _, err := eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
			Type:          change.eventType,
			Severity:      change.severity,
			Title:         change.title,
			Description:   fmt.Sprintf(change.description, envName),
			ResourceType:  new("environment"),
			ResourceID:    &envID,
			ResourceName:  &envName,
			EnvironmentID: &envID,
		}); err != nil {
			slog.WarnContext(ctx, "Failed to create agent connection event", "environmentId", envID, "state", state, "error", err)
		}
	}

	// Every tunnel up/down path funnels here, so status streams learn about it without polling.
	environmentService.NotifyRuntimeStateChanged()
}

func handleAgentEvent(ctx context.Context, envID string, evt *agent.TunnelEvent, eventService *eventInternal.EventService, notificationService *notificationInternal.NotificationService) error {
	if evt == nil {
		return errors.New("event payload is required")
	}

	if evt.Type == agent.TunnelEventTypeNotificationDispatch {
		var payload types.NotificationDispatchRequest
		if err := json.Unmarshal(evt.MetadataJSON, &payload); err != nil {
			return fmt.Errorf("failed to decode agent notification dispatch payload: %w", err)
		}
		_, err := notificationService.DispatchNotificationForEnvironment(ctx, envID, payload)
		if err != nil {
			return fmt.Errorf("failed to dispatch agent notification: %w", err)
		}
		return nil
	}

	var metadata database.JSON
	if len(evt.MetadataJSON) > 0 {
		metadata = database.JSON{}
		if err := json.Unmarshal(evt.MetadataJSON, &metadata); err != nil {
			return fmt.Errorf("failed to decode event metadata: %w", err)
		}
	}

	_, err := eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventInternal.EventType(evt.Type),
		Severity:      eventInternal.EventSeverity(evt.Severity),
		Title:         evt.Title,
		Description:   evt.Description,
		ResourceType:  new(evt.ResourceType),
		ResourceID:    new(evt.ResourceID),
		ResourceName:  new(evt.ResourceName),
		UserID:        new(evt.UserID),
		Username:      new(evt.Username),
		EnvironmentID: &envID,
		Metadata:      metadata,
	})
	if err != nil {
		return fmt.Errorf("failed to persist synced event: %w", err)
	}
	return nil
}
