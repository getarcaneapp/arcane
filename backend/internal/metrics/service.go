package metrics

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/shirou/gopsutil/v4/cpu"
	"go.uber.org/fx"

	mobyContainer "github.com/moby/moby/api/types/container"

	kit "kit.getarcane.app"
	"kit.getarcane.app/docker"

	containerInternal "getarcane.dev/arcane/v3/internal/container"
	"getarcane.dev/arcane/v3/internal/database"
	dockerInternal "getarcane.dev/arcane/v3/internal/docker"
	eventInternal "getarcane.dev/arcane/v3/internal/event"
	"getarcane.dev/arcane/v3/internal/metrics/children/alerts"
	"getarcane.dev/arcane/v3/internal/middleware"
	notificationInternal "getarcane.dev/arcane/v3/internal/notification"
	projectInternal "getarcane.dev/arcane/v3/internal/project"
	settingsInternal "getarcane.dev/arcane/v3/internal/settings"
	systemInternal "getarcane.dev/arcane/v3/internal/system"
	"getarcane.dev/arcane/v3/pkg/authz"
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
	// Four waves of 16 workers at up to six seconds each fit the 30s Docker batch timeout.
	containerSampleBatchSize = 64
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

func (s *MetricsService) SampleInterval(ctx context.Context) time.Duration {
	return max(time.Duration(s.settingsService.GetIntSetting(ctx, "metricsSampleInterval"))*time.Second, minSampleInterval)
}

// Sample records the host and every running container in one transaction.
// A sample never outlives the sampling interval, so a slow Docker daemon cannot pile up ticks.
func (s *MetricsService) Sample(ctx context.Context) error {
	s.sampleMu.Lock()
	defer s.sampleMu.Unlock()

	history := s.settingsService.IsFeatureEnabled(ctx, types.FeatureMetricsHistory)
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
			Memory:         types.UsagePercent(float64(host.MemoryUsed), float64(host.MemoryTotal)),
			Disk:           types.UsagePercent(float64(host.DiskUsed), float64(host.DiskTotal)),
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

	return s.db.InTx(ctx, func(tx *database.Queries) error {
		if createErr := tx.CreateHostMetricSample(ctx, host); createErr != nil {
			return fmt.Errorf("record host metrics: %w", createErr)
		}
		if createErr := tx.InsertRows(ctx, (*database.Queries).CreateContainerMetricSample, containers); createErr != nil {
			return fmt.Errorf("record container metrics: %w", createErr)
		}
		return nil
	})
}

func (s *MetricsService) sampleHost(ctx context.Context, now time.Time) (database.CreateHostMetricSampleParams, []types.HostDiskUsage, error) {
	times, err := cpu.TimesWithContext(ctx, false)
	if err != nil || len(times) == 0 {
		return database.CreateHostMetricSampleParams{}, nil, fmt.Errorf("read host CPU times: %w", err)
	}
	previous := s.host
	if previous == nil {
		// The first sample has no earlier reading to diff against, so it measures a short window instead.
		baseline := times[0]
		select {
		case <-ctx.Done():
			return database.CreateHostMetricSampleParams{}, nil, ctx.Err()
		case <-time.After(firstCPUWindow):
		}
		if times, err = cpu.TimesWithContext(ctx, false); err != nil || len(times) == 0 {
			return database.CreateHostMetricSampleParams{}, nil, fmt.Errorf("read host CPU times: %w", err)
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
	return database.CreateHostMetricSampleParams{
		ID:                uuid.NewV7().String(),
		CreatedAt:         now,
		UpdatedAt:         new(time.Now().UTC()),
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
		MemoryUsed:        int64(min(stats.MemoryUsage, math.MaxInt64)),
		MemoryTotal:       int64(min(stats.MemoryTotal, math.MaxInt64)),
		DiskUsed:          int64(min(stats.DiskUsage, math.MaxInt64)),
		DiskTotal:         int64(min(stats.DiskTotal, math.MaxInt64)),
	}, stats.Disks, nil
}

func (s *MetricsService) sampleContainers(ctx context.Context, now time.Time, interval time.Duration) ([]database.CreateContainerMetricSampleParams, error) {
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
	rows := make([]database.CreateContainerMetricSampleParams, 0, len(samples))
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
		rows = append(rows, database.CreateContainerMetricSampleParams{
			ID:             uuid.NewV7().String(),
			CreatedAt:      now,
			UpdatedAt:      new(time.Now().UTC()),
			SampledAt:      now.Unix(),
			ProjectID:      projectIDs[docker.ComposeProjectLabel(running[id].Labels)],
			NetRxRate:      rate(previous.rx, sample.NetworkRxBytes, elapsed),
			NetTxRate:      rate(previous.tx, sample.NetworkTxBytes, elapsed),
			BlockReadRate:  rate(previous.blockRead, sample.BlockReadBytes, elapsed),
			BlockWriteRate: rate(previous.blockWrite, sample.BlockWriteBytes, elapsed),
			ContainerID:    id,
			ContainerName:  docker.ContainerNameFromNames(running[id].Names),
			CPUPercent:     kit.FromPtr(sample.CPUPercent),
			MemoryUsed:     int64(min(sample.MemoryUsageBytes, math.MaxInt64)),
			MemoryLimit:    int64(min(sample.MemoryLimitBytes, math.MaxInt64)),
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
	for _, table := range []struct {
		oldest       func(context.Context) (int64, error)
		deleteBefore func(context.Context, int64) (int64, error)
	}{
		{oldest: s.db.GetOldestContainerMetricSampleTime, deleteBefore: s.db.DeleteContainerMetricSamplesBefore},
		{oldest: s.db.GetOldestHostMetricSampleTime, deleteBefore: s.db.DeleteHostMetricSamplesBefore},
	} {
		for {
			oldest, err := table.oldest(ctx)
			if errors.Is(err, sql.ErrNoRows) || err == nil && oldest >= cutoff {
				break
			}
			if err != nil {
				return deleted, fmt.Errorf("find oldest metric sample: %w", err)
			}
			count, err := table.deleteBefore(ctx, min(oldest+int64(pruneStep.Seconds()), cutoff))
			if err != nil {
				return deleted, fmt.Errorf("delete metric samples: %w", err)
			}
			if count == 0 {
				break
			}
			deleted += count
		}
	}
	return deleted, nil
}

// HostHistory charts the host over a range, alongside the disks from the latest sample.
func (s *MetricsService) HostHistory(ctx context.Context, r types.MetricsRange) (types.HostMetricsHistory, error) {
	window := newHistoryWindow(time.Now(), r, s.SampleInterval(ctx))
	rows, err := s.db.ListHostMetricBuckets(ctx, database.ListHostMetricBucketsParams{
		BucketSeconds: window.bucketSeconds,
		RangeStart:    window.from.Unix(),
		RangeEnd:      window.to.Unix(),
	})
	if err != nil {
		return types.HostMetricsHistory{}, fmt.Errorf("query host metrics: %w", err)
	}
	points := make([]types.HostMetricPoint, 0, len(rows))
	for _, row := range rows {
		points = append(points, hostPoint(row))
	}
	//exhaustruct:enforce
	return types.HostMetricsHistory{
		MetricsHistory: newHistory(window, s.settingsService.IsFeatureEnabled(ctx, types.FeatureMetricsHistory), points),
		Disks:          kit.FromPtr(s.latestDisks.Load()),
	}, nil
}

func (s *MetricsService) ContainerHistory(ctx context.Context, containerID string, r types.MetricsRange) (types.MetricsHistory[types.ResourceMetricPoint], error) {
	window := newHistoryWindow(time.Now(), r, s.SampleInterval(ctx))
	rows, err := s.db.ListContainerMetricBuckets(ctx, database.ListContainerMetricBucketsParams{
		ContainerID:   strings.TrimSpace(containerID),
		BucketSeconds: window.bucketSeconds,
		RangeStart:    window.from.Unix(),
		RangeEnd:      window.to.Unix(),
	})
	if err != nil {
		return types.MetricsHistory[types.ResourceMetricPoint]{}, fmt.Errorf("query container metrics: %w", err)
	}
	points := make([]types.ResourceMetricPoint, 0, len(rows))
	for _, row := range rows {
		points = append(points, resourcePoint(database.ListProjectMetricBucketsRow(row)))
	}
	return newHistory(window, s.settingsService.IsFeatureEnabled(ctx, types.FeatureMetricsHistory), points), nil
}

func (s *MetricsService) ProjectHistory(ctx context.Context, projectID string, r types.MetricsRange) (types.MetricsHistory[types.ResourceMetricPoint], error) {
	if _, err := s.projectService.GetProjectFromDatabaseByID(ctx, projectID); err != nil {
		return types.MetricsHistory[types.ResourceMetricPoint]{}, err
	}
	window := newHistoryWindow(time.Now(), r, s.SampleInterval(ctx))
	rows, err := s.db.ListProjectMetricBuckets(ctx, database.ListProjectMetricBucketsParams{
		ProjectID:     &projectID,
		BucketSeconds: window.bucketSeconds,
		RangeStart:    window.from.Unix(),
		RangeEnd:      window.to.Unix(),
	})
	if err != nil {
		return types.MetricsHistory[types.ResourceMetricPoint]{}, fmt.Errorf("query container metrics: %w", err)
	}
	points := make([]types.ResourceMetricPoint, 0, len(rows))
	for _, row := range rows {
		points = append(points, resourcePoint(row))
	}
	return newHistory(window, s.settingsService.IsFeatureEnabled(ctx, types.FeatureMetricsHistory), points), nil
}

// ProjectBreakdown partitions the window-averaged host CPU and memory budget across tracked projects and untracked containers.
func (s *MetricsService) ProjectBreakdown(ctx context.Context, r types.MetricsRange) (types.ProjectMetricsBreakdown, error) {
	window := newHistoryWindow(time.Now(), r, s.SampleInterval(ctx))
	fromUnix, toUnix := window.from.Unix(), window.to.Unix()

	hostSummary, err := s.db.GetHostMetricsSummary(ctx, database.GetHostMetricsSummaryParams{
		RangeStart: fromUnix,
		RangeEnd:   toUnix,
	})
	if err != nil {
		return types.ProjectMetricsBreakdown{}, fmt.Errorf("query host metrics summary: %w", err)
	}

	hostCPU := kit.FromPtr(hostSummary.CPUPercent)
	hostMemUsed := kit.FromPtr(hostSummary.MemoryUsed)
	hostMemTotal := kit.FromPtr(hostSummary.MemoryTotal)

	//exhaustruct:enforce
	result := types.ProjectMetricsBreakdown{
		From:                  window.from.UTC(),
		To:                    window.to.UTC(),
		Untracked:             nil,
		Projects:              []types.ProjectMetricsBreakdownItem{},
		HostCPUPercent:        hostCPU,
		HostMemoryUsedBytes:   uint64(hostMemUsed),
		HostMemoryTotalBytes:  uint64(hostMemTotal),
		HostMemoryPercent:     types.UsagePercent(hostMemUsed, hostMemTotal),
		SampleIntervalSeconds: int(window.sampleInterval.Seconds()),
		Enabled:               s.settingsService.IsFeatureEnabled(ctx, types.FeatureMetricsHistory),
	}

	allowedIDs := middleware.AllowedProjectIDs(ctx, types.LocalDockerEnvironmentID, authz.PermProjectsList)
	if allowedIDs != nil && len(allowedIDs) == 0 {
		return result, nil
	}

	containerTicks, err := s.db.CountContainerMetricTicks(ctx, database.CountContainerMetricTicksParams{
		RangeStart: fromUnix,
		RangeEnd:   toUnix,
	})
	if err != nil {
		return types.ProjectMetricsBreakdown{}, fmt.Errorf("count container metric ticks: %w", err)
	}

	rows, err := s.db.ListProjectMetricsBreakdown(ctx, database.ListProjectMetricsBreakdownParams{
		RangeStart: fromUnix,
		RangeEnd:   toUnix,
	})
	if err != nil {
		return types.ProjectMetricsBreakdown{}, fmt.Errorf("query project metrics breakdown: %w", err)
	}
	if len(rows) == 0 {
		return result, nil
	}

	refs, err := s.projectService.ListProjectReferences(ctx)
	if err != nil {
		return types.ProjectMetricsBreakdown{}, fmt.Errorf("list project references for metrics breakdown: %w", err)
	}
	namesByID := make(map[string]string, len(refs))
	for _, ref := range refs {
		namesByID[ref.ID] = ref.Name
	}

	denom := float64(max(hostSummary.SampleCount, containerTicks, 1))
	projects := make([]types.ProjectMetricsBreakdownItem, 0, len(rows))
	var untrackedCPU, untrackedPeakCPU, untrackedMem, untrackedPeakMem float64
	var untrackedContainers int
	var hasUntracked bool

	for _, row := range rows {
		totalCPU := kit.FromPtr(row.TotalCPUPercent)
		peakCPU := kit.FromPtr(row.PeakCPUPercent)
		totalMem := kit.FromPtr(row.TotalMemoryUsed)
		peakMem := kit.FromPtr(row.PeakMemoryUsed)
		if row.ProjectID != "" {
			if name, ok := namesByID[row.ProjectID]; ok {
				if allowedIDs != nil && !slices.Contains(allowedIDs, row.ProjectID) {
					continue
				}
				avgMem := totalMem / denom
				//exhaustruct:enforce
				projects = append(projects, types.ProjectMetricsBreakdownItem{
					ProjectID:           row.ProjectID,
					ProjectName:         name,
					CPUPercent:          totalCPU / denom,
					PeakCPUPercent:      peakCPU,
					MemoryUsedBytes:     uint64(avgMem),
					PeakMemoryUsedBytes: uint64(peakMem),
					MemoryPercent:       types.UsagePercent(avgMem, hostMemTotal),
					Containers:          int(row.Containers),
				})
				continue
			}
		}
		if allowedIDs == nil {
			hasUntracked = true
			untrackedCPU += totalCPU
			untrackedPeakCPU = min(100, untrackedPeakCPU+peakCPU)
			untrackedMem += totalMem
			untrackedPeakMem += peakMem
			untrackedContainers += int(row.Containers)
		}
	}

	slices.SortFunc(projects, func(a, b types.ProjectMetricsBreakdownItem) int {
		return cmp.Or(
			cmp.Compare(b.MemoryUsedBytes, a.MemoryUsedBytes),
			cmp.Compare(b.CPUPercent, a.CPUPercent),
			cmp.Compare(strings.ToLower(a.ProjectName), strings.ToLower(b.ProjectName)),
		)
	})
	result.Projects = projects

	if hasUntracked {
		avgUntrackedMem := untrackedMem / denom
		//exhaustruct:enforce
		result.Untracked = &types.UntrackedMetricsUsage{
			CPUPercent:          untrackedCPU / denom,
			PeakCPUPercent:      untrackedPeakCPU,
			MemoryUsedBytes:     uint64(avgUntrackedMem),
			PeakMemoryUsedBytes: uint64(untrackedPeakMem),
			MemoryPercent:       types.UsagePercent(avgUntrackedMem, hostMemTotal),
			Containers:          untrackedContainers,
		}
	}

	return result, nil
}
