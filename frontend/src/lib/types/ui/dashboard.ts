import type { ContainerStatusCounts, Environment, ImageUsageCounts, VersionInfo } from '@getarcaneapp/types';

export interface DashboardEnvironmentOverview {
	environment: Environment;
	containers: ContainerStatusCounts;
	imageUsageCounts: ImageUsageCounts;
	updates: number;
	vulnerabilities: number;
	versionInfo?: VersionInfo;
	podCount?: number;
	error?: string;
}

export interface DashboardEnvironmentCardState {
	environment: Environment;
}

export type DashboardLiveStatsStatus = 'loading' | 'live' | 'stale' | 'unavailable' | 'denied';
