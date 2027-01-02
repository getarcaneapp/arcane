import { queryOptions } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { managerService } from '#lib/services/manager-service.js';

export function managersQuery() {
	return queryOptions({
		queryKey: queryKeys.managers.all,
		queryFn: () => managerService.getOverview()
	});
}
