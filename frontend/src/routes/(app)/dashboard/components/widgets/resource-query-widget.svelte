<script lang="ts">
	import { resolve } from '$app/paths';
	import type {
		DashboardWidgetConfig,
		EnvironmentFailure,
		EnvironmentRef,
		PaginationResponse
	} from '@getarcaneapp/types';
	import { Badge, type BadgeVariant } from '@getarcaneapp/ui/badge';
	import * as Card from '@getarcaneapp/ui/card';
	import { Skeleton } from '@getarcaneapp/ui/skeleton';
	import { createQuery, keepPreviousData, skipToken, useQueryClient } from '@tanstack/svelte-query';

	import EnvironmentCell from '#lib/components/arcane-table/cells/environment-cell.svelte';
	import * as StatStrip from '#lib/components/stat-strip/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { containerListQuery } from '#lib/query/containers.js';
	import { imageListQuery } from '#lib/query/images.js';
	import { networkListQuery } from '#lib/query/networks.js';
	import { projectListQuery } from '#lib/query/projects.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { volumeListQuery } from '#lib/query/volumes.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import type { DashboardWidget } from '#lib/utils/dashboard-layout.js';
	import { getStatusVariant } from '#lib/utils/docker.js';
	import { limitEnvironments, throwIfAllFailed, type EnvironmentRow } from '#lib/utils/environments.js';
	import { capitalizeFirstLetter } from '#lib/utils/formatting.js';

	import {
		getContainerDisplayName,
		getContainerStatusLabel,
		getStateBadgeVariant
	} from '../../../containers/container-table.helpers';
	import { shouldLoadEnvironment } from '../../overview.helpers';
	import DashboardPanel from '../dashboard-panel.svelte';
	import FailedEnvironmentsNote from '../failed-environments-note.svelte';
	import { DEFAULT_RESOURCE_LIMIT, RESOURCE_KINDS } from './resource-kinds';

	type ResourceLink = {
		[K in NonNullable<DashboardWidgetConfig['resourceKind']>]: [`${K}/${string}?env=${string}`];
	}[NonNullable<DashboardWidgetConfig['resourceKind']>];
	type ResourceRow = {
		key: string;
		name: string;
		status: string;
		variant: BadgeVariant;
		link: ResourceLink;
		environmentId: string;
	};
	type ResourceResult = { total: number; rows: ResourceRow[]; failedEnvironments: EnvironmentFailure[] };
	type ResourcePage<T> = {
		data: EnvironmentRow<T>[];
		pagination: PaginationResponse;
		failedEnvironments?: EnvironmentFailure[];
	};

	let { widget }: { widget: DashboardWidget } = $props();

	const queryClient = useQueryClient();

	const config = $derived(widget.config ?? {});
	const kind = $derived(config.resourceKind);
	const definition = $derived(kind ? RESOURCE_KINDS[kind] : undefined);
	const title = $derived(widget.title || (definition?.label() ?? m.filtered_resources()));
	const environments = $derived.by((): EnvironmentRef[] => {
		if (!definition) return [];
		const picked = config.environmentIds ?? [];
		return environmentStore.available.filter(
			(environment) =>
				shouldLoadEnvironment(environment) &&
				hasPermission(definition.permission, environment.id) &&
				(picked.length === 0 || picked.includes(environment.id))
		);
	});
	const request = $derived<SearchPaginationSortRequest>({
		search: config.search,
		filters: config.filters,
		pagination: { page: 1, limit: config.limit ?? DEFAULT_RESOURCE_LIMIT }
	});

	function toResult<T extends { id: string }>(
		page: ResourcePage<T>,
		describe: (item: EnvironmentRow<T>) => Pick<ResourceRow, 'name' | 'status' | 'variant' | 'link'>
	): ResourceResult {
		return {
			total: page.pagination.totalItems,
			rows: page.data.map((item) => ({
				...describe(item),
				key: `${item.environmentId}:${item.id}`,
				environmentId: item.environmentId
			})),
			failedEnvironments: page.failedEnvironments ?? []
		};
	}

	function inUseBadge(inUse: boolean): Pick<ResourceRow, 'status' | 'variant'> {
		return inUse ? { status: m.common_in_use(), variant: 'green' } : { status: m.common_unused(), variant: 'amber' };
	}

	async function loadResources(
		resourceKind: NonNullable<DashboardWidgetConfig['resourceKind']>,
		scope: string,
		targets: EnvironmentRef[],
		options: SearchPaginationSortRequest
	): Promise<ResourceResult> {
		switch (resourceKind) {
			case 'containers':
				return toResult(await queryClient.fetchQuery(containerListQuery(scope, targets, options)), (container) => ({
					name: getContainerDisplayName(container),
					status: getContainerStatusLabel(container.state),
					variant: getStateBadgeVariant(container.state),
					link: [`containers/${container.id}?env=${encodeURIComponent(container.environmentId)}`]
				}));
			case 'projects':
				return toResult(await queryClient.fetchQuery(projectListQuery(scope, targets, options)), (project) => ({
					name: project.name,
					status: capitalizeFirstLetter(project.status),
					variant: getStatusVariant(project.status),
					link: [`projects/${project.id}?env=${encodeURIComponent(project.environmentId)}`]
				}));
			case 'images':
				return toResult(await queryClient.fetchQuery(imageListQuery(scope, targets, options)), (image) => ({
					...inUseBadge(image.inUse),
					name: `${image.repo}:${image.tag}`,
					link: [`images/${image.id}?env=${encodeURIComponent(image.environmentId)}`]
				}));
			case 'volumes':
				return toResult(await queryClient.fetchQuery(volumeListQuery(scope, targets, options)), (volume) => ({
					...inUseBadge(volume.inUse),
					name: volume.name,
					link: [`volumes/${volume.id}?env=${encodeURIComponent(volume.environmentId)}`]
				}));
			case 'networks':
				return toResult(await queryClient.fetchQuery(networkListQuery(scope, targets, options)), (network) => ({
					...inUseBadge(network.inUse),
					name: network.name,
					link: [`networks/${network.id}?env=${encodeURIComponent(network.environmentId)}`]
				}));
		}
	}

	const resourcesQuery = createQuery(() => {
		const resourceKind = kind;
		const scope = environments.map((environment) => environment.id).join(',');
		return {
			queryKey: queryKeys.dashboard.resourceQuery(resourceKind, scope, request),
			queryFn:
				resourceKind && environments.length > 0
					? async () => {
							const result = await loadResources(resourceKind, scope, environments, request);
							throwIfAllFailed(result.failedEnvironments, limitEnvironments(environments).included.length);
							return result;
						}
					: skipToken,
			placeholderData: keepPreviousData
		};
	});

	const errorMessage = $derived(resourcesQuery.error ? extractApiErrorMessage(resourcesQuery.error) : null);
	const loading = $derived(environments.length > 0 && resourcesQuery.isPending);
	const failedEnvironments = $derived(resourcesQuery.data?.failedEnvironments ?? []);
</script>

{#if config.display === 'list'}
	<DashboardPanel {title}>
		{#if !definition}
			<p class="py-2 text-sm text-muted-foreground">{m.common_not_configured()}</p>
		{:else if loading}
			<div class="space-y-3 py-2">
				<Skeleton class="h-4 w-3/4" />
				<Skeleton class="h-4 w-1/2" />
			</div>
		{:else if errorMessage}
			<div class="space-y-1 py-2">
				<p class="text-sm text-muted-foreground">{m.common_unavailable()}</p>
				<p class="text-xs whitespace-pre-line text-muted-foreground">{errorMessage}</p>
			</div>
		{:else if environments.length === 0}
			<p class="py-2 text-sm text-muted-foreground">{m.common_unavailable()}</p>
		{:else if (resourcesQuery.data?.rows.length ?? 0) === 0}
			<p class="py-2 text-sm text-muted-foreground">{m.common_no_results_found()}</p>
			<FailedEnvironmentsNote {failedEnvironments} />
		{:else}
			<ul>
				{#each resourcesQuery.data?.rows ?? [] as row (row.key)}
					<li>
						<a
							href={resolve(...row.link)}
							class="-mx-2 grid grid-cols-content-action items-center gap-3 rounded-md hover-glow px-2 py-2.5"
						>
							<span class="min-w-0 space-y-1">
								<span class="block truncate text-sm font-medium">{row.name}</span>
								{#if environments.length > 1}
									<EnvironmentCell value={row.environmentId} />
								{/if}
							</span>
							<Badge variant={row.variant} size="sm">{row.status}</Badge>
						</a>
					</li>
				{/each}
			</ul>
			<FailedEnvironmentsNote {failedEnvironments} />
		{/if}
	</DashboardPanel>
{:else}
	<Card.Root class="h-full min-w-0">
		<dl class="flex h-full w-full items-center justify-center p-5">
			<StatStrip.Item
				label={title}
				value={definition && !errorMessage && environments.length > 0 ? (resourcesQuery.data?.total ?? null) : null}
				icon={definition?.icon}
				href={definition?.listHref()}
				{loading}
			>
				{#if !definition}
					{m.common_not_configured()}
				{:else if errorMessage}
					<span class="line-clamp-2" title={errorMessage}>{errorMessage}</span>
				{:else if environments.length === 0}
					{m.common_unavailable()}
				{:else if environments.length > 1}
					{m.across_count_environments({ count: environments.length })}
				{/if}
			</StatStrip.Item>
		</dl>
	</Card.Root>
{/if}
