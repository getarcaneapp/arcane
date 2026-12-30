import type { EnvironmentRef } from '@getarcaneapp/types';
import { queryOptions, type QueryClient } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { containerService } from '#lib/services/container-service.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import type { ContainerListRequestOptions } from '#lib/types/ui/container.js';
import { fetchAcrossEnvironments } from '#lib/utils/environments.js';

export function invalidateContainerUpdateQueries(queryClient: QueryClient, view: 'containers' | 'updates') {
	const { shown, shownKey } = environmentStore;
	const environmentIds = new Set(shown.map((env) => env.id));

	return queryClient.invalidateQueries({
		predicate: ({ queryKey: [domain, scope] }) => {
			if (typeof scope !== 'string') return false;
			const isEnvironment = environmentIds.has(scope);
			const isListScope = isEnvironment || scope === shownKey;
			// Compose containers also drive the project update badges in both views.
			if (domain === 'projects') return isListScope;
			if (domain === 'project') return isEnvironment;
			if (domain === 'containers') return view === 'updates' ? scope === shownKey : isListScope;
			return domain === 'container' && view === 'containers' && isEnvironment;
		}
	});
}

export function containerListQuery(
	scope: string,
	environments: EnvironmentRef[],
	requestOptions: ContainerListRequestOptions
) {
	return queryOptions({
		queryKey: queryKeys.containers.list(scope, requestOptions),
		// Deep structural sharing would copy changed rows separately in data and groups on refetch.
		structuralSharing: !requestOptions.groupByProject,
		queryFn: (context) =>
			fetchAcrossEnvironments(
				environments,
				requestOptions,
				(id, request, config) => containerService.getContainersForEnvironment(id, request, config),
				context
			)
	});
}

export function containerInventoryQuery(environmentId: string) {
	return queryOptions({
		queryKey: queryKeys.containers.inventory(environmentId),
		queryFn: ({ signal }) =>
			containerService.getContainersForEnvironment(
				environmentId,
				{ pagination: { page: 1, limit: -1 }, sort: { column: 'name', direction: 'asc' }, includeHidden: true },
				{ signal }
			)
	});
}

export function containerDetailQuery(environmentId: string, containerId: string) {
	return queryOptions({
		queryKey: queryKeys.containers.detail(environmentId, containerId),
		queryFn: () => containerService.getContainerForEnvironment(environmentId, containerId)
	});
}

export function containerEditConfigQuery(environmentId: string, containerId: string) {
	return queryOptions({
		queryKey: queryKeys.containers.editConfig(environmentId, containerId),
		queryFn: () => containerService.getContainerEditConfig(containerId, environmentId)
	});
}

export function containerProcessesQuery(environmentId: string, containerId: string) {
	return queryOptions({
		queryKey: queryKeys.containers.processes(environmentId, containerId),
		queryFn: ({ signal }) => containerService.getContainerProcesses(containerId, signal, environmentId)
	});
}
