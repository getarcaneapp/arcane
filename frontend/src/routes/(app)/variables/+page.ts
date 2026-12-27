import { environmentListQuery } from '#lib/query/environments.js';
import { providerListQuery } from '#lib/query/providers.js';
import { variableListQuery } from '#lib/query/variables.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import { GLOBAL_SCOPE } from '#lib/types/ui/role.js';
import { canReachAccessSurface } from '#lib/utils/access-policy.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { hasAnyPermission } from '#lib/utils/auth.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import type { PageLoad } from './$types';

const environmentListOptions: SearchPaginationSortRequest = {
	pagination: { page: 1, limit: 1000 },
	sort: { column: 'name', direction: 'asc' }
};

export const load: PageLoad = async ({ parent }) => {
	const { queryClient, permissionsManifest, user } = await parent();

	const showVariables = hasAnyPermission(['variables:list', 'variables:read'], GLOBAL_SCOPE);
	const showProviders = canReachAccessSurface(permissionsManifest, 'route.variables.providers', user);

	const result = await tryCatch(
		Promise.all([
			showVariables ? queryClient.query(variableListQuery()) : [],
			showProviders ? queryClient.query(providerListQuery()) : [],
			queryClient.query(environmentListQuery(environmentListOptions))
		])
	);
	if (result.error !== null) throwPageLoadError(result.error, 'Failed to load variables');
	const [variables, providers, environmentsPage] = result.data;

	return { variables, providers, environments: environmentsPage.data, showVariables, showProviders };
};
