import { queryOptions } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { pluginService } from '#lib/services/plugin-service.js';

export function pluginListQuery(envId: string) {
	return queryOptions({
		queryKey: queryKeys.plugins.list(envId),
		queryFn: () => pluginService.list(envId),
		staleTime: 0
	});
}

export function pluginPageQuery(envId: string, id: string) {
	return queryOptions({
		queryKey: queryKeys.plugins.page(envId, id),
		queryFn: () => pluginService.page(envId, id),
		staleTime: 0
	});
}
