import { isCancelledError } from '@tanstack/svelte-query';

import { vulnerabilityListQuery, vulnerabilityOverviewQuery } from '#lib/query/vulnerabilities.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import { featureStore } from '#lib/stores/features.store.svelte.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { AgentsUnavailableError } from '#lib/utils/environments.js';
import { resolveInitialTableRequest } from '#lib/utils/tables.js';
import { tryCatch } from '#lib/utils/try-catch.js';
import {
	mapVulnerabilityRequest,
	vulnerabilityEnvironments,
	vulnerabilityOverviewEnvironments,
	withVulnerabilityToggles
} from '#lib/utils/vulnerability.js';

import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent }) => {
	const { queryClient } = await parent();
	const scope = environmentStore.shownKey;

	const vulnerabilityRequestOptions = resolveInitialTableRequest(
		'arcane-security-vuln-table',
		{
			pagination: {
				page: 1,
				limit: 20
			},
			sort: {
				column: 'vulnSeverity',
				direction: 'desc'
			}
		} satisfies SearchPaginationSortRequest,
		{ restoreAllPageSize: false }
	);

	const patchRequestOptions = resolveInitialTableRequest('arcane-security-patch-table', {
		pagination: {
			page: 1,
			limit: 20
		},
		sort: {
			column: 'scanTime',
			direction: 'desc'
		}
	} satisfies SearchPaginationSortRequest);

	await featureStore.load(environmentStore.shown.map((env) => env.id));
	if (vulnerabilityOverviewEnvironments().length === 0) {
		return {
			featureDisabled: true,
			overview: null,
			vulnerabilityRequestOptions,
			patchRequestOptions
		};
	}

	const requestForApi = mapVulnerabilityRequest(
		withVulnerabilityToggles(vulnerabilityRequestOptions, { showIgnored: false, fixAvailable: false })
	);

	const securityData = await tryCatch(
		Promise.all([
			queryClient.query(vulnerabilityOverviewQuery(scope)).catch((err: unknown) => {
				if (err instanceof AgentsUnavailableError) return null;
				throw err;
			}),
			queryClient.query(vulnerabilityListQuery(scope, vulnerabilityEnvironments(), requestForApi))
		])
	);
	if (securityData.error !== null && !isCancelledError(securityData.error)) {
		throwPageLoadError(securityData.error, 'Failed to load security data');
	}

	return {
		featureDisabled: false,
		overview: securityData.data?.[0] ?? null,
		vulnerabilityRequestOptions,
		patchRequestOptions
	};
};
