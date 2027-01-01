import { imageListQuery, imageUsageCountsQuery } from '#lib/query/images.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import { featureStore } from '#lib/stores/features.store.svelte.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { readableEnvironments } from '#lib/utils/environments.js';
import { resolveInitialListPageRequest } from '#lib/utils/tables.js';
import { tryCatch } from '#lib/utils/try-catch.js';
import { tablePreferencesState } from '#lib/utils/user-preferences.js';

import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	const { queryClient } = await parent();
	const scope = environmentStore.shownKey;
	const environments = readableEnvironments('images:list');
	const persistKey = 'arcane-image-table';
	const imageRequestOptions = {
		...resolveInitialListPageRequest(persistKey, { column: 'created', direction: 'desc' }),
		includeInternal: tablePreferencesState(persistKey, {}).current.custom?.['showInternalImages'] === true
	};

	void queryClient.prefetchQuery(imageUsageCountsQuery(scope, environments));
	const result = await tryCatch(
		Promise.all([
			queryClient.ensureQueryData({
				...imageListQuery(scope, environments, imageRequestOptions),
				revalidateIfStale: true
			}),
			featureStore.load(environments.map((env) => env.id))
		])
	);
	if (result.error !== null) throwPageLoadError(result.error, 'Failed to load images');
	const [images] = result.data;

	return { images, imageRequestOptions };
};
