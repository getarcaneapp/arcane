import type {
	GetHostMetricsRange,
	HostMetricsHistory,
	MetricsHistoryResourceMetricPoint,
	ProjectMetricsBreakdown
} from '@getarcaneapp/types';

import BaseAPIService, { type APIRequestConfig } from './api-service';

// The history panel reports failures inline, so a 403 from an agent without metrics support raises no toast.
class MetricsService extends BaseAPIService {
	private getHistory<T>(path: string, range: GetHostMetricsRange, config?: APIRequestConfig): Promise<T> {
		return this.handleResponse(this.api.get(path, { ...config, params: { range }, suppressAccessDeniedToast: true }));
	}

	getHostMetrics(
		environmentId: string,
		range: GetHostMetricsRange,
		config?: APIRequestConfig
	): Promise<HostMetricsHistory> {
		return this.getHistory(`/agents/${environmentId}/metrics/host`, range, config);
	}

	getProjectMetricsBreakdown(
		environmentId: string,
		range: GetHostMetricsRange,
		config?: APIRequestConfig
	): Promise<ProjectMetricsBreakdown> {
		return this.getHistory(`/agents/${environmentId}/metrics/projects`, range, config);
	}

	getContainerMetrics(
		environmentId: string,
		containerId: string,
		range: GetHostMetricsRange,
		config?: APIRequestConfig
	): Promise<MetricsHistoryResourceMetricPoint> {
		return this.getHistory(`/agents/${environmentId}/containers/${containerId}/metrics`, range, config);
	}

	getProjectMetrics(
		environmentId: string,
		projectId: string,
		range: GetHostMetricsRange,
		config?: APIRequestConfig
	): Promise<MetricsHistoryResourceMetricPoint> {
		return this.getHistory(`/agents/${environmentId}/projects/${projectId}/metrics`, range, config);
	}
}

export const metricsService = new MetricsService();
