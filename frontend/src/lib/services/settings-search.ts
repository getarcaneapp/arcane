import type { Category, SearchResponse } from '@getarcaneapp/types';

import { apiClient } from './api-service';

class SettingsSearchService {
	private baseUrl = '/settings';

	async search(query: string): Promise<SearchResponse> {
		const response = await apiClient.post<SearchResponse>(`${this.baseUrl}/search`, {
			query
		});
		return response.data;
	}

	async getCategories(): Promise<Category[]> {
		const response = await apiClient.get<Category[]>(`${this.baseUrl}/categories`);
		return response.data;
	}
}

export const settingsSearchService = new SettingsSearchService();
