import { queryOptions } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { eventService } from '#lib/services/event-service.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';

// environmentIds is the global environment filter; empty means every environment.
export function eventListQuery(requestOptions: SearchPaginationSortRequest, environmentIds: string[]) {
	return queryOptions({
		queryKey: queryKeys.events.listGlobal(requestOptions, environmentIds),
		queryFn: () => eventService.getEvents(requestOptions, environmentIds)
	});
}

export function eventStatsQuery(environmentIds: string[]) {
	return queryOptions({
		queryKey: queryKeys.events.statsGlobal(environmentIds),
		queryFn: () => eventService.getEventStats(environmentIds)
	});
}
