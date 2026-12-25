import { queryOptions } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { buildWorkspaceService } from '#lib/services/build-workspace-service.js';
import { imageService } from '#lib/services/image-service.js';
import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import { parseImageRef } from '#lib/utils/docker.js';
import { environmentRows, fetchAcrossEnvironments, sumAcrossEnvironments } from '#lib/utils/environments.js';

export function imageListQuery(
	scope: string,
	environments: EnvironmentRef[],
	requestOptions: SearchPaginationSortRequest
) {
	return queryOptions({
		queryKey: queryKeys.images.list(scope, requestOptions),
		queryFn: () =>
			fetchAcrossEnvironments(environments, requestOptions, (id, request, config) =>
				imageService.getImagesForEnvironment(id, request, config)
			)
	});
}

export function imageUsageCountsQuery(scope: string, environments: EnvironmentRef[]) {
	return queryOptions({
		queryKey: queryKeys.images.usageCounts(scope),
		queryFn: () =>
			sumAcrossEnvironments(environments, (id, config) => imageService.getImageUsageCountsForEnvironment(id, config), {
				imagesInuse: 0,
				imagesUnused: 0,
				totalImages: 0,
				totalImageSize: 0
			})
	});
}

export type MergedUpdaterOverview = Awaited<ReturnType<typeof fetchUpdaterOverview>>;

async function fetchUpdaterOverview(environments: EnvironmentRef[], days: number) {
	const overview = await sumAcrossEnvironments(
		environments,
		(id, config) => imageService.getUpdaterOverview(id, days, config),
		{
			totals: { updated: 0, failed: 0, blocked: 0, containers: 0, projects: 0 },
			trend: [],
			topContainers: [],
			topProjects: [],
			recent: []
		}
	);
	return {
		...overview,
		topContainers: environmentRows(overview.topContainers, environments),
		topProjects: environmentRows(overview.topProjects, environments),
		recent: environmentRows(overview.recent, environments),
		failures: environmentRows(overview.failures ?? [], environments)
	};
}

export function updaterOverviewQuery(scope: string, environments: EnvironmentRef[], days: number) {
	return queryOptions({
		queryKey: queryKeys.images.updaterOverview(scope, days),
		queryFn: () => fetchUpdaterOverview(environments, days)
	});
}

export function imageDetailQuery(environmentId: string, imageId: string) {
	return queryOptions({
		queryKey: queryKeys.images.detail(environmentId, imageId),
		queryFn: async () => {
			const image = await imageService.getImageForEnvironment(environmentId, imageId);
			const firstTag = image.repoTags?.[0];
			if (!firstTag || firstTag === '<none>:<none>') return { ...image, repo: '<none>', tag: '<none>' };
			return { ...image, ...parseImageRef(firstTag) };
		}
	});
}

export function imageBuildListQuery(
	scope: string,
	environments: EnvironmentRef[],
	requestOptions: SearchPaginationSortRequest
) {
	return queryOptions({
		queryKey: queryKeys.images.buildsList(scope, requestOptions),
		queryFn: () =>
			fetchAcrossEnvironments(environments, requestOptions, (id, request, config) =>
				imageService.getImageBuilds(request, id, config)
			)
	});
}

export function imageUploadLimitQuery(environmentId: string) {
	return queryOptions({
		queryKey: queryKeys.images.uploadLimit(environmentId),
		queryFn: async () =>
			(await imageService.getImagesForEnvironment(environmentId, { pagination: { page: 1, limit: 1 } }))
				.maxImageUploadSize
	});
}

export function imageHistoryQuery(environmentId: string, imageId: string) {
	return queryOptions({
		queryKey: queryKeys.images.history(environmentId ?? '', imageId),
		queryFn: async () => {
			await environmentStore.ready;
			return imageService.getImageHistory(imageId, environmentId);
		}
	});
}

export function imageBuildRecordQuery(environmentId: string, buildId: string | null) {
	return queryOptions({
		queryKey: queryKeys.images.buildRecord(environmentId, buildId ?? 'none'),
		queryFn: () => imageService.getImageBuild(buildId ?? '', environmentId)
	});
}

// currentDigest only keys the cache so running-version notes refetch after the image changes.
export function imageReleaseNotesQuery(
	environmentId: string,
	imageRef: string,
	version?: string,
	digest?: string,
	currentDigest?: string
) {
	return queryOptions({
		queryKey: queryKeys.images.releaseNotes(environmentId, imageRef, version ?? '', digest ?? '', currentDigest ?? ''),
		queryFn: () => imageService.getImageReleaseNotes(environmentId, imageRef, { version, digest })
	});
}

export function buildWorkspaceQuery(environmentId: string) {
	return queryOptions({
		queryKey: queryKeys.buildWorkspace.workspace(environmentId),
		queryFn: () => buildWorkspaceService.getWorkspace(environmentId)
	});
}
