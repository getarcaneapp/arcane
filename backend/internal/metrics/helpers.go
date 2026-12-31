package metrics

import (
	"time"

	"github.com/shirou/gopsutil/v4/cpu"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type (
	hostCounters struct {
		at     time.Time
		cpu    cpu.TimesStat
		rx, tx uint64
	}

	containerCounters struct {
		at                            time.Time
		rx, tx, blockRead, blockWrite uint64
	}

	historyWindow struct {
		from, to       time.Time
		sampleInterval time.Duration
		bucketSeconds  int64
	}
)

const (
	maxHistoryPoints = 300
	// A snapshot older than this many sampling intervals means sampling stopped.
	staleSnapshotIntervals = 3
	minSampleInterval      = 10 * time.Second
	pruneStep              = time.Hour
)

// rate is the per-second growth of a cumulative counter; nil without an earlier reading or after a counter reset.
func rate(previous, current uint64, elapsed time.Duration) *float64 {
	if elapsed <= 0 || current < previous {
		return nil
	}
	return new(float64(current-previous) / elapsed.Seconds())
}

// cpuBusyPercent is the share of non-idle CPU time between two cumulative readings.
func cpuBusyPercent(previous, current cpu.TimesStat) float64 {
	busy := func(t cpu.TimesStat) (float64, float64) {
		// Guest time is already part of User on Linux.
		total := t.User + t.System + t.Idle + t.Nice + t.Iowait + t.Irq + t.Softirq + t.Steal
		return total - t.Idle - t.Iowait, total
	}
	previousBusy, previousTotal := busy(previous)
	currentBusy, currentTotal := busy(current)
	if currentTotal <= previousTotal {
		return 0
	}
	return min(max((currentBusy-previousBusy)/(currentTotal-previousTotal)*100, 0), 100)
}

func newHistoryWindow(now time.Time, r types.MetricsRange, sampleInterval time.Duration) historyWindow {
	span := r.Duration()
	bucket := max(int64(sampleInterval.Seconds()), int64((span / maxHistoryPoints).Seconds()), 1)
	return historyWindow{from: now.Add(-span), to: now, sampleInterval: sampleInterval, bucketSeconds: bucket}
}

func hostPoint(row database.ListHostMetricBucketsRow) types.HostMetricPoint {
	//exhaustruct:enforce
	return types.HostMetricPoint{
		Timestamp:               time.Unix(row.Bucket, 0).UTC(),
		NetworkRxBytesPerSecond: row.NetRxRate,
		NetworkTxBytesPerSecond: row.NetTxRate,
		CPUTemperature:          row.CPUTemperature,
		MemoryTemperature:       row.MemoryTemperature,
		DiskTemperature:         row.DiskTemperature,
		CPUPercent:              row.CPUPercent,
		MemoryPercent:           types.UsagePercent(row.MemoryUsed, row.MemoryTotal),
		DiskPercent:             types.UsagePercent(row.DiskUsed, row.DiskTotal),
		LoadAverage1:            row.Load1,
		LoadAverage5:            row.Load5,
		LoadAverage15:           row.Load15,
		MemoryUsedBytes:         uint64(row.MemoryUsed),
		MemoryTotalBytes:        uint64(row.MemoryTotal),
		DiskUsedBytes:           uint64(row.DiskUsed),
		DiskTotalBytes:          uint64(row.DiskTotal),
	}
}

func resourcePoint(row database.ListProjectMetricBucketsRow) types.ResourceMetricPoint {
	//exhaustruct:enforce
	return types.ResourceMetricPoint{
		Timestamp:                time.Unix(row.Bucket, 0).UTC(),
		NetworkRxBytesPerSecond:  row.NetRxRate,
		NetworkTxBytesPerSecond:  row.NetTxRate,
		BlockReadBytesPerSecond:  row.BlockReadRate,
		BlockWriteBytesPerSecond: row.BlockWriteRate,
		CPUPercent:               row.CPUPercent,
		MemoryUsedBytes:          uint64(row.MemoryUsed),
		MemoryLimitBytes:         uint64(row.MemoryLimit),
		Containers:               int(row.Containers),
	}
}

func newHistory[T any](window historyWindow, enabled bool, points []T) types.MetricsHistory[T] {
	//exhaustruct:enforce
	return types.MetricsHistory[T]{
		From:                  window.from.UTC(),
		To:                    window.to.UTC(),
		Points:                points,
		BucketSeconds:         int(window.bucketSeconds),
		SampleIntervalSeconds: int(window.sampleInterval.Seconds()),
		Enabled:               enabled,
	}
}
