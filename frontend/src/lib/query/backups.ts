import type { Activity, BackupStorageStats, EnvironmentRef } from '@getarcaneapp/types';
import { queryOptions } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { activityService } from '#lib/services/activity-service.js';
import { remoteDestinationService } from '#lib/services/remote-destination-service.js';
import { systemBackupService } from '#lib/services/system-backup-service.js';
import { environmentStore, LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import { hasPermission } from '#lib/utils/auth.js';
import { environmentScope, fetchAcrossEnvironments, readEachEnvironment } from '#lib/utils/environments.js';

export function systemBackupHistoryQuery(scope: string, requestOptions: SearchPaginationSortRequest) {
	return queryOptions({
		queryKey: queryKeys.systemBackups.history(scope, requestOptions),
		queryFn: (context) => {
			// Saved backup records need no Docker, so the manager stays listed even when its local Docker is off.
			const environments = environmentStore.enabled.filter((env) => hasPermission('volumes:read', env.id));
			if (environments.length > 0) {
				return fetchAcrossEnvironments(
					environments,
					requestOptions,
					(id, request, config) => systemBackupService.listHistory(id, request, config),
					context,
					environmentStore.enabled
				);
			}
			return fetchAcrossEnvironments(
				environmentStore.available.filter((env) => env.id === LOCAL_DOCKER_ENVIRONMENT_ID),
				requestOptions,
				(_id, request, config) => systemBackupService.listManagerHistory(request, config),
				context,
				environmentStore.enabled
			);
		}
	});
}

export function backupStorageStatsQuery(environments: EnvironmentRef[]) {
	return queryOptions({
		queryKey: queryKeys.systemBackups.storageStats(environmentScope(environments)),
		queryFn: () =>
			readEachEnvironment(environments, (id, config) => systemBackupService.getStorageStats(id, config), {
				repositories: []
			} satisfies BackupStorageStats)
	});
}

export function systemBackupPoliciesQuery() {
	return queryOptions({
		queryKey: queryKeys.systemBackups.policies(),
		queryFn: () => systemBackupService.getPolicies()
	});
}

export function systemBackupOptionsQuery() {
	return queryOptions({
		queryKey: queryKeys.systemBackups.systemOptions(),
		queryFn: () => systemBackupService.listSystemOptions()
	});
}

export function systemVolumeBackupConfigQuery() {
	return queryOptions({
		queryKey: queryKeys.systemBackups.systemVolumeConfig(),
		queryFn: () => systemBackupService.getSystemVolumeConfig()
	});
}

export function projectBackupConfigQuery() {
	return queryOptions({
		queryKey: queryKeys.systemBackups.projectConfig(),
		queryFn: () => systemBackupService.getProjectConfig()
	});
}

export function systemProjectBackupOptionsQuery() {
	return queryOptions({
		queryKey: queryKeys.systemBackups.projectOptions(),
		queryFn: () => systemBackupService.listProjectOptions()
	});
}

export function remoteDestinationListQuery(requestOptions: SearchPaginationSortRequest) {
	return queryOptions({
		queryKey: queryKeys.remoteDestinations.list(requestOptions),
		queryFn: () => remoteDestinationService.list(requestOptions)
	});
}

export function remoteDestinationAllQuery() {
	return queryOptions({
		queryKey: queryKeys.remoteDestinations.listAll(),
		queryFn: () => remoteDestinationService.listAll()
	});
}

export function systemVolumeBackupOptionsQuery() {
	return queryOptions({
		queryKey: queryKeys.systemBackups.systemVolumeOptions(),
		queryFn: () => systemBackupService.listSystemVolumeOptions()
	});
}

export function backupActivityIdsQuery(
	environmentId: string,
	resourceKey: string,
	matches: (activity: Activity) => boolean,
	discover: ((environmentId: string) => Promise<string[]>) | undefined
) {
	return queryOptions({
		queryKey: queryKeys.backupActivities.active(environmentId, resourceKey, !!discover),
		queryFn: async ({ signal }): Promise<string[]> => {
			if (discover) return discover(environmentId);
			const activities: Activity[] = [];
			for (const status of ['queued', 'running']) {
				let page = 1;
				let hasNextPage = false;
				do {
					const result = await activityService.getActivities(
						{ pagination: { page, limit: 100 }, filters: { status } },
						environmentId
					);
					signal.throwIfAborted();
					activities.push(...result.data);
					hasNextPage = result.pagination.hasNextPage ?? false;
					page++;
				} while (hasNextPage);
			}
			return activities.filter(matches).map((activity) => activity.id);
		}
	});
}
