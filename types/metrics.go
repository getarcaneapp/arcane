package types

import "time"

type (
	MetricsRange string

	MetricsAlertMetric string

	// HostMetricPoint averages host samples over one bucket.
	HostMetricPoint struct {
		Timestamp               time.Time `json:"timestamp"`
		NetworkRxBytesPerSecond *float64  `json:"networkRxBytesPerSecond" doc:"Null when no sample in the bucket had a rate"`
		NetworkTxBytesPerSecond *float64  `json:"networkTxBytesPerSecond" doc:"Null when no sample in the bucket had a rate"`
		CPUTemperature          *float64  `json:"cpuTemperature,omitempty"`
		MemoryTemperature       *float64  `json:"memoryTemperature,omitempty"`
		DiskTemperature         *float64  `json:"diskTemperature,omitempty"`
		CPUPercent              float64   `json:"cpuPercent"`
		MemoryPercent           float64   `json:"memoryPercent"`
		DiskPercent             float64   `json:"diskPercent"`
		LoadAverage1            float64   `json:"loadAverage1"`
		LoadAverage5            float64   `json:"loadAverage5"`
		LoadAverage15           float64   `json:"loadAverage15"`
		MemoryUsedBytes         uint64    `json:"memoryUsedBytes"`
		MemoryTotalBytes        uint64    `json:"memoryTotalBytes"`
		DiskUsedBytes           uint64    `json:"diskUsedBytes"`
		DiskTotalBytes          uint64    `json:"diskTotalBytes"`
	}

	// ResourceMetricPoint averages container samples over one bucket; for a project, containers are summed per sample first.
	ResourceMetricPoint struct {
		Timestamp                time.Time `json:"timestamp"`
		NetworkRxBytesPerSecond  *float64  `json:"networkRxBytesPerSecond" doc:"Null when no sample in the bucket had a rate"`
		NetworkTxBytesPerSecond  *float64  `json:"networkTxBytesPerSecond" doc:"Null when no sample in the bucket had a rate"`
		BlockReadBytesPerSecond  *float64  `json:"blockReadBytesPerSecond" doc:"Null when no sample in the bucket had a rate"`
		BlockWriteBytesPerSecond *float64  `json:"blockWriteBytesPerSecond" doc:"Null when no sample in the bucket had a rate"`
		CPUPercent               float64   `json:"cpuPercent"`
		MemoryUsedBytes          uint64    `json:"memoryUsedBytes"`
		MemoryLimitBytes         uint64    `json:"memoryLimitBytes"`
		Containers               int       `json:"containers" doc:"Most containers sampled at once in the bucket"`
	}

	// HostDiskUsage is one filesystem visible to Arcane; bind mounts of the same filesystem count once.
	HostDiskUsage struct {
		Mountpoint string `json:"mountpoint" doc:"Where Arcane sees the filesystem; the main disk shows the configured disk usage path"`
		Device     string `json:"device"`
		Fstype     string `json:"fstype"`
		UsedBytes  uint64 `json:"usedBytes"`
		TotalBytes uint64 `json:"totalBytes"`
	}

	// HostMetricsHistory adds the current disks to the host history; the history itself charts their total.
	HostMetricsHistory struct {
		Disks []HostDiskUsage `json:"disks,omitempty"`

		MetricsHistory[HostMetricPoint] `json:",inline"`
	}

	// HostStatsSnapshot is an environment's most recent host sample, shown in the agents list.
	HostStatsSnapshot struct {
		SampledAt               time.Time `json:"sampledAt"`
		NetworkRxBytesPerSecond *float64  `json:"networkRxBytesPerSecond,omitempty"`
		NetworkTxBytesPerSecond *float64  `json:"networkTxBytesPerSecond,omitempty"`
		CPUTemperature          *float64  `json:"cpuTemperature,omitempty"`
		MemoryTemperature       *float64  `json:"memoryTemperature,omitempty"`
		DiskTemperature         *float64  `json:"diskTemperature,omitempty"`
		// Disks breaks the disk totals down per filesystem; older agents omit it.
		Disks         []HostDiskUsage `json:"disks,omitzero"`
		CPUPercent    float64         `json:"cpuPercent"`
		MemoryPercent float64         `json:"memoryPercent"`
		DiskPercent   float64         `json:"diskPercent"`
		LoadAverage1  float64         `json:"loadAverage1"`
		LoadAverage5  float64         `json:"loadAverage5"`
		LoadAverage15 float64         `json:"loadAverage15"`
		// Byte counts back the agents list's hover details; older agents omit them.
		MemoryUsedBytes  uint64 `json:"memoryUsedBytes,omitzero"`
		MemoryTotalBytes uint64 `json:"memoryTotalBytes,omitzero"`
		DiskUsedBytes    uint64 `json:"diskUsedBytes,omitzero"`
		DiskTotalBytes   uint64 `json:"diskTotalBytes,omitzero"`
	}

	MetricsHistory[T any] struct {
		From                  time.Time `json:"from"`
		To                    time.Time `json:"to"`
		Points                []T       `json:"points"`
		BucketSeconds         int       `json:"bucketSeconds" doc:"Width of each point's bucket; a wider gap between points means no samples"`
		SampleIntervalSeconds int       `json:"sampleIntervalSeconds"`
		Enabled               bool      `json:"enabled" doc:"Whether metrics collection is currently enabled on this environment"`
	}
)

const (
	MetricsAlertMetricCPU            MetricsAlertMetric = "cpu"
	MetricsAlertMetricMemory         MetricsAlertMetric = "memory"
	MetricsAlertMetricDisk           MetricsAlertMetric = "disk"
	MetricsAlertMetricCPUTemperature MetricsAlertMetric = "cpu_temperature"

	MetricsRange1Hour  MetricsRange = "1h"
	MetricsRange6Hours MetricsRange = "6h"
	MetricsRange1Day   MetricsRange = "24h"
	MetricsRange7Days  MetricsRange = "7d"
)

// Duration returns the window the range covers, defaulting to one hour.
func (r MetricsRange) Duration() time.Duration {
	switch r {
	case MetricsRange6Hours:
		return 6 * time.Hour
	case MetricsRange1Day:
		return 24 * time.Hour
	case MetricsRange7Days:
		return 7 * 24 * time.Hour
	default:
		return time.Hour
	}
}

// UsagePercent returns used as a percentage of total, or 0 when total is not positive.
func UsagePercent[T ~uint64 | ~float64](used, total T) float64 {
	if total <= 0 {
		return 0
	}
	return float64(used) / float64(total) * 100
}
