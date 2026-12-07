export type MetricsRange = '1h' | '6h' | '24h' | '7d';

export interface HostMetricPoint {
	timestamp: string;
	networkRxBytesPerSecond: number | null;
	networkTxBytesPerSecond: number | null;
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

export interface HostStatsSnapshot {
	sampledAt: string;
	networkRxBytesPerSecond?: number;
	networkTxBytesPerSecond?: number;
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
}

export interface MetricsHistory<T> {
	from: string;
	to: string;
	points: T[];
	bucketSeconds: number;
	sampleIntervalSeconds: number;
	enabled: boolean;
}
