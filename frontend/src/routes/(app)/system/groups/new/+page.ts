import { resolve } from '$app/paths';
import { redirect } from '@sveltejs/kit';

import { userIsGlobalAdmin } from '#lib/utils/auth.js';

import { loadGroupEditorOptions } from '../group-data.js';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	const { queryClient, user } = await parent();

	if (!userIsGlobalAdmin(user)) {
		redirect(302, resolve('/(app)/system/groups'));
	}

	return loadGroupEditorOptions(queryClient);
};
