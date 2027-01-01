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

	MetricsHistory[T any] struct {
		From                  time.Time `json:"from"`
		To                    time.Time `json:"to"`
		Points                []T       `json:"points"`
		BucketSeconds         int       `json:"bucketSeconds" doc:"Width of each point's bucket; a wider gap between points means no samples"`
		SampleIntervalSeconds int       `json:"sampleIntervalSeconds"`
		Enabled               bool      `json:"enabled" doc:"Whether metrics collection is currently enabled on this environment"`
	}

	// ProjectMetricsBreakdownItem reports a tracked project's averaged and peak usage within the host budget.
	ProjectMetricsBreakdownItem struct {
		ProjectID           string  `json:"projectId"`
		ProjectName         string  `json:"projectName"`
		CPUPercent          float64 `json:"cpuPercent" doc:"Average share of total host CPU (0-100) across the window"`
		PeakCPUPercent      float64 `json:"peakCpuPercent" doc:"Highest single-sample share of total host CPU in the window"`
		MemoryUsedBytes     uint64  `json:"memoryUsedBytes" doc:"Average memory used across the window in bytes"`
		PeakMemoryUsedBytes uint64  `json:"peakMemoryUsedBytes" doc:"Highest single-sample memory used in the window in bytes"`
		MemoryPercent       float64 `json:"memoryPercent" doc:"Average share of total host memory (0-100) across the window"`
		Containers          int     `json:"containers" doc:"Most containers sampled at once in the window"`
	}

	// UntrackedMetricsUsage summarizes standalone or untracked compose containers over the window.
	UntrackedMetricsUsage struct {
		CPUPercent          float64 `json:"cpuPercent"`
		PeakCPUPercent      float64 `json:"peakCpuPercent"`
		MemoryUsedBytes     uint64  `json:"memoryUsedBytes"`
		PeakMemoryUsedBytes uint64  `json:"peakMemoryUsedBytes"`
		MemoryPercent       float64 `json:"memoryPercent"`
		Containers          int     `json:"containers"`
	}

	// ProjectMetricsBreakdown partitions an environment's averaged host CPU and memory budget by project.
	ProjectMetricsBreakdown struct {
		From                  time.Time                     `json:"from"`
		To                    time.Time                     `json:"to"`
		Untracked             *UntrackedMetricsUsage        `json:"untracked,omitempty" doc:"Standalone or untracked compose containers, omitted when none were sampled or caller has project-scoped access"`
		Projects              []ProjectMetricsBreakdownItem `json:"projects"`
		HostCPUPercent        float64                       `json:"hostCpuPercent" doc:"Average host CPU usage (0-100) over the window"`
		HostMemoryUsedBytes   uint64                        `json:"hostMemoryUsedBytes" doc:"Average host memory used over the window"`
		HostMemoryTotalBytes  uint64                        `json:"hostMemoryTotalBytes" doc:"Average host total memory budget over the window"`
		HostMemoryPercent     float64                       `json:"hostMemoryPercent" doc:"Average host memory usage (0-100) over the window"`
		SampleIntervalSeconds int                           `json:"sampleIntervalSeconds"`
		Enabled               bool                          `json:"enabled" doc:"Whether metrics collection is currently enabled on this environment"`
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
