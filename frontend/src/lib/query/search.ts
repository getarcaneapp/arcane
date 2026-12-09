import { queryOptions } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { searchService } from '#lib/services/search-service.js';
import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';
import { limitEnvironments } from '#lib/utils/environments.js';

export function resourceSearchQuery(scope: string, environments: EnvironmentRef[], query: string, types: string[]) {
	return queryOptions({
		queryKey: queryKeys.search.resources(scope, query, types),
		queryFn: async ({ signal }) => {
			const { included, excluded } = limitEnvironments(environments);
			const found = await searchService.searchResources(
				{ query, environmentIds: included.map((env) => env.id), types, limit: 8 },
				{ signal }
			);
			return {
				results: found.data ?? [],
				failedEnvironments: (found.failedEnvironments ?? []).map((failure) => ({
					environment: included.find((env) => env.id === failure.environment.id) ?? failure.environment,
					message: failure.message
				})),
				excludedEnvironments: excluded
			};
		}
	});
}
