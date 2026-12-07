import { queryOptions, type Query } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { metricsService } from '#lib/services/metrics-service.js';
import type { MetricsHistory, MetricsRange } from '#lib/types/metrics.js';

const DEFAULT_SAMPLE_INTERVAL_SECONDS = 30;

// Poll once per chart point: each point averages a bucket at least one sample wide, so long ranges
// (about 33 minutes per point over 7 days) need far fewer refreshes than the sample interval. A failed request stops polling.
function sampleRefetchInterval<T>(query: Query<MetricsHistory<T>, Error, MetricsHistory<T>, readonly unknown[]>) {
	if (query.state.status === 'error') return false;
	const data = query.state.data;
	return Math.max(data?.bucketSeconds ?? 0, data?.sampleIntervalSeconds ?? DEFAULT_SAMPLE_INTERVAL_SECONDS) * 1000;
}

export function hostMetricsQuery(environmentId: string, range: MetricsRange) {
	return queryOptions({
		queryKey: queryKeys.system.hostMetrics(environmentId, range),
		queryFn: ({ signal }) => metricsService.getHostMetrics(environmentId, range, { signal }),
		refetchInterval: sampleRefetchInterval
	});
}

export function containerMetricsQuery(environmentId: string, containerId: string, range: MetricsRange) {
	return queryOptions({
		queryKey: queryKeys.containers.metrics(environmentId, containerId, range),
		queryFn: ({ signal }) => metricsService.getContainerMetrics(environmentId, containerId, range, { signal }),
		refetchInterval: sampleRefetchInterval
	});
}

export function projectMetricsQuery(environmentId: string, projectId: string, range: MetricsRange) {
	return queryOptions({
		queryKey: queryKeys.projects.metrics(environmentId, projectId, range),
		queryFn: ({ signal }) => metricsService.getProjectMetrics(environmentId, projectId, range, { signal }),
		refetchInterval: sampleRefetchInterval
	});
}
