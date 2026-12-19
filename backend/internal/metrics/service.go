package metrics

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"go.uber.org/fx"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	mobyContainer "github.com/moby/moby/api/types/container"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"

	containerInternal "getarcane.dev/arcane/v3/internal/container"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/metrics/children/alerts"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	systemInternal "getarcane.dev/arcane/v3/internal/system"
	"getarcane.dev/types/v3"
)

type (
	MetricsService struct {
		db               *database.DB
		systemService    *systemInternal.SystemService
		containerService *containerInternal.ContainerService
		dockerService    *dockerInternal.DockerClientService
		settingsService  *settingsInternal.SettingsService
		projectService   *projectInternal.ProjectService
		// Disks from the latest sample, served with the host history.
		latestDisks atomic.Pointer[[]types.HostDiskUsage]
		alerts      *alerts.Service

		// Previous cumulative readings, so each sample stores rates rather than counters.
		host       *hostCounters
		containers map[string]containerCounters
		sampleMu   sync.Mutex
	}

	MetricsServiceParams struct {
		fx.In

		DB                  *database.DB
		SystemService       *systemInternal.SystemService
		ContainerService    *containerInternal.ContainerService
		DockerService       *dockerInternal.DockerClientService
		SettingsService     *settingsInternal.SettingsService
		ProjectService      *projectInternal.ProjectService
		EventService        *eventInternal.EventService
		NotificationService *notificationInternal.NotificationService
	}
)

const (
	firstCPUWindow        = 500 * time.Millisecond
	containerSampleMaxAge = 5 * time.Second
	// Eight waves of 16 workers at up to three seconds each fit the 30s Docker batch timeout.
	containerSampleBatchSize = 128
	insertBatchSize          = 200
)

func NewMetricsService(p MetricsServiceParams) *MetricsService {
	return &MetricsService{
		db:               p.DB,
		systemService:    p.SystemService,
		containerService: p.ContainerService,
		dockerService:    p.DockerService,
		settingsService:  p.SettingsService,
		projectService:   p.ProjectService,
		alerts: alerts.NewService(alerts.ServiceParams{
			SettingsService:     p.SettingsService,
			EventService:        p.EventService,
			NotificationService: p.NotificationService,
		}),
		containers: map[string]containerCounters{},
	}
}

func (s *MetricsService) Enabled(ctx context.Context) bool {
	return s.settingsService.IsFeatureEnabled(ctx, types.FeatureMetricsHistory)
}

func (s *MetricsService) SampleInterval(ctx context.Context) time.Duration {
	return max(time.Duration(s.settingsService.GetIntSetting(ctx, "metricsSampleInterval"))*time.Second, minSampleInterval)
}

// Sample records the host and every running container in one transaction.
// A sample never outlives the sampling interval, so a slow Docker daemon cannot pile up ticks.
func (s *MetricsService) Sample(ctx context.Context) error {
	s.sampleMu.Lock()
	defer s.sampleMu.Unlock()

	history := s.Enabled(ctx)
	checkAlerts := s.settingsService.GetBoolSetting(ctx, "metricsAlertsEnabled")
	if !history {
		clear(s.containers)
	}
	if !checkAlerts {
		s.alerts.Reset()
		if !history {
			s.host = nil
			s.latestDisks.Store(nil)
			return nil
		}
	}
	interval := s.SampleInterval(ctx)
	ctx, cancel := context.WithTimeout(ctx, interval)
	defer cancel()
	now := time.Now()
	defer func() {
		slog.DebugContext(ctx, "Sampled metrics", "duration", time.Since(now).String())
	}()
	host, disks, err := s.sampleHost(ctx, now)
	if err != nil {
		return err
	}
	// Published and evaluated before the write so history disks and alerts stay current even if the database is busy.
	s.latestDisks.Store(&disks)
	if checkAlerts {
		s.alerts.Evaluate(ctx, alerts.Reading{
			At:             now,
			MaxGap:         staleSnapshotIntervals * interval,
			Disks:          disks,
			CPUTemperature: host.CPUTemperature,
			CPU:            host.CPUPercent,
			Memory:         types.UsagePercent(host.MemoryUsed, host.MemoryTotal),
			Disk:           types.UsagePercent(host.DiskUsed, host.DiskTotal),
		})
	}
	if !history {
		return nil
	}
	containers, err := s.sampleContainers(ctx, now, interval)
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
		BaseModel:         database.BaseModel{ID: "", CreatedAt: now, UpdatedAt: nil},
		NetRxRate:         rate(previous.rx, stats.NetworkRxBytes, elapsed),
		NetTxRate:         rate(previous.tx, stats.NetworkTxBytes, elapsed),
		CPUTemperature:    stats.CPUTemperature,
		MemoryTemperature: stats.MemoryTemperature,
		DiskTemperature:   stats.DiskTemperature,
		SampledAt:         now.Unix(),
		CPUPercent:        stats.CPUUsage,
		Load1:             stats.LoadAverage1,
		Load5:             stats.LoadAverage5,
		Load15:            stats.LoadAverage15,
		MemoryUsed:        stats.MemoryUsage,
		MemoryTotal:       stats.MemoryTotal,
		DiskUsed:          stats.DiskUsage,
		DiskTotal:         stats.DiskTotal,
	}, stats.Disks, nil
}

func (s *MetricsService) sampleContainers(ctx context.Context, now time.Time, interval time.Duration) ([]ContainerMetricSample, error) {
	// Reserve the last quarter for project lookups and persisting completed samples.
	collectCtx, cancel := context.WithDeadline(ctx, now.Add(interval-interval/4))
	defer cancel()
	summaries, err := s.dockerService.ListContainers(collectCtx, false)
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
	samples := make(map[string]*types.ContainerResourceSample, len(ids))
	for batch := range slices.Chunk(ids, containerSampleBatchSize) {
		batchSamples, sampleErr := s.containerService.SampleResources(collectCtx, batch, containerInternal.ResourceSampleOptions{
			MaxAge:          containerSampleMaxAge,
			WaitForBaseline: true,
		})
		maps.Copy(samples, batchSamples)
		if sampleErr != nil {
			err = fmt.Errorf("sample container resources: %w", sampleErr)
			break
		}
	}

	projectNames := make(map[string]struct{})
	for id, sample := range samples {
		if name := docker.ComposeProjectLabel(running[id].Labels); sample != nil && name != "" {
			projectNames[name] = struct{}{}
		}
	}
	// Samples keep the project ID, so history survives a compose rename; untracked projects stay nil.
	projectIDs := s.projectService.ProjectIDsByComposeName(ctx, slices.Collect(maps.Keys(projectNames)))

	current := make(map[string]containerCounters, len(samples))
	rows := make([]ContainerMetricSample, 0, len(samples))
	for id, sample := range samples {
		if sample == nil {
			continue
		}
		previous, seen := s.containers[id]
		measuredAt := cmp.Or(sample.SampleTime, now)
		elapsed := measuredAt.Sub(previous.at)
		if !seen {
			elapsed = 0
		}
		current[id] = containerCounters{
			at:         measuredAt,
			rx:         sample.NetworkRxBytes,
			tx:         sample.NetworkTxBytes,
			blockRead:  sample.BlockReadBytes,
			blockWrite: sample.BlockWriteBytes,
		}
		//exhaustruct:enforce
		rows = append(rows, ContainerMetricSample{
			BaseModel:      database.BaseModel{ID: "", CreatedAt: now, UpdatedAt: nil},
			ProjectID:      projectIDs[docker.ComposeProjectLabel(running[id].Labels)],
			NetRxRate:      rate(previous.rx, sample.NetworkRxBytes, elapsed),
			NetTxRate:      rate(previous.tx, sample.NetworkTxBytes, elapsed),
			BlockReadRate:  rate(previous.blockRead, sample.BlockReadBytes, elapsed),
			BlockWriteRate: rate(previous.blockWrite, sample.BlockWriteBytes, elapsed),
			ContainerID:    id,
			ContainerName:  docker.ContainerNameFromNames(running[id].Names),
			SampledAt:      now.Unix(),
			CPUPercent:     kit.FromPtr(sample.CPUPercent),
			MemoryUsed:     sample.MemoryUsageBytes,
			MemoryLimit:    sample.MemoryLimitBytes,
		})
	}
	// Dropping stopped containers keeps a restart from diffing against stale counters.
	s.containers = current
	return rows, err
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
		MetricsHistory: newHistory(window, s.Enabled(ctx), points),
		Disks:          kit.FromPtr(s.latestDisks.Load()),
	}, nil
}

func (s *MetricsService) ContainerHistory(ctx context.Context, containerID string, r types.MetricsRange) (types.MetricsHistory[types.ResourceMetricPoint], error) {
	return s.resourceHistory(ctx, r, "container_id = ?", strings.TrimSpace(containerID))
}

func (s *MetricsService) ProjectHistory(ctx context.Context, projectID string, r types.MetricsRange) (types.MetricsHistory[types.ResourceMetricPoint], error) {
	if _, err := s.projectService.GetProjectFromDatabaseByID(ctx, projectID); err != nil {
		return types.MetricsHistory[types.ResourceMetricPoint]{}, err
	}
	return s.resourceHistory(ctx, r, "project_id = ?", projectID)
}

func (s *MetricsService) resourceHistory(ctx context.Context, r types.MetricsRange, filter string, value any) (types.MetricsHistory[types.ResourceMetricPoint], error) {
	window := newHistoryWindow(time.Now(), r, s.SampleInterval(ctx))
	var rows []resourceBucketRow
	query := fmt.Sprintf(resourceHistoryQuery, filter)
	if err := s.db.WithContext(ctx).Raw(query, window.bucketSeconds, window.bucketSeconds, value, window.from.Unix(), window.to.Unix()).Scan(&rows).Error; err != nil {
		return types.MetricsHistory[types.ResourceMetricPoint]{}, fmt.Errorf("query container metrics: %w", err)
	}
	points := make([]types.ResourceMetricPoint, 0, len(rows))
	for _, row := range rows {
		points = append(points, resourcePoint(row))
	}
	return newHistory(window, s.Enabled(ctx), points), nil
}
