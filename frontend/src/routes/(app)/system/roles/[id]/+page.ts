import { resolve } from '$app/paths';
import { error, redirect } from '@sveltejs/kit';

import { permissionsManifestQuery, roleDetailQuery } from '#lib/query/roles.js';
import { userIsGlobalAdmin } from '#lib/utils/auth.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent, params }) => {
	const { queryClient, user } = await parent();

	if (!userIsGlobalAdmin(user)) {
		redirect(302, resolve('/(app)/system/roles'));
	}

	const [role, permissionsManifest] = await Promise.all([
		tryCatch(queryClient.query(roleDetailQuery(params.id))).then((result) => (result.error ? null : result.data)),
		queryClient.query(permissionsManifestQuery())
	]);

	if (!role) {
		error(404, 'Role not found');
	}

	return {
		role,
		permissionsManifest
	};
};
