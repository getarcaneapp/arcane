import { m } from '#lib/paraglide/messages.js';
import { pluginListQuery } from '#lib/query/plugins.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { hasPermission, isGlobalAdmin } from '#lib/utils/auth.js';
import { collectAcrossEnvironments } from '#lib/utils/environments.js';

import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	const [{ queryClient }] = await Promise.all([parent(), environmentStore.ready]);
	const environments = environmentStore.filter.length ? environmentStore.shown : environmentStore.enabled;
	const inventory = await collectAcrossEnvironments(
		environments.filter(({ id }) => hasPermission('plugins:list', id)),
		(id) => queryClient.query(pluginListQuery(id))
	).catch((err: unknown) => throwPageLoadError(err, m.failed_to_load_plugins()));
	const manager = inventory.values.find(({ environment }) => environment.id === '0');
	const packages =
		manager?.value ??
		(isGlobalAdmin()
			? await queryClient.query(pluginListQuery('0')).catch((err: unknown) => throwPageLoadError(err, m.failed_to_load_plugins()))
			: []);
	return {
		...inventory,
		managerVisible: !!manager,
		distributed: packages.filter((plugin) => plugin.distributed).map((plugin) => plugin.id)
	};
};
