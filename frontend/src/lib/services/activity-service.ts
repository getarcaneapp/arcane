import type { Activity, ActivityClearHistoryResult, ActivityDetail } from '#lib/types/activity.js';
import type { Paginated } from '#lib/types/base.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import { transformPaginationParams } from '#lib/utils/tables.js';

import BaseAPIService, { type APIRequestConfig } from './api-service';

class ActivityService extends BaseAPIService {
	async getActivities(
		options: SearchPaginationSortRequest | undefined,
		environmentId: string,
		config?: APIRequestConfig
	): Promise<Paginated<Activity>> {
		const params = transformPaginationParams(options);
		const res = await this.api.get<Paginated<Activity>>(`/agents/${environmentId}/activities`, {
			...config,
			params,
			suppressAccessDeniedToast: true
		});
		return res.data;
	}

	async getActivity(activityId: string, environmentId: string, limit = 500): Promise<ActivityDetail> {
		return this.handleResponse(
			this.api.get(`/agents/${environmentId}/activities/${activityId}`, { params: { limit } })
		);
	}

	async cancelActivity(activityId: string, environmentId: string): Promise<Activity> {
		return this.handleResponse(
			this.api.post(`/agents/${environmentId}/activities/${encodeURIComponent(activityId)}`, undefined, {
				params: { action: 'cancel' }
			})
		);
	}

	async clearHistory(environmentId: string): Promise<ActivityClearHistoryResult> {
		return this.handleResponse(this.api.delete(`/agents/${environmentId}/activities/history`));
	}
}

export const activityService = new ActivityService();
