import { queryOptions } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { searchService } from '#lib/services/search-service.js';
import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';

export function resourceSearchQuery(scope: string, environments: EnvironmentRef[], query: string, types: string[]) {
	return queryOptions({
		queryKey: queryKeys.search.resources(scope, query, types),
		queryFn: async ({ signal }) => {
			// Pass every shown environment so the server filters per-resource permissions before applying the environment limit.
			const found = await searchService.searchResources(
				{ query, environmentIds: environments.map((env) => env.id), types, limit: 8 },
				{ signal }
			);
			return {
				results: found.data ?? [],
				failedEnvironments: (found.failedEnvironments ?? []).map((failure) => ({
					environment: environments.find((env) => env.id === failure.environment.id) ?? failure.environment,
					message: failure.message
				}))
			};
		}
	});
}
