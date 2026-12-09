import { eventListQuery, eventStatsQuery } from '#lib/query/events.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { resolveInitialTableRequest } from '#lib/utils/tables.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	const { queryClient } = await parent();

	const eventRequestOptions = resolveInitialTableRequest('arcane-events-table', {
		pagination: {
			page: 1,
			limit: 20
		},
		sort: {
			column: 'timestamp',
			direction: 'desc'
		}
	} satisfies SearchPaginationSortRequest);

	await environmentStore.ready;
	const environmentIds = environmentStore.filter;

	const eventData = await tryCatch(
		Promise.all([
			queryClient.query(eventListQuery(eventRequestOptions, environmentIds)),
			queryClient.query(eventStatsQuery(environmentIds))
		])
	);
	if (eventData.error !== null) {
		throwPageLoadError(eventData.error, 'Failed to load events');
	}
	const [events, eventStats] = eventData.data;

	return { events, eventStats, eventRequestOptions };
};
