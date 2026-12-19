import { containerListQuery } from '#lib/query/containers.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import type { ContainerListRequestOptions } from '#lib/types/ui/container.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { readableEnvironments } from '#lib/utils/environments.js';
import { resolveInitialListPageRequest } from '#lib/utils/tables.js';
import { tablePreferencesState } from '#lib/utils/user-preferences.js';

import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	const [{ queryClient }] = await Promise.all([parent(), environmentStore.ready]);
	const scope = environmentStore.shownKey;

	const persistKey = 'arcane-container-table';
	const custom = tablePreferencesState(persistKey, {}).current.custom;
	const containerRequestOptions: ContainerListRequestOptions = {
		...resolveInitialListPageRequest(persistKey, { column: 'created', direction: 'desc' }),
		groupByProject: custom?.['groupByProject'] === true,
		includeInternal: custom?.['showInternalContainers'] === true,
		includeHidden: custom?.['showHiddenContainers'] === true
	};

	const containers = await queryClient
		.ensureQueryData({
			...containerListQuery(scope, readableEnvironments('containers:list'), containerRequestOptions),
			revalidateIfStale: true
		})
		.catch((err: unknown) => throwPageLoadError(err, 'Failed to load containers'));

	return {
		containers,
		containerRequestOptions
	};
};
