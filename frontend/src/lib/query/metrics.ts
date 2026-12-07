import { queryOptions, type Query } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { metricsService } from '#lib/services/metrics-service.js';
import type { MetricsHistory, MetricsRange } from '#lib/types/metrics.js';

const DEFAULT_SAMPLE_INTERVAL_SECONDS = 30;

// Poll once per recorded sample; there is nothing new to fetch any sooner.
function sampleRefetchInterval<T>(query: Query<MetricsHistory<T>, Error, MetricsHistory<T>, readonly unknown[]>) {
	return (query.state.data?.sampleIntervalSeconds ?? DEFAULT_SAMPLE_INTERVAL_SECONDS) * 1000;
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
