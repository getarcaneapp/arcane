<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';

	import { ContainersIcon } from '#lib/icons/index.js';
	import { ResourcePageLayout, type ActionButton, type StatCardConfig } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { containerListQuery } from '#lib/query/containers.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import type { ContainerStatusCounts } from '#lib/types/container.js';
	import type { ContainerListRequestOptions } from '#lib/types/ui/container.js';
	import { pinViewAction } from '#lib/utils/dashboard-layout.js';
	import {
		ENVIRONMENT_FILTER,
		environmentFilterIds,
		hasShownPermission,
		readableEnvironments
	} from '#lib/utils/environments.js';
	import { confirmAndApplyAllUpdates } from '#lib/utils/update-actions.js';

	import ContainerTable from './components/container-table.svelte';

	let { data } = $props();
	const queryClient = useQueryClient();

	const scope = $derived(environmentStore.shownKey);
	let request = $state.raw(untrack(() => ({ scope, options: data.containerRequestOptions })));
	const requestOptions = $derived.by(() => {
		if (request.scope === scope) return request.options;
		return { ...request.options, pagination: { page: 1, limit: request.options.pagination?.limit ?? 20 } };
	});
	let selectedIds = $derived.by<string[]>(() => {
		void scope;
		return [];
	});
	let containerTable: { retryHostnames(): Promise<void> } | undefined = $state();
	let isApplyingUpdates = $state(false);

	const countsFallback: ContainerStatusCounts = {
		runningContainers: 0,
		stoppedContainers: 0,
		totalContainers: 0,
		unhealthyContainers: 0,
		updatesAvailable: 0
	};

	const containersQuery = createQuery(() => {
		const queryScope = scope;
		const options = requestOptions;
		return {
			...containerListQuery(queryScope, readableEnvironments('containers:list'), options),
			placeholderData: (previous, query) => {
				if (query?.queryKey[1] !== queryScope || !previous) return undefined;
				const picked = environmentFilterIds(options.filters?.[ENVIRONMENT_FILTER]);
				if (picked.length === 0 || previous.data.every((row) => picked.includes(row.environmentId))) return previous;
				return { ...previous, data: [], groups: [] };
			},
			select: (value) => ({ envId: queryScope, value })
		};
	});

	const containers = $derived(containersQuery.data?.value ?? data.containers);
	const resourcesReady = $derived(containersQuery.data?.envId === scope);
	const isRefreshing = $derived(containersQuery.isFetching && !containersQuery.isPending);

	async function refreshContainers() {
		await Promise.all([containersQuery.refetch(), containerTable?.retryHostnames()]);
	}

	function setRequestOptions(options: ContainerListRequestOptions) {
		request = { scope, options };
	}

	const containerStatusCounts = $derived(resourcesReady ? (containers.counts ?? countsFallback) : countsFallback);

	const canCreateContainers = $derived(hasShownPermission('containers:create'));
	const canApplyUpdates = $derived(hasShownPermission('image-updates:apply'));

	const actionButtons: ActionButton[] = $derived.by(() => {
		const buttons: ActionButton[] = [];
		if (canCreateContainers) {
			buttons.push({
				id: 'create',
				action: 'create',
				placement: 'primary',
				label: m.common_create_button({ resource: m.container() }),
				onclick: () => goto(resolve('/(app)/containers/new')),
				disabled: !resourcesReady
			});
		}
		if (canApplyUpdates) {
			buttons.push({
				id: 'check-updates',
				action: 'update',
				label: m.containers_check_updates(),
				onclick: () =>
					confirmAndApplyAllUpdates({
						setLoading: (loading) => (isApplyingUpdates = loading),
						onRefresh: () => queryClient.invalidateQueries({ queryKey: queryKeys.containers.listPrefix(scope) })
					}),
				loading: isApplyingUpdates,
				disabled: !resourcesReady || isApplyingUpdates
			});
		}
		buttons.push(pinViewAction('containers', requestOptions, readableEnvironments('containers:list')), {
			id: 'refresh',
			action: 'refresh',
			placement: 'secondary',
			iconOnly: true,
			label: m.common_refresh(),
			onclick: refreshContainers,
			loading: isRefreshing,
			disabled: isRefreshing
		});
		return buttons;
	});

	function statusFilterCard(status: string): Pick<StatCardConfig, 'onclick' | 'active'> {
		const active = [requestOptions.filters?.['status']].flat().join() === status;
		return {
			active,
			onclick: () => {
				const { status: _, ...filters } = requestOptions.filters ?? {};
				selectedIds = [];
				setRequestOptions({
					...requestOptions,
					filters: active ? filters : { ...filters, status: [status] },
					pagination: {
						page: 1,
						limit: requestOptions.pagination?.limit ?? containers.pagination?.itemsPerPage ?? 20
					}
				});
			}
		};
	}

	const statCards: StatCardConfig[] = $derived([
		{
			title: m.common_total(),
			value: containerStatusCounts.totalContainers,
			icon: ContainersIcon,
			iconColor: 'text-info'
		},
		{
			title: m.common_running(),
			value: containerStatusCounts.runningContainers,
			icon: ContainersIcon,
			iconColor: 'text-success',
			...statusFilterCard('running')
		},
		{
			title: m.common_stopped(),
			value: containerStatusCounts.stoppedContainers,
			icon: ContainersIcon,
			iconColor: 'text-destructive',
			...statusFilterCard('stopped')
		}
	]);
</script>

<ResourcePageLayout title={m.containers()} {actionButtons} {statCards}>
	{#snippet mainContent()}
		{#if resourcesReady}
			<ContainerTable
				bind:this={containerTable}
				{scope}
				{containers}
				bind:selectedIds
				bind:requestOptions={() => requestOptions, setRequestOptions}
				loading={containersQuery.isPlaceholderData}
				onRetry={refreshContainers}
				refreshError={containersQuery.error}
			/>
		{/if}
	{/snippet}
</ResourcePageLayout>
