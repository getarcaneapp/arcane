import { queryOptions } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { pluginService } from '#lib/services/plugin-service.js';
import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';
import type { PluginInfo } from '#lib/types/plugin.js';
import { environmentScope, readEachEnvironment } from '#lib/utils/environments.js';
import { tryCatch } from '#lib/utils/try-catch.js';

export function pluginListQuery(environments: EnvironmentRef[]) {
	return queryOptions({
		queryKey: queryKeys.plugins.list(environmentScope(environments)),
		queryFn: () =>
			readEachEnvironment<PluginInfo[]>(environments, (scope, config) => pluginService.list(scope, config), []),
		staleTime: 0
	});
}

export function pluginPageQuery(environments: EnvironmentRef[], id: string) {
	return queryOptions({
		queryKey: queryKeys.plugins.page(environmentScope(environments), id),
		queryFn: async () => {
			let failure: unknown;
			for (const environment of environments) {
				const result = await tryCatch(pluginService.page(environment.id, id));
				if (result.error === null) return result.data;
				failure ??= result.error;
			}
			throw failure;
		},
		staleTime: 0
	});
}
