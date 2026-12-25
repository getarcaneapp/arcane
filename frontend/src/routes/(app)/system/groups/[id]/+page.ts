import { resolve } from '$app/paths';
import { error, redirect } from '@sveltejs/kit';

import {
	groupDetailQuery,
	groupIdpMappingsQuery,
	groupMembersQuery,
	groupRoleAssignmentsQuery
} from '#lib/query/groups.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { userIsGlobalAdmin } from '#lib/utils/auth.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import { loadGroupEditorOptions } from '../group-data.js';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent, params }) => {
	const { queryClient, user } = await parent();

	if (!userIsGlobalAdmin(user)) {
		redirect(302, resolve('/(app)/system/groups'));
	}

	const groupResult = await tryCatch(queryClient.query(groupDetailQuery(params.id)));
	if (groupResult.error !== null) {
		throwPageLoadError(groupResult.error, 'Failed to load group');
	}
	if (!groupResult.data) {
		error(404, 'Group not found');
	}

	const [members, roleAssignments, idpMappings, options] = await Promise.all([
		queryClient.query(groupMembersQuery(params.id)),
		queryClient.query(groupRoleAssignmentsQuery(params.id)),
		queryClient.query(groupIdpMappingsQuery(params.id)),
		loadGroupEditorOptions(queryClient)
	]);

	return {
		group: groupResult.data,
		members,
		roleAssignments,
		idpMappings,
		...options
	};
};
