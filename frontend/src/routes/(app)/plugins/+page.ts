import { m } from '#lib/paraglide/messages.js';
import { pluginListQuery } from '#lib/query/plugins.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { hasPermission, isGlobalAdmin } from '#lib/utils/auth.js';
import { environmentName } from '#lib/utils/environments.js';

import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	const [{ queryClient }] = await Promise.all([parent(), environmentStore.ready]);
	const environments = environmentStore.filter.length ? environmentStore.shown : environmentStore.enabled;
	const inventory = await queryClient
		.query(pluginListQuery(environments.filter(({ id }) => hasPermission('plugins:list', id))))
		.catch((err: unknown) => throwPageLoadError(err, m.failed_to_load_plugins()));
	let manager = inventory.byEnvironment.find(({ environment }) => environment.id === '0');
	if (!manager && isGlobalAdmin()) {
		const local = await queryClient
			.query(pluginListQuery([{ id: '0', name: environmentName('0') }]))
			.catch((err: unknown) => throwPageLoadError(err, m.failed_to_load_plugins()));
		manager = local.byEnvironment[0];
	}
	return {
		values: inventory.byEnvironment,
		failures: inventory.failedEnvironments,
		distributed: (manager?.data ?? []).filter((plugin) => plugin.distributed).map((plugin) => plugin.id)
	};
};
