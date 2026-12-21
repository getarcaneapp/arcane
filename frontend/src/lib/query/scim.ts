import { queryOptions } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { scimService } from '#lib/services/scim-service.js';

export function scimConfigQuery() {
	return queryOptions({
		queryKey: queryKeys.scim.config(),
		queryFn: () => scimService.getConfig()
	});
}
