import { queryOptions, type Query } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { metricsService } from '#lib/services/metrics-service.js';
import type { MetricsHistory, MetricsRange } from '#lib/types/metrics.js';

const DEFAULT_SAMPLE_INTERVAL_SECONDS = 30;

// Poll once per chart point: each point averages a bucket at least one sample wide, so long ranges
// (about 33 minutes per point over 7 days) need far fewer refreshes than the sample interval. A failed request stops polling.
function sampleRefetchInterval<T extends MetricsHistory<unknown>>(query: Query<T, Error, T, readonly unknown[]>) {
	if (query.state.status === 'error') return false;
	const data = query.state.data;
	return Math.max(data?.bucketSeconds ?? 0, data?.sampleIntervalSeconds ?? DEFAULT_SAMPLE_INTERVAL_SECONDS) * 1000;
}

function metricsQuery<T extends MetricsHistory<unknown>>(
	queryKey: readonly unknown[],
	fetcher: (signal: AbortSignal) => Promise<T>
) {
	return queryOptions({
		queryKey,
		queryFn: ({ signal }) => fetcher(signal),
		refetchInterval: (query) => sampleRefetchInterval(query),
		retry: false
	});
}

export function hostMetricsQuery(environmentId: string, range: MetricsRange) {
	return metricsQuery(queryKeys.system.hostMetrics(environmentId, range), (signal) =>
		metricsService.getHostMetrics(environmentId, range, { signal })
	);
}

export function containerMetricsQuery(environmentId: string, containerId: string, range: MetricsRange) {
	return metricsQuery(queryKeys.containers.metrics(environmentId, containerId, range), (signal) =>
		metricsService.getContainerMetrics(environmentId, containerId, range, { signal })
	);
}

export function projectMetricsQuery(environmentId: string, projectId: string, range: MetricsRange) {
	return metricsQuery(queryKeys.projects.metrics(environmentId, projectId, range), (signal) =>
		metricsService.getProjectMetrics(environmentId, projectId, range, { signal })
	);
}
