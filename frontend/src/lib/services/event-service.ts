import type { Paginated } from '#lib/types/base.js';
import type { Event, EventSeverityCounts } from '#lib/types/event.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import { transformPaginationParams } from '#lib/utils/tables.js';

import BaseAPIService, { type APIRequestConfig } from './api-service';

function environmentParams(environmentIds: string[]): Record<string, string> {
	return environmentIds.length ? { environmentId: environmentIds.join(',') } : {};
}

class EventService extends BaseAPIService {
	// An empty environmentIds means every environment.
	async getEvents(options?: SearchPaginationSortRequest, environmentIds: string[] = []): Promise<Paginated<Event>> {
		const params = { ...transformPaginationParams(options), ...environmentParams(environmentIds) };
		const res = await this.api.get<Paginated<Event>>('/events', { params });
		return res.data;
	}

	async getRecentEnvironmentEvents(
		scope: string,
		request: { types: string[]; limit: number },
		config?: APIRequestConfig
	): Promise<Event[]> {
		const params = new URLSearchParams([...request.types.map((type) => ['type', type]), ['limit', String(request.limit)]]);
		return this.handleResponse(this.api.get(`/agents/${scope}/events`, { ...config, params }));
	}

	async getEventStats(environmentIds: string[] = []): Promise<EventSeverityCounts> {
		const res = await this.api.get<{ data: EventSeverityCounts }>('/events/stats', { params: environmentParams(environmentIds) });
		return res.data.data;
	}

	async delete(id: string): Promise<void> {
		return this.handleResponse(this.api.delete(`/events/${id}`));
	}

	async deleteAll(environmentIds: string[] = []): Promise<void> {
		return this.handleResponse(this.api.delete('/events', { params: environmentParams(environmentIds) }));
	}
}

export const eventService = new EventService();
