package metrics

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	mobyContainer "github.com/moby/moby/api/types/container"
	"github.com/shirou/gopsutil/v4/cpu"
	"go.uber.org/fx"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"

	"getarcane.dev/arcane/v3/internal/container"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	"getarcane.dev/arcane/v3/internal/environment"
	"getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/metrics/children/alerts"
	"getarcane.dev/arcane/v3/internal/notification"
	"getarcane.dev/arcane/v3/internal/project"
	"getarcane.dev/arcane/v3/internal/settings"
	"getarcane.dev/arcane/v3/internal/system"
	"getarcane.dev/types/v3"
)

type (
	MetricsService struct {
		db               *database.DB
		systemService    *system.SystemService
		containerService *container.ContainerService
		dockerService    *dockerInternal.DockerClientService
		settingsService  *settings.SettingsService
		projectService   *project.ProjectService
		localHostStats   *environment.LocalHostStats
		alerts           *alerts.Service

		// Previous cumulative readings, so each sample stores rates rather than counters.
		host       *hostCounters
		containers map[string]containerCounters
		sampleMu   sync.Mutex
	}

	MetricsServiceParams struct {
		fx.In

		DB                  *database.DB
		SystemService       *system.SystemService
		ContainerService    *container.ContainerService
		DockerService       *dockerInternal.DockerClientService
		SettingsService     *settings.SettingsService
		ProjectService      *project.ProjectService
		LocalHostStats      *environment.LocalHostStats
		EventService        *event.EventService
		NotificationService *notification.NotificationService
	}
)

const (
	firstCPUWindow        = 500 * time.Millisecond
	containerSampleMaxAge = 5 * time.Second
	insertBatchSize       = 200
)

func NewMetricsService(p MetricsServiceParams) *MetricsService {
	return &MetricsService{
		db:               p.DB,
		systemService:    p.SystemService,
		containerService: p.ContainerService,
		dockerService:    p.DockerService,
		settingsService:  p.SettingsService,
		projectService:   p.ProjectService,
		localHostStats:   p.LocalHostStats,
		alerts: alerts.NewService(alerts.ServiceParams{
			SettingsService:     p.SettingsService,
			EventService:        p.EventService,
			NotificationService: p.NotificationService,
		}),
		containers: map[string]containerCounters{},
	}
}

func (s *MetricsService) Enabled(ctx context.Context) bool {
	return s.settingsService.GetBoolSetting(ctx, "metricsEnabled")
}

func (s *MetricsService) SampleInterval(ctx context.Context) time.Duration {
	return max(time.Duration(s.settingsService.GetIntSetting(ctx, "metricsSampleInterval"))*time.Second, minSampleInterval)
}

// LatestHostStats returns the most recent host sample while it is fresh, for the agents list.
func (s *MetricsService) LatestHostStats() *types.HostStatsSnapshot {
	return s.localHostStats.Load()
}

// Sample records the host and every running container in one transaction.
// A sample never outlives the sampling interval, so a slow Docker daemon cannot pile up ticks.
func (s *MetricsService) Sample(ctx context.Context) error {
	s.sampleMu.Lock()
	defer s.sampleMu.Unlock()

	interval := s.SampleInterval(ctx)
	ctx, cancel := context.WithTimeout(ctx, interval)
	defer cancel()
	started := time.Now()
	defer func() {
		slog.DebugContext(ctx, "Recorded metrics sample", "duration", time.Since(started).String())
	}()

	now := time.Now()
	host, disks, err := s.sampleHost(ctx, now)
	if err != nil {
		return err
	}
	// Published and evaluated before the write so the agents list and alerts stay current even if the database is busy.
	snapshot := hostSnapshot(host, disks)
	s.localHostStats.Store(snapshot, staleSnapshotIntervals*interval)
	// The fullest disk alerts on its own: a full data disk would otherwise hide behind a roomy total.
	diskTarget, diskPercent := fullestDisk(disks, snapshot.DiskPercent)
	s.alerts.Evaluate(ctx, alerts.Reading{At: now, CPU: snapshot.CPUPercent, Memory: snapshot.MemoryPercent, Disk: diskPercent, DiskTarget: diskTarget})
	containers, err := s.sampleContainers(ctx, now)
	if err != nil {
		// Keep the host reading when Docker is unavailable.
		slog.WarnContext(ctx, "Failed to sample container metrics", "error", err)
	}

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if createErr := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&host).Error; createErr != nil {
			return fmt.Errorf("record host metrics: %w", createErr)
		}
		if len(containers) == 0 {
			return nil
		}
		if createErr := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(containers, insertBatchSize).Error; createErr != nil {
			return fmt.Errorf("record container metrics: %w", createErr)
		}
		return nil
	})
}

func (s *MetricsService) sampleHost(ctx context.Context, now time.Time) (HostMetricSample, []types.HostDiskUsage, error) {
	times, err := cpu.TimesWithContext(ctx, false)
	if err != nil || len(times) == 0 {
		return HostMetricSample{}, nil, fmt.Errorf("read host CPU times: %w", err)
	}
	previous := s.host
	if previous == nil {
		// The first sample has no earlier reading to diff against, so it measures a short window instead.
		baseline := times[0]
		select {
		case <-ctx.Done():
			return HostMetricSample{}, nil, ctx.Err()
		case <-time.After(firstCPUWindow):
		}
		if times, err = cpu.TimesWithContext(ctx, false); err != nil || len(times) == 0 {
			return HostMetricSample{}, nil, fmt.Errorf("read host CPU times: %w", err)
		}
		previous = &hostCounters{cpu: baseline}
	}

	stats := s.systemService.HostStats(ctx, cpuBusyPercent(previous.cpu, times[0]))
	elapsed := now.Sub(previous.at)
	if previous.at.IsZero() {
		elapsed = 0
	}
	s.host = &hostCounters{at: now, cpu: times[0], rx: stats.NetworkRxBytes, tx: stats.NetworkTxBytes}

	//exhaustruct:enforce
	return HostMetricSample{
		NetRxRate:   rate(previous.rx, stats.NetworkRxBytes, elapsed),
		NetTxRate:   rate(previous.tx, stats.NetworkTxBytes, elapsed),
		SampledAt:   now.Unix(),
		CPUPercent:  stats.CPUUsage,
		Load1:       stats.LoadAverage1,
		Load5:       stats.LoadAverage5,
		Load15:      stats.LoadAverage15,
		MemoryUsed:  stats.MemoryUsage,
		MemoryTotal: stats.MemoryTotal,
		DiskUsed:    stats.DiskUsage,
		DiskTotal:   stats.DiskTotal,
	}, stats.Disks, nil
}

func (s *MetricsService) sampleContainers(ctx context.Context, now time.Time) ([]ContainerMetricSample, error) {
	summaries, err := s.dockerService.ListContainers(ctx, false)
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	running := make(map[string]mobyContainer.Summary, len(summaries))
	ids := make([]string, 0, len(summaries))
	for _, summary := range summaries {
		if summary.State == mobyContainer.StateRunning {
			running[summary.ID] = summary
			ids = append(ids, summary.ID)
		}
	}
	samples, err := s.containerService.SampleResources(ctx, ids, containerSampleMaxAge)
	if err != nil {
		return nil, fmt.Errorf("sample container resources: %w", err)
	}

	current := make(map[string]containerCounters, len(samples))
	rows := make([]ContainerMetricSample, 0, len(samples))
	for id, sample := range samples {
		if sample == nil {
			continue
		}
		previous, seen := s.containers[id]
		elapsed := now.Sub(previous.at)
		if !seen {
			elapsed = 0
		}
		current[id] = containerCounters{
			at:         now,
			rx:         sample.NetworkRxBytes,
			tx:         sample.NetworkTxBytes,
			blockRead:  sample.BlockReadBytes,
			blockWrite: sample.BlockWriteBytes,
		}
		var composeProject *string
		if name := docker.ComposeProjectLabel(running[id].Labels); name != "" {
			composeProject = new(name)
		}
		//exhaustruct:enforce
		rows = append(rows, ContainerMetricSample{
			Project:        composeProject,
			NetRxRate:      rate(previous.rx, sample.NetworkRxBytes, elapsed),
			NetTxRate:      rate(previous.tx, sample.NetworkTxBytes, elapsed),
			BlockReadRate:  rate(previous.blockRead, sample.BlockReadBytes, elapsed),
			BlockWriteRate: rate(previous.blockWrite, sample.BlockWriteBytes, elapsed),
			ContainerID:    id,
			ContainerName:  docker.ContainerNameFromNames(running[id].Names),
			SampledAt:      now.Unix(),
			CPUPercent:     sample.CPUPercent,
			MemoryUsed:     sample.MemoryUsageBytes,
			MemoryLimit:    sample.MemoryLimitBytes,
		})
	}
	// Dropping stopped containers keeps a restart from diffing against stale counters.
	s.containers = current
	return rows, nil
}

// Prune deletes samples older than the retention window, an hour of samples per statement so other writers are not blocked.
func (s *MetricsService) Prune(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays).Unix()
	var deleted int64
	for _, model := range []any{&ContainerMetricSample{}, &HostMetricSample{}} {
		var oldest *int64
		if err := s.db.WithContext(ctx).Model(model).Select("MIN(sampled_at)").Scan(&oldest).Error; err != nil {
			return deleted, fmt.Errorf("find oldest metric sample: %w", err)
		}
		for bound := kit.FromPtr(oldest); oldest != nil && bound < cutoff; {
			bound = min(bound+int64(pruneStep.Seconds()), cutoff)
			result := s.db.WithContext(ctx).Where("sampled_at < ?", bound).Delete(model)
			if result.Error != nil {
				return deleted, fmt.Errorf("delete metric samples: %w", result.Error)
			}
			deleted += result.RowsAffected
		}
	}
	return deleted, nil
}

// HostHistory charts the host over a range, alongside the disks from the latest sample.
func (s *MetricsService) HostHistory(ctx context.Context, r types.MetricsRange) (types.HostMetricsHistory, error) {
	window := newHistoryWindow(time.Now(), r, s.SampleInterval(ctx))
	var rows []hostBucketRow
	if err := s.db.WithContext(ctx).Raw(hostHistoryQuery, window.bucketSeconds, window.bucketSeconds, window.from.Unix(), window.to.Unix()).Scan(&rows).Error; err != nil {
		return types.HostMetricsHistory{}, fmt.Errorf("query host metrics: %w", err)
	}
	points := make([]types.HostMetricPoint, 0, len(rows))
	for _, row := range rows {
		points = append(points, hostPoint(row))
	}
	//exhaustruct:enforce
	return types.HostMetricsHistory{
		MetricsHistory: newHistory(window, s.SampleInterval(ctx), s.Enabled(ctx), points),
		Disks:          kit.FromPtr(s.LatestHostStats()).Disks,
	}, nil
}

func (s *MetricsService) ContainerHistory(ctx context.Context, containerID string, r types.MetricsRange) (types.MetricsHistory[types.ResourceMetricPoint], error) {
	window := newHistoryWindow(time.Now(), r, s.SampleInterval(ctx))
	return s.resourceHistory(ctx, window, "container_id = ?", strings.TrimSpace(containerID))
}

func (s *MetricsService) ProjectHistory(ctx context.Context, projectID string, r types.MetricsRange) (types.MetricsHistory[types.ResourceMetricPoint], error) {
	if _, err := s.projectService.GetProjectFromDatabaseByID(ctx, projectID); err != nil {
		return types.MetricsHistory[types.ResourceMetricPoint]{}, err
	}
	window := newHistoryWindow(time.Now(), r, s.SampleInterval(ctx))
	labels, err := s.projectLabels(ctx, projectID, window.from.Unix())
	if err != nil {
		return types.MetricsHistory[types.ResourceMetricPoint]{}, err
	}
	return s.resourceHistory(ctx, window, "project IN ?", labels)
}

// projectLabels finds the compose project labels recorded for a project; a compose file's name: key can make them differ from the project name.
func (s *MetricsService) projectLabels(ctx context.Context, projectID string, from int64) ([]string, error) {
	var labels []string
	if err := s.db.WithContext(ctx).Model(&ContainerMetricSample{}).Where("project IS NOT NULL AND sampled_at >= ?", from).Distinct().Pluck("project", &labels).Error; err != nil {
		return nil, fmt.Errorf("list recorded projects: %w", err)
	}
	matched := make([]string, 0, 1)
	for _, label := range labels {
		if projectModel, err := s.projectService.GetProjectByComposeName(ctx, label); err == nil && projectModel.ID == projectID {
			matched = append(matched, label)
		}
	}
	return matched, nil
}

func (s *MetricsService) resourceHistory(ctx context.Context, window historyWindow, filter string, value any) (types.MetricsHistory[types.ResourceMetricPoint], error) {
	var rows []resourceBucketRow
	query := fmt.Sprintf(resourceHistoryQuery, filter)
	if err := s.db.WithContext(ctx).Raw(query, window.bucketSeconds, window.bucketSeconds, value, window.from.Unix(), window.to.Unix()).Scan(&rows).Error; err != nil {
		return types.MetricsHistory[types.ResourceMetricPoint]{}, fmt.Errorf("query container metrics: %w", err)
	}
	points := make([]types.ResourceMetricPoint, 0, len(rows))
	for _, row := range rows {
		points = append(points, resourcePoint(row))
	}
	return newHistory(window, s.SampleInterval(ctx), s.Enabled(ctx), points), nil
}
