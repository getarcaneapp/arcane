import { m } from '#lib/paraglide/messages.js';
import { pluginListQuery } from '#lib/query/plugins.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { hasPermission } from '#lib/utils/auth.js';
import { collectAcrossEnvironments } from '#lib/utils/environments.js';

import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	const [{ queryClient }] = await Promise.all([parent(), environmentStore.ready]);
	const environments = environmentStore.filter.length ? environmentStore.shown : environmentStore.enabled;
	return collectAcrossEnvironments(
		environments.filter(({ id }) => hasPermission('plugins:list', id)),
		(id) => queryClient.query(pluginListQuery(id))
	).catch((err: unknown) => throwPageLoadError(err, m.failed_to_load_plugins()));
};
