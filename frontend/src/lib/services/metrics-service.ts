import type { HostMetricsHistory, MetricsHistory, MetricsRange, ResourceMetricPoint } from '#lib/types/metrics.js';

import BaseAPIService, { type APIRequestConfig } from './api-service';

// The history panel reports failures inline, so a 403 from an agent without metrics support raises no toast.
class MetricsService extends BaseAPIService {
	private getHistory<T>(path: string, range: MetricsRange, config?: APIRequestConfig): Promise<T> {
		return this.handleResponse(this.api.get(path, { ...config, params: { range }, suppressAccessDeniedToast: true }));
	}

	getHostMetrics(environmentId: string, range: MetricsRange, config?: APIRequestConfig): Promise<HostMetricsHistory> {
		return this.getHistory(`/agents/${environmentId}/metrics/host`, range, config);
	}

	getContainerMetrics(
		environmentId: string,
		containerId: string,
		range: MetricsRange,
		config?: APIRequestConfig
	): Promise<MetricsHistory<ResourceMetricPoint>> {
		return this.getHistory(`/agents/${environmentId}/containers/${containerId}/metrics`, range, config);
	}

	getProjectMetrics(
		environmentId: string,
		projectId: string,
		range: MetricsRange,
		config?: APIRequestConfig
	): Promise<MetricsHistory<ResourceMetricPoint>> {
		return this.getHistory(`/agents/${environmentId}/projects/${projectId}/metrics`, range, config);
	}
}

export const metricsService = new MetricsService();
