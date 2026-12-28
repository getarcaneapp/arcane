import type { EnvironmentFailure, ResourceSearchResult } from '@getarcaneapp/types';

import BaseAPIService, { type APIRequestConfig } from './api-service';

class SearchService extends BaseAPIService {
	async searchResources(
		request: { query: string; environmentIds: string[]; types: string[]; limit: number },
		config?: APIRequestConfig
	) {
		const res = await this.api.get<{ data: ResourceSearchResult[]; failedEnvironments?: EnvironmentFailure[] }>(
			'/search',
			{
				...config,
				params: {
					query: request.query,
					environments: request.environmentIds.join(','),
					types: request.types.join(','),
					limit: request.limit
				}
			}
		);
		return res.data;
	}
}

export const searchService = new SearchService();
