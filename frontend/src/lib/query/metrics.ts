import type { GetHostMetricsRange } from '@getarcaneapp/types';
import { queryOptions, type Query } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { APIError } from '#lib/services/api-service.js';
import { metricsService } from '#lib/services/metrics-service.js';

type MetricsPollable = {
	bucketSeconds?: number;
	sampleIntervalSeconds: number;
};

const DEFAULT_SAMPLE_INTERVAL_SECONDS = 30;
const UNSUPPORTED_AGENT_COMMAND = 'unsupported agent command';
const TRANSIENT_RETRIES = 2;

/** Agents built before metrics history reject the route from their command allowlist with this exact error. */
export function isAgentOutdatedError(error: unknown): boolean {
	return error instanceof APIError && error.status === 403 && error.message === UNSUPPORTED_AGENT_COMMAND;
}

// Client errors (an outdated agent, no access, a missing resource) do not fix themselves; network and server errors do.
export function isPermanentError(error: unknown): boolean {
	return error instanceof APIError && error.status !== undefined && error.status >= 400 && error.status < 500;
}

export function retryTransient(failureCount: number, error: Error): boolean {
	return !isPermanentError(error) && failureCount < TRANSIENT_RETRIES;
}

// Poll once per chart point: each point averages a bucket at least one sample wide, so long ranges
// (about 33 minutes per point over 7 days) need far fewer refreshes than the sample interval.
// Only a permanent failure stops polling; after a restart or a 502 the next poll recovers the panel.
function sampleRefetchInterval<T extends MetricsPollable>(query: Query<T, Error, T, readonly unknown[]>) {
	if (query.state.status === 'error' && isPermanentError(query.state.error)) return false;
	const data = query.state.data;
	return Math.max(data?.bucketSeconds ?? 0, data?.sampleIntervalSeconds ?? DEFAULT_SAMPLE_INTERVAL_SECONDS) * 1000;
}

function metricsQuery<T extends MetricsPollable>(
	queryKey: readonly unknown[],
	fetcher: (signal: AbortSignal) => Promise<T>
) {
	return queryOptions({
		queryKey,
		queryFn: ({ signal }) => fetcher(signal),
		refetchInterval: (query) => sampleRefetchInterval(query),
		retry: retryTransient
	});
}

export function hostMetricsQuery(environmentId: string, range: GetHostMetricsRange) {
	return metricsQuery(queryKeys.system.hostMetrics(environmentId, range), (signal) =>
		metricsService.getHostMetrics(environmentId, range, { signal })
	);
}

export function projectMetricsBreakdownQuery(environmentId: string, range: GetHostMetricsRange) {
	return metricsQuery(queryKeys.system.projectMetricsBreakdown(environmentId, range), (signal) =>
		metricsService.getProjectMetricsBreakdown(environmentId, range, { signal })
	);
}

export function containerMetricsQuery(environmentId: string, containerId: string, range: GetHostMetricsRange) {
	return metricsQuery(queryKeys.containers.metrics(environmentId, containerId, range), (signal) =>
		metricsService.getContainerMetrics(environmentId, containerId, range, { signal })
	);
}

export function projectMetricsQuery(environmentId: string, projectId: string, range: GetHostMetricsRange) {
	return metricsQuery(queryKeys.projects.metrics(environmentId, projectId, range), (signal) =>
		metricsService.getProjectMetrics(environmentId, projectId, range, { signal })
	);
}
