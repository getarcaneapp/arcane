package alerts

import (
	"context"
	"log/slog"
	"sync"
	"time"

	kit "kit.getarcane.app"

	eventInternal "getarcane.dev/arcane/v3/internal/event"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/types/v3"
)

type (
	// Service raises an alert when a host metric stays above its threshold and clears it once the metric recovers.
	// State lives in memory: after a restart a still-breached metric alerts again once.
	Service struct {
		settingsService     *settingsInternal.SettingsService
		eventService        *eventInternal.EventService
		notificationService *notificationInternal.NotificationService
		states              map[types.MetricsAlertMetric]*metricState
		lastReading         time.Time
		mu                  sync.Mutex
	}

	ServiceParams struct {
		SettingsService     *settingsInternal.SettingsService
		EventService        *eventInternal.EventService
		NotificationService *notificationInternal.NotificationService
	}

	// Reading is one host sample, as percentages. The fullest of Disks alerts on its own, since a full
	// data disk would otherwise hide behind a roomy total; Disk is the total, used when Disks is empty.
	Reading struct {
		CPUTemperature *float64
		At             time.Time
		Disks          []types.HostDiskUsage
		// MaxGap is the longest pause between readings that still counts as continuous sampling.
		MaxGap time.Duration
		CPU    float64
		Memory float64
		Disk   float64
	}

	pendingAlert struct {
		progress notificationInternal.DeliveryProgress
		alert    types.NotificationDispatchMetricsAlert
	}

	metricState struct {
		breachedSince time.Time
		pending       *pendingAlert
		// target is the disk that fired, so its recovery names the same disk.
		target  string
		firing  bool
		sending bool
	}

	config struct {
		thresholds map[types.MetricsAlertMetric]float64
		duration   time.Duration
	}
)

const (
	// A firing alert clears only this many points below its threshold, so a metric hovering at the line does not flap.
	recoveryMargin = 5
	deliverTimeout = 30 * time.Second
)

func NewService(p ServiceParams) *Service {
	return &Service{
		settingsService:     p.SettingsService,
		eventService:        p.EventService,
		notificationService: p.NotificationService,
		states:              map[types.MetricsAlertMetric]*metricState{},
	}
}

// Reset discards pending thresholds and deliveries when alerts are disabled.
func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.states)
	s.lastReading = time.Time{}
}

// Evaluate checks a reading against the thresholds and delivers any alert or recovery in the background.
func (s *Service) Evaluate(ctx context.Context, reading Reading) {
	cfg := s.config(ctx)

	s.mu.Lock()
	defer s.mu.Unlock()
	// Time nobody sampled is not sustained usage, so a gap restarts the clock on pending alerts.
	if reading.At.Sub(s.lastReading) > reading.MaxGap {
		for _, state := range s.states {
			state.breachedSince = time.Time{}
		}
	}
	s.lastReading = reading.At

	diskPercent, fullestDisk := diskPercents(reading.Disks)
	values := map[types.MetricsAlertMetric]float64{
		types.MetricsAlertMetricCPU:    reading.CPU,
		types.MetricsAlertMetricMemory: reading.Memory,
		types.MetricsAlertMetricDisk:   kit.Ternary(fullestDisk == "", reading.Disk, diskPercent[fullestDisk]),
	}
	if reading.CPUTemperature != nil {
		values[types.MetricsAlertMetricCPUTemperature] = *reading.CPUTemperature
	} else if cfg.thresholds[types.MetricsAlertMetricCPUTemperature] <= 0 {
		delete(s.states, types.MetricsAlertMetricCPUTemperature)
	} else if state := s.states[types.MetricsAlertMetricCPUTemperature]; state != nil {
		// Missing temperature readings must reset the sustained breach window so gaps do not cause false alerts.
		state.breachedSince = time.Time{}
	}
	for metric, value := range values {
		threshold := cfg.thresholds[metric]
		if threshold <= 0 {
			delete(s.states, metric)
			continue
		}
		state := s.states[metric]
		if state == nil {
			state = &metricState{}
			s.states[metric] = state
		}
		if next, changed := advance(state, value, threshold, cfg.duration, reading.At); changed {
			if metric == types.MetricsAlertMetricDisk {
				if next == transitionFired {
					state.target = fullestDisk
				} else if firedPercent, mounted := diskPercent[state.target]; mounted {
					value = firedPercent
				}
			}
			alert := types.NotificationDispatchMetricsAlert{ //exhaustruct:enforce
				Metric:          metric,
				Target:          state.target,
				Value:           value,
				Threshold:       threshold,
				DurationMinutes: int(cfg.duration.Minutes()),
				Resolved:        next == transitionResolved,
			}
			state.pending = &pendingAlert{alert: alert}
			go s.recordEvent(context.WithoutCancel(ctx), alert)
		}
		// Retry on the next reading, but never overlap sends for one metric.
		if state.pending != nil && !state.sending {
			state.sending = true
			go s.deliver(context.WithoutCancel(ctx), state, state.pending)
		}
	}
}

func (s *Service) config(ctx context.Context) config {
	return config{
		thresholds: map[types.MetricsAlertMetric]float64{
			types.MetricsAlertMetricCPU:            float64(s.settingsService.GetIntSetting(ctx, "metricsAlertCpuPercent")),
			types.MetricsAlertMetricMemory:         float64(s.settingsService.GetIntSetting(ctx, "metricsAlertMemoryPercent")),
			types.MetricsAlertMetricDisk:           float64(s.settingsService.GetIntSetting(ctx, "metricsAlertDiskPercent")),
			types.MetricsAlertMetricCPUTemperature: float64(s.settingsService.GetIntSetting(ctx, "metricsAlertCpuTemperature")),
		},
		duration: time.Duration(max(s.settingsService.GetIntSetting(ctx, "metricsAlertDurationMinutes"), 1)) * time.Minute,
	}
}

func (s *Service) recordEvent(ctx context.Context, alert types.NotificationDispatchMetricsAlert) {
	ctx, cancel := context.WithTimeout(ctx, deliverTimeout)
	defer cancel()

	eventType, severity := eventInternal.EventTypeMetricsThresholdExceeded, eventInternal.EventSeverityWarning
	if alert.Resolved {
		eventType, severity = eventInternal.EventTypeMetricsThresholdResolved, eventInternal.EventSeveritySuccess
	}
	if _, err := s.eventService.CreateEvent(ctx, eventInternal.CreateEventRequest{
		Type:          eventType,
		Severity:      severity,
		Title:         alertTitle(alert),
		Description:   alertDescription(alert),
		EnvironmentID: new(types.LocalDockerEnvironmentID),
		Metadata:      alertMetadata(alert),
	}); err != nil {
		slog.WarnContext(ctx, "Failed to record metrics alert event", "metric", alert.Metric, "error", err)
	}
}

func (s *Service) deliver(ctx context.Context, state *metricState, pending *pendingAlert) {
	ctx, cancel := context.WithTimeout(ctx, deliverTimeout)
	defer cancel()
	err := s.notificationService.SendMetricsAlertNotification(ctx, pending.alert, &pending.progress)
	if err != nil {
		slog.WarnContext(ctx, "Failed to send metrics alert notification", "metric", pending.alert.Metric, "error", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state.sending = false
	// A new transition may have superseded this one while delivery was in flight.
	if err == nil && state.pending == pending {
		state.pending = nil
	}
}
