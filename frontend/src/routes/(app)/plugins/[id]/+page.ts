import { resolve } from '$app/paths';
import { error, redirect } from '@sveltejs/kit';

import { m } from '#lib/paraglide/messages.js';
import { pluginListQuery } from '#lib/query/plugins.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { hasPermission } from '#lib/utils/auth.js';
import { resolveDetailEnvironmentId } from '#lib/utils/environments.js';

import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent, params, url }) => {
	const [{ queryClient }] = await Promise.all([parent(), environmentStore.ready]);
	const requested = url.searchParams.has('env') ? await resolveDetailEnvironmentId(url) : undefined;
	if (requested && environmentStore.filter.length && !environmentStore.filter.includes(requested)) {
		redirect(302, resolve('/(app)/plugins'));
	}
	const environments = environmentStore.filter.length ? environmentStore.shown : environmentStore.enabled;
	const { byEnvironment, failedEnvironments } = await queryClient
		.query(
			pluginListQuery(
				environments.filter(({ id }) => (!requested || id === requested) && hasPermission('plugins:read', id))
			)
		)
		.catch((err: unknown) => throwPageLoadError(err, m.failed_to_load_plugins()));
	const copies = byEnvironment.flatMap(({ environment, data }) =>
		data
			.filter((plugin) => plugin.id === params.id && plugin.enabled && plugin.available && plugin.frontend)
			.map((plugin) => ({ environment, plugin }))
	);
	if (!copies.length) {
		if (failedEnvironments[0]) throwPageLoadError(new Error(failedEnvironments[0].message), m.failed_to_load_plugins());
		error(404, m.common_unavailable());
	}
	return {
		failures: failedEnvironments,
		plugin: copies[0]!.plugin,
		environments: copies.map(({ environment, plugin }) => ({ ...environment, form: plugin.form })),
		containerId: url.searchParams.get('container') ?? undefined
	};
};
