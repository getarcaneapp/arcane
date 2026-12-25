import type { QueryClient } from '@tanstack/svelte-query';

import { environmentListQuery } from '#lib/query/environments.js';
import { queryKeys } from '#lib/query/query-keys.js';
import { roleAllQuery } from '#lib/query/roles.js';
import { userListQuery } from '#lib/query/users.js';

export function invalidateGroupQueries(queryClient: QueryClient) {
	return Promise.all([
		queryClient.invalidateQueries({ queryKey: queryKeys.groups.root }),
		queryClient.invalidateQueries({ queryKey: queryKeys.users.all }),
		queryClient.invalidateQueries({ queryKey: queryKeys.roles.root }),
		queryClient.invalidateQueries({ queryKey: queryKeys.auth.currentUser() })
	]);
}

export async function loadGroupEditorOptions(queryClient: QueryClient) {
	const [usersPage, roles, environmentsPage] = await Promise.all([
		queryClient.query(
			userListQuery({ pagination: { page: 1, limit: -1 }, sort: { column: 'Username', direction: 'asc' } })
		),
		queryClient.query({ ...roleAllQuery(), staleTime: 30_000 }),
		queryClient.query({ ...environmentListQuery({ pagination: { page: 1, limit: -1 } }), staleTime: 30_000 })
	]);
	return {
		users: usersPage.data,
		roles,
		environments: environmentsPage.data
	};
}
