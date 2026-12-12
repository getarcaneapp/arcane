export type MetricsRange = '1h' | '6h' | '24h' | '7d';

export interface HostMetricPoint {
	timestamp: string;
	networkRxBytesPerSecond: number | null;
	networkTxBytesPerSecond: number | null;
	cpuTemperature?: number;
	memoryTemperature?: number;
	diskTemperature?: number;
	cpuPercent: number;
	memoryPercent: number;
	diskPercent: number;
	loadAverage1: number;
	loadAverage5: number;
	loadAverage15: number;
	memoryUsedBytes: number;
	memoryTotalBytes: number;
	diskUsedBytes: number;
	diskTotalBytes: number;
}

export interface ResourceMetricPoint {
	timestamp: string;
	networkRxBytesPerSecond: number | null;
	networkTxBytesPerSecond: number | null;
	blockReadBytesPerSecond: number | null;
	blockWriteBytesPerSecond: number | null;
	cpuPercent: number;
	memoryUsedBytes: number;
	memoryLimitBytes: number;
	containers: number;
}

/** One filesystem the host reports; bind mounts of the same filesystem count once. */
export interface HostDiskUsage {
	mountpoint: string;
	device: string;
	fstype: string;
	usedBytes: number;
	totalBytes: number;
}

export interface HostStatsSnapshot {
	sampledAt: string;
	networkRxBytesPerSecond?: number;
	networkTxBytesPerSecond?: number;
	cpuTemperature?: number;
	memoryTemperature?: number;
	diskTemperature?: number;
	cpuPercent: number;
	memoryPercent: number;
	diskPercent: number;
	loadAverage1: number;
	loadAverage5: number;
	loadAverage15: number;
	memoryUsedBytes?: number;
	memoryTotalBytes?: number;
	diskUsedBytes?: number;
	diskTotalBytes?: number;
	disks?: HostDiskUsage[];
}

export interface MetricsHistory<T> {
	from: string;
	to: string;
	points: T[];
	bucketSeconds: number;
	sampleIntervalSeconds: number;
	enabled: boolean;
}

/** Host history plus the disks from the latest sample; the disk chart plots their total. */
export interface HostMetricsHistory extends MetricsHistory<HostMetricPoint> {
	disks?: HostDiskUsage[];
}
