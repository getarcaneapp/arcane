package handlers

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/sse"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"kit.getarcane.app/docker/streams/agg"

	activityInternal "getarcane.dev/arcane/v3/internal/activity"
	environmentInternal "getarcane.dev/arcane/v3/internal/environment"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/middleware"
	systemInternal "getarcane.dev/arcane/v3/internal/system"
	versionInternal "getarcane.dev/arcane/v3/internal/version"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
	"getarcane.dev/arcane/v3/pkg/httpx"
	"getarcane.dev/arcane/v3/pkg/logging"
	"getarcane.dev/types/v3"
)

type (
	StreamParams struct {
		API                huma.API
		ActivityHandler    *activityInternal.ActivityHandler
		EnvironmentHandler *environmentInternal.EnvironmentHandler
		EventService       *eventInternal.EventService
		VersionService     *versionInternal.VersionService
		SystemService      *systemInternal.SystemService
	}

	StreamHandler struct {
		events      *eventInternal.EventService
		activity    *activityInternal.ActivityHandler
		environment *environmentInternal.EnvironmentHandler
		version     *versionInternal.VersionService
		system      *systemInternal.SystemService
	}

	StreamClientInput struct {
		Channels string `query:"channels" doc:"Comma-separated channels to subscribe to: environments, activities, events, version, arcane-upgrade"`
		Limit    int    `query:"limit" default:"0" doc:"Maximum activities to include in each activities-channel snapshot"`
	}
)

const (
	clientStreamHeartbeatInterval = 15 * time.Second
	clientStreamDeadPeerTimeout   = 45 * time.Second
	clientStreamEventBuffer       = 64
	clientStreamChannelBuffer     = 16
)

var streamChannelConditions = authz.PermissionConditions{
	{
		In:         authz.ConditionInQuery,
		Field:      "channels",
		Value:      types.StreamChannelActivities,
		Permission: authz.PermActivitiesList,
	},
	{
		In:         authz.ConditionInQuery,
		Field:      "channels",
		Value:      types.StreamChannelUpgrade,
		Permission: authz.PermSystemRead,
	},
}

func RegisterStream(p StreamParams) {
	h := &StreamHandler{
		events:      p.EventService,
		activity:    p.ActivityHandler,
		environment: p.EnvironmentHandler,
		version:     p.VersionService,
		system:      p.SystemService,
	}

	meter := otel.Meter(logging.InstrumentationName)
	connections, err := meter.Int64UpDownCounter("arcane.sse.connections",
		metric.WithDescription("Open client SSE stream connections"), metric.WithUnit("{connection}"))
	if err != nil {
		otel.Handle(err)
	}

	sse.Register(p.API, huma.Operation{
		OperationID: "streamClient",
		Method:      http.MethodGet,
		Path:        "/stream",
		Summary:     "Multiplexed client stream",
		Description: "Streams the requested channels (environments, activities, events, version, arcane-upgrade) as JSON envelopes over a single Server-Sent Events connection",
		Tags:        []string{"Stream"},
		Security:    handlerutil.DefaultOperationSecurity(),
		Metadata:    map[string]any{authz.MetaPermissionConditions: streamChannelConditions},
		Middlewares: huma.Middlewares{func(ctx huma.Context, next func(huma.Context)) {
			httpx.SetStreamHeaders(ctx)
			// The HTTP tracing middleware skips streams, so the lifetime span is a root unless the client sent a traceparent.
			carrier := propagation.MapCarrier{}
			for _, field := range otel.GetTextMapPropagator().Fields() {
				if value := ctx.Header(field); value != "" {
					carrier[field] = value
				}
			}
			parent := otel.GetTextMapPropagator().Extract(ctx.Context(), carrier)
			_, span := otel.Tracer(logging.InstrumentationName).Start(parent, "sse "+ctx.Operation().Path,
				trace.WithSpanKind(trace.SpanKindServer),
				trace.WithAttributes(
					attribute.String("http.route", ctx.Operation().Path),
					attribute.String("arcane.sse.channels", ctx.Query("channels")),
					attribute.String("client.address", ctx.RemoteAddr()),
				))
			metricCtx := context.WithoutCancel(ctx.Context())
			connections.Add(metricCtx, 1)
			defer func() {
				connections.Add(metricCtx, -1)
				span.End()
			}()
			next(ctx)
		}},
		// Ungated: each channel checks its own permission; a caller with none gets a heartbeat-only stream.
	}, map[string]any{"message": types.StreamEvent{}}, h.StreamClient)
}

func (h *StreamHandler) StreamClient(ctx context.Context, input *StreamClientInput, send sse.Sender) {
	ps, _ := middleware.PermissionsFromContext(ctx)
	releaseDeadPeerTimeout, timeoutErr := httpx.AcquireDeadPeerTimeout(ctx, clientStreamDeadPeerTimeout)
	if timeoutErr != nil {
		slog.DebugContext(ctx, "could not bound client stream dead-peer timeout", "error", timeoutErr)
	}
	defer releaseDeadPeerTimeout()
	if err := send.Comment("connected"); err != nil {
		slog.DebugContext(ctx, "client stream disconnected", "error", err)
		return
	}

	requested := make(map[string]bool, 6)
	for name := range strings.SplitSeq(input.Channels, ",") {
		if trimmed := strings.TrimSpace(strings.ToLower(name)); trimmed != "" {
			requested[trimmed] = true
		}
	}
	producers := make([]agg.Producer[types.StreamEvent], 0, 6)

	if requested[types.StreamChannelEnvironments] {
		// Ungated like listEnvironments; the producer filters to the caller's accessible environments.
		producers = append(producers, forwardStreamChannel(
			types.StreamChannelEnvironments,
			func(channel string, event types.EnvironmentStreamEvent) types.StreamEvent {
				return types.StreamEvent{Channel: channel, Environment: &event, Timestamp: event.Timestamp}
			},
			func(producerCtx context.Context, events chan<- types.EnvironmentStreamEvent) {
				h.environment.RunStreamProducer(producerCtx, ps, events)
			},
		))
	}

	if requested[types.StreamChannelActivities] {
		wrapActivity := func(channel string, event types.ActivityStreamEvent) types.StreamEvent {
			return types.StreamEvent{Channel: channel, Activity: &event, Timestamp: event.Timestamp}
		}
		activityPerms := streamChannelConditions.Required("channels", types.StreamChannelActivities)
		if !slices.ContainsFunc(activityPerms, func(perm string) bool {
			return !ps.Allows(perm, environmentInternal.LocalEnvironmentID)
		}) {
			producers = append(producers, forwardStreamChannel(
				types.StreamChannelActivities, wrapActivity,
				func(producerCtx context.Context, events chan<- types.ActivityStreamEvent) {
					h.activity.RunLocalStreamProducer(producerCtx, input.Limit, events)
				},
			))
		}
		if !slices.ContainsFunc(activityPerms, func(perm string) bool {
			return !ps.AllowsAny(perm)
		}) {
			producers = append(producers, forwardStreamChannel(
				types.StreamChannelActivities, wrapActivity,
				func(producerCtx context.Context, events chan<- types.ActivityStreamEvent) {
					h.activity.RunRemoteStreamPollers(producerCtx, ps, input.Limit, events)
				},
			))
		}
	}

	if requested[types.StreamChannelEvents] {
		producers = append(producers, forwardStreamChannel(
			types.StreamChannelEvents,
			func(channel string, event types.EventStreamEvent) types.StreamEvent {
				return types.StreamEvent{Channel: channel, EventLog: &event, Timestamp: event.Timestamp}
			},
			func(producerCtx context.Context, events chan<- types.EventStreamEvent) {
				h.events.RunStreamProducer(producerCtx, ps, events)
			},
		))
	}

	if requested[types.StreamChannelEvents] || requested[types.StreamChannelActivities] {
		producers = append(producers, func(producerCtx context.Context, _ chan<- types.StreamEvent) {
			h.environment.RunRemoteChangePollers(producerCtx, ps)
		})
	}

	if requested[types.StreamChannelVersion] {
		// Ungated like GET /app/version.
		producers = append(producers, forwardStreamChannel(
			types.StreamChannelVersion,
			func(channel string, event types.VersionStreamEvent) types.StreamEvent {
				return types.StreamEvent{Channel: channel, Version: &event, Timestamp: event.Timestamp}
			},
			h.version.RunStreamProducer,
		))
	}

	if requested[types.StreamChannelUpgrade] && !slices.ContainsFunc(streamChannelConditions.Required("channels", types.StreamChannelUpgrade), func(perm string) bool {
		return !ps.Allows(perm, environmentInternal.LocalEnvironmentID)
	}) {
		producers = append(producers, forwardStreamChannel(
			types.StreamChannelUpgrade,
			func(channel string, job types.UpgradeJob) types.StreamEvent {
				job.Results = slices.DeleteFunc(slices.Clone(job.Results), func(r types.UpgradeJobResult) bool {
					return !ps.Allows(authz.PermSystemRead, r.EnvironmentID)
				})
				return types.StreamEvent{Channel: channel, Upgrade: &job, Timestamp: time.Now()}
			},
			h.system.RunUpgradeStreamProducer,
		))
	}

	streamCtx, cancel := context.WithCancel(ctx)
	events := make(chan types.StreamEvent, clientStreamEventBuffer)
	var running sync.WaitGroup
	for _, producer := range producers {
		running.Go(func() {
			producer(streamCtx, events)
		})
	}
	defer running.Wait()
	defer cancel()

	heartbeat := time.NewTicker(clientStreamHeartbeatInterval)
	defer heartbeat.Stop()

	for {
		var envelope types.StreamEvent
		select {
		case <-streamCtx.Done():
			return
		case envelope = <-events:
		case <-heartbeat.C:
			envelope = types.StreamEvent{Type: "heartbeat", Timestamp: time.Now()}
		}
		if streamCtx.Err() != nil {
			return
		}
		if err := send.Data(envelope); err != nil {
			slog.DebugContext(ctx, "client stream disconnected", "error", err)
			return
		}
	}
}

func forwardStreamChannel[T any](
	channel string,
	wrap func(string, T) types.StreamEvent,
	producer func(context.Context, chan<- T),
) agg.Producer[types.StreamEvent] {
	return func(ctx context.Context, out chan<- types.StreamEvent) {
		inner := make(chan T, clientStreamChannelBuffer)

		var worker sync.WaitGroup
		worker.Go(func() {
			defer close(inner)
			producer(ctx, inner)
		})
		defer worker.Wait()

		for event := range inner {
			if !agg.Send(ctx, out, wrap(channel, event)) {
				return
			}
		}
	}
}
