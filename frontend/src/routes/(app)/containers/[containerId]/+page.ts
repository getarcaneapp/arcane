import { error } from '@sveltejs/kit';

import { containerDetailQuery } from '#lib/query/containers.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import type { PageLoad } from './$types';
import { containerLoadContext } from './load-context.js';

export const load: PageLoad = async (event) => {
	const { queryClient, envId, containerId } = await containerLoadContext(event);

	const containerResult = await tryCatch(
		queryClient.ensureQueryData({ ...containerDetailQuery(envId, containerId), revalidateIfStale: true })
	);
	if (containerResult.error !== null) {
		throwPageLoadError(containerResult.error, 'Failed to load container details');
	}
	const container = containerResult.data;
	if (!container) {
		error(404, 'Container not found');
	}

	return {
		envId,
		container
	};
};
