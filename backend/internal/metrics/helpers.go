package metrics

import (
	"time"

	"github.com/shirou/gopsutil/v4/cpu"

	"getarcane.dev/types/v3"
)

type (
	hostBucketRow struct {
		NetRxRate   *float64 `gorm:"column:net_rx_rate"`
		NetTxRate   *float64 `gorm:"column:net_tx_rate"`
		Bucket      int64    `gorm:"column:bucket"`
		CPUPercent  float64  `gorm:"column:cpu_percent"`
		MemoryUsed  float64  `gorm:"column:memory_used"`
		MemoryTotal float64  `gorm:"column:memory_total"`
		DiskUsed    float64  `gorm:"column:disk_used"`
		DiskTotal   float64  `gorm:"column:disk_total"`
		Load1       float64  `gorm:"column:load1"`
		Load5       float64  `gorm:"column:load5"`
		Load15      float64  `gorm:"column:load15"`
	}

	resourceBucketRow struct {
		NetRxRate      *float64 `gorm:"column:net_rx_rate"`
		NetTxRate      *float64 `gorm:"column:net_tx_rate"`
		BlockReadRate  *float64 `gorm:"column:block_read_rate"`
		BlockWriteRate *float64 `gorm:"column:block_write_rate"`
		Bucket         int64    `gorm:"column:bucket"`
		CPUPercent     float64  `gorm:"column:cpu_percent"`
		MemoryUsed     float64  `gorm:"column:memory_used"`
		MemoryLimit    float64  `gorm:"column:memory_limit"`
		Containers     int      `gorm:"column:containers"`
	}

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
		from, to      time.Time
		bucketSeconds int64
	}
)

const (
	maxHistoryPoints = 300
	// A snapshot older than this many sampling intervals means sampling stopped.
	staleSnapshotIntervals = 3
	minSampleInterval      = 10 * time.Second
	pruneStep              = time.Hour

	hostHistoryQuery = `SELECT (sampled_at / ?) * ? AS bucket,
	AVG(cpu_percent) AS cpu_percent, AVG(memory_used) AS memory_used, AVG(memory_total) AS memory_total,
	AVG(disk_used) AS disk_used, AVG(disk_total) AS disk_total,
	AVG(load1) AS load1, AVG(load5) AS load5, AVG(load15) AS load15,
	AVG(net_rx_rate) AS net_rx_rate, AVG(net_tx_rate) AS net_tx_rate
FROM host_metric_samples
WHERE sampled_at >= ? AND sampled_at <= ?
GROUP BY bucket
ORDER BY bucket`

	// Containers sampled in one tick share sampled_at, so the inner query totals a project per tick before bucketing.
	resourceHistoryQuery = `SELECT (t.sampled_at / ?) * ? AS bucket,
	AVG(t.cpu_percent) AS cpu_percent, AVG(t.memory_used) AS memory_used, AVG(t.memory_limit) AS memory_limit,
	AVG(t.net_rx_rate) AS net_rx_rate, AVG(t.net_tx_rate) AS net_tx_rate,
	AVG(t.block_read_rate) AS block_read_rate, AVG(t.block_write_rate) AS block_write_rate,
	MAX(t.containers) AS containers
FROM (
	SELECT sampled_at,
		SUM(cpu_percent) AS cpu_percent, SUM(memory_used) AS memory_used, SUM(memory_limit) AS memory_limit,
		SUM(net_rx_rate) AS net_rx_rate, SUM(net_tx_rate) AS net_tx_rate,
		SUM(block_read_rate) AS block_read_rate, SUM(block_write_rate) AS block_write_rate,
		COUNT(*) AS containers
	FROM container_metric_samples
	WHERE %s AND sampled_at >= ? AND sampled_at <= ?
	GROUP BY sampled_at
) AS t
GROUP BY bucket
ORDER BY bucket`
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
	return historyWindow{from: now.Add(-span), to: now, bucketSeconds: bucket}
}

func hostSnapshot(host HostMetricSample, disks []types.HostDiskUsage) *types.HostStatsSnapshot {
	//exhaustruct:enforce
	return &types.HostStatsSnapshot{
		SampledAt:               time.Unix(host.SampledAt, 0).UTC(),
		NetworkRxBytesPerSecond: host.NetRxRate,
		NetworkTxBytesPerSecond: host.NetTxRate,
		CPUPercent:              host.CPUPercent,
		MemoryPercent:           percent(float64(host.MemoryUsed), float64(host.MemoryTotal)),
		DiskPercent:             percent(float64(host.DiskUsed), float64(host.DiskTotal)),
		LoadAverage1:            host.Load1,
		LoadAverage5:            host.Load5,
		LoadAverage15:           host.Load15,
		MemoryUsedBytes:         host.MemoryUsed,
		MemoryTotalBytes:        host.MemoryTotal,
		DiskUsedBytes:           host.DiskUsed,
		DiskTotalBytes:          host.DiskTotal,
		Disks:                   disks,
	}
}

// fullestDisk picks the disk closest to full; without a per-disk breakdown it falls back to the total.
func fullestDisk(disks []types.HostDiskUsage, totalPercent float64) (string, float64) {
	target, fullest := "", -1.0
	for _, d := range disks {
		if used := percent(float64(d.UsedBytes), float64(d.TotalBytes)); used > fullest {
			target, fullest = d.Mountpoint, used
		}
	}
	if fullest < 0 {
		return "", totalPercent
	}
	return target, fullest
}

func percent(used, total float64) float64 {
	if total <= 0 {
		return 0
	}
	return used / total * 100
}

func hostPoint(row hostBucketRow) types.HostMetricPoint {
	//exhaustruct:enforce
	return types.HostMetricPoint{
		Timestamp:               time.Unix(row.Bucket, 0).UTC(),
		NetworkRxBytesPerSecond: row.NetRxRate,
		NetworkTxBytesPerSecond: row.NetTxRate,
		CPUPercent:              row.CPUPercent,
		MemoryPercent:           percent(row.MemoryUsed, row.MemoryTotal),
		DiskPercent:             percent(row.DiskUsed, row.DiskTotal),
		LoadAverage1:            row.Load1,
		LoadAverage5:            row.Load5,
		LoadAverage15:           row.Load15,
		MemoryUsedBytes:         uint64(row.MemoryUsed),
		MemoryTotalBytes:        uint64(row.MemoryTotal),
		DiskUsedBytes:           uint64(row.DiskUsed),
		DiskTotalBytes:          uint64(row.DiskTotal),
	}
}

func resourcePoint(row resourceBucketRow) types.ResourceMetricPoint {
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
		Containers:               row.Containers,
	}
}

func newHistory[T any](window historyWindow, sampleInterval time.Duration, enabled bool, points []T) types.MetricsHistory[T] {
	//exhaustruct:enforce
	return types.MetricsHistory[T]{
		From:                  window.from.UTC(),
		To:                    window.to.UTC(),
		Points:                points,
		BucketSeconds:         int(window.bucketSeconds),
		SampleIntervalSeconds: int(sampleInterval.Seconds()),
		Enabled:               enabled,
	}
}
