import { resolve } from '$app/paths';
import { redirect } from '@sveltejs/kit';

import { containerEditConfigQuery } from '#lib/query/containers.js';
import { environmentHref } from '#lib/utils/environments.js';

import { containerLoadContext } from '../load-context.js';
import type { PageLoad } from './$types';

export const load: PageLoad = async (event) => {
	const { queryClient, envId, containerId } = await containerLoadContext(event);

	const editConfig = await queryClient.query(containerEditConfigQuery(envId, containerId));

	// Compose-managed containers are edited via their project; the running
	// Arcane server or agent container cannot be edited at all.
	if (editConfig.isCompose || editConfig.editDisabled) {
		redirect(302, environmentHref(resolve('/(app)/containers/[containerId]', { containerId }), envId));
	}

	return { editConfig, envId, containerId };
};
