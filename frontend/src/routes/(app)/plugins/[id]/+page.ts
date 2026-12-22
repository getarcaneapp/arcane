import { resolve } from '$app/paths';
import { error, redirect } from '@sveltejs/kit';

import { m } from '#lib/paraglide/messages.js';
import { pluginListQuery } from '#lib/query/plugins.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { resolveDetailEnvironmentId } from '#lib/utils/environments.js';

import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent, params, url }) => {
	const { queryClient } = await parent();
	const envId = await resolveDetailEnvironmentId(url);
	if (environmentStore.filter.length && !environmentStore.filter.includes(envId)) redirect(302, resolve('/(app)/plugins'));
	const plugins = await queryClient
		.query(pluginListQuery(envId))
		.catch((err: unknown) => throwPageLoadError(err, m.failed_to_load_plugins()));
	const plugin = plugins.find((p) => p.id === params.id);
	if (!plugin?.enabled || !plugin.available || !plugin.frontend) error(404, m.common_unavailable());
	return { envId, plugin, containerId: url.searchParams.get('container') ?? undefined };
};
