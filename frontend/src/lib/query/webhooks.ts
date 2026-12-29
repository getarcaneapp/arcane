import type { EnvironmentRef } from '@getarcaneapp/types';
import { queryOptions } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { webhookService } from '#lib/services/webhook-service.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import { fetchAcrossEnvironments } from '#lib/utils/environments.js';

export function webhookListQuery(
	scope: string,
	environments: EnvironmentRef[],
	requestOptions: SearchPaginationSortRequest
) {
	return queryOptions({
		queryKey: queryKeys.webhooks.list(scope, requestOptions),
		queryFn: (context) =>
			fetchAcrossEnvironments(
				environments,
				requestOptions,
				(id, request, config) => webhookService.getWebhooks(id, request, config),
				context
			)
	});
}
