import { m } from '#lib/paraglide/messages.js';
import { mergedSettingsQuery } from '#lib/query/settings.js';
import { LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
import { throwPageLoadError } from '#lib/utils/api.js';

import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	const { queryClient } = await parent();
	await queryClient
		.query({ ...mergedSettingsQuery(LOCAL_DOCKER_ENVIRONMENT_ID), staleTime: 0, retry: false })
		.catch((err: unknown) => throwPageLoadError(err, m.common_load_failed({ resource: m.settings() })));
};
