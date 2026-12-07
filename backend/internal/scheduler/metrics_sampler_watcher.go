package scheduler

import (
	"context"
	"log/slog"
	"time"

	"getarcane.dev/arcane/v3/internal/metrics"
	"getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/types/v3"
)

// MetricsSamplerWatcher records metrics on a ticker; it is a watcher rather than a cron job so it
// can sample below a minute without writing a scheduler run for every tick.
type MetricsSamplerWatcher struct {
	metricsService  *metrics.MetricsService
	settingsService *settings.SettingsService
}

const MetricsSamplerName = "metrics-sampler"

func NewMetricsSamplerWatcher(metricsService *metrics.MetricsService, settingsService *settings.SettingsService) *MetricsSamplerWatcher {
	return &MetricsSamplerWatcher{metricsService: metricsService, settingsService: settingsService}
}

func (w *MetricsSamplerWatcher) Name() string { return MetricsSamplerName }

func (w *MetricsSamplerWatcher) Start(ctx context.Context) error {
	changed := make(chan struct{}, 1)
	unsubscribe := w.settingsService.SubscribeSettingsChanges([]string{"metricsEnabled", "metricsSampleInterval"}, func([]types.SettingUpdate) {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	defer unsubscribe()

	interval := w.metricsService.SampleInterval(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	w.sample(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
			if next := w.metricsService.SampleInterval(ctx); next != interval {
				interval = next
				ticker.Reset(interval)
			}
		case <-ticker.C:
			w.sample(ctx)
		}
	}
}

func (w *MetricsSamplerWatcher) RunNow(ctx context.Context) error {
	return w.metricsService.Sample(ctx)
}

func (w *MetricsSamplerWatcher) sample(ctx context.Context) {
	if !w.metricsService.Enabled(ctx) {
		return
	}
	if err := w.metricsService.Sample(ctx); err != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "Failed to record metrics sample", "error", err)
	}
}
