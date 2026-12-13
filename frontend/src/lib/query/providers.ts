import { queryOptions } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { providerService } from '#lib/services/provider-service.js';

export function providerListQuery() {
	return queryOptions({
		queryKey: queryKeys.providers.list(),
		queryFn: () => providerService.list()
	});
}

export function providerPresetsQuery() {
	return queryOptions({
		queryKey: queryKeys.providers.presets(),
		queryFn: () => providerService.presets()
	});
}
