import type { HostMetricPoint, MetricsHistory, MetricsRange, ResourceMetricPoint } from '#lib/types/metrics.js';

import BaseAPIService, { type APIRequestConfig } from './api-service';

class MetricsService extends BaseAPIService {
	async getHostMetrics(
		environmentId: string,
		range: MetricsRange,
		config?: APIRequestConfig
	): Promise<MetricsHistory<HostMetricPoint>> {
		return this.handleResponse(this.api.get(`/agents/${environmentId}/metrics/host`, { ...config, params: { range } }));
	}

	async getContainerMetrics(
		environmentId: string,
		containerId: string,
		range: MetricsRange,
		config?: APIRequestConfig
	): Promise<MetricsHistory<ResourceMetricPoint>> {
		return this.handleResponse(
			this.api.get(`/agents/${environmentId}/containers/${containerId}/metrics`, { ...config, params: { range } })
		);
	}

	async getProjectMetrics(
		environmentId: string,
		projectId: string,
		range: MetricsRange,
		config?: APIRequestConfig
	): Promise<MetricsHistory<ResourceMetricPoint>> {
		return this.handleResponse(
			this.api.get(`/agents/${environmentId}/projects/${projectId}/metrics`, { ...config, params: { range } })
		);
	}
}

export const metricsService = new MetricsService();
