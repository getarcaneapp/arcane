<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import type { PodmanPodActionAction } from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { Badge } from '@getarcaneapp/ui/badge';
	import * as Tabs from '@getarcaneapp/ui/tabs';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';

	import ActionButtonGroup from '#lib/components/action-button-group/action-button-group.svelte';
	import type { ActionButton } from '#lib/components/action-button-group/types.js';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import { InspectJsonCard } from '#lib/components/resource-detail/index.js';
	import ResourceNotFound from '#lib/components/resource-not-found.svelte';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import {
		AlertIcon,
		ContainersIcon,
		InfoIcon,
		InspectIcon,
		LayoutListIcon,
		NetworksIcon,
		StatsIcon,
		CpuIcon
	} from '#lib/icons/index.js';
	import TabbedPageLayout from '#lib/layouts/tabbed-page-layout.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { podmanPodQuery } from '#lib/query/podman.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { podmanStateVariant } from '#lib/utils/podman.js';

	import PodContainers from '../components/pod-containers.svelte';
	import PodNetwork from '../components/pod-network.svelte';
	import PodOverview from '../components/pod-overview.svelte';
	import PodProcesses from '../components/pod-processes.svelte';
	import PodResources from '../components/pod-resources.svelte';
	import PodStats from '../components/pod-stats.svelte';
	import { availablePodActions, confirmRemovePod, podActionLabels, runPodAction } from '../pod-actions';

	let { data } = $props();

	const queryClient = useQueryClient();
	const envId = $derived(data.envId);
	const podQuery = createQuery(() => ({
		...podmanPodQuery(envId, data.pod.id),
		initialData: data.pod,
		retry: false
	}));
	const pod = $derived(podQuery.data ?? data.pod);
	const isRunning = $derived(pod.state.toLowerCase() === 'running');

	const primaryActions: PodmanPodActionAction[] = ['stop', 'unpause', 'start'];
	let pendingAction = $state<PodmanPodActionAction | null>(null);

	async function refresh() {
		await queryClient.invalidateQueries({ queryKey: queryKeys.podman.environment(envId) });
	}

	function lifecycleButton(action: PodmanPodActionAction, placement: 'primary' | 'secondary' | 'menu'): ActionButton {
		return {
			id: action,
			action,
			group: 'lifecycle',
			placement,
			label: podActionLabels[action](),
			loading: pendingAction === action,
			disabled: pendingAction !== null,
			onclick: () =>
				runPodAction(
					{ ...pod, environmentId: envId },
					action,
					refresh,
					(loading) => (pendingAction = loading ? action : null)
				)
		};
	}

	const actions: ActionButton[] = $derived.by(() => {
		const available = availablePodActions(
			pod.state,
			(pod.containers ?? []).map((container) => container.state),
			envId
		);
		const primary = primaryActions.find((action) => available.includes(action));
		const buttons = available.map((action) => {
			if (action === primary) return lifecycleButton(action, 'primary');
			return lifecycleButton(action, action === 'restart' ? 'secondary' : 'menu');
		});
		if (hasPermission('podman-pods:delete', envId)) {
			buttons.push({
				id: 'remove',
				action: 'remove',
				group: 'danger',
				destructive: true,
				placement: 'menu',
				label: m.common_remove(),
				onclick: () => confirmRemovePod({ ...pod, environmentId: envId }, () => goto(resolve('/(app)/podman/pods')))
			});
		}
		return buttons;
	});

	const urlTab = useUrlTab({
		tabs: () => [
			{ value: 'overview', label: m.common_overview(), icon: InfoIcon },
			{ value: 'containers', label: m.containers(), icon: ContainersIcon },
			{ value: 'network', label: m.resource_networks_cap(), icon: NetworksIcon },
			{ value: 'resources', label: m.common_resources(), icon: CpuIcon },
			{ value: 'stats', label: m.containers_nav_metrics(), icon: StatsIcon },
			{ value: 'processes', label: m.containers_processes_title(), icon: LayoutListIcon },
			{ value: 'inspect', label: m.common_inspect(), icon: InspectIcon }
		],
		defaultTab: () => 'overview'
	});
</script>

{#if pod}
	<TabbedPageLayout
		backUrl={resolve('/(app)/podman/pods')}
		backLabel={m.common_back()}
		tabItems={urlTab.items}
		selectedTab={urlTab.value}
		onTabChange={urlTab.select}
	>
		{#snippet headerInfo()}
			<div class="flex flex-wrap items-center gap-x-2 gap-y-1">
				<div class="flex min-h-9 min-w-0 items-center @max-xl:flex-wrap">
					<EnvironmentDestinationSelect value={envId} variant="prefix" readonly />
					<h1 class="min-w-0 truncate text-sm font-semibold sm:max-w-56 md:max-w-72 lg:max-w-88" title={pod.name}>
						{pod.name}
					</h1>
				</div>
				<Badge variant={podmanStateVariant(pod.state)} minWidth="20">{pod.state}</Badge>
			</div>
		{/snippet}

		{#snippet headerActions()}
			{#if actions.length > 0}
				<ActionButtonGroup buttons={actions} />
			{/if}
		{/snippet}

		{#snippet subHeader()}
			{#if podQuery.isError}
				<Alert.Root variant="destructive" class="mt-3">
					<AlertIcon class="size-4" />
					<Alert.Title>{m.podman_updates_paused()}</Alert.Title>
					<Alert.Description>{extractApiErrorMessage(podQuery.error)}</Alert.Description>
				</Alert.Root>
			{/if}
		{/snippet}

		{#snippet tabContent(activeTab)}
			<Tabs.Content value="overview" class="h-full">
				<PodOverview {pod} />
			</Tabs.Content>

			<Tabs.Content value="containers" class="h-full">
				<PodContainers {pod} {envId} />
			</Tabs.Content>

			<Tabs.Content value="network" class="h-full">
				<PodNetwork infraConfig={pod.infraConfig} />
			</Tabs.Content>

			<Tabs.Content value="resources" class="h-full">
				<PodResources {pod} />
			</Tabs.Content>

			<Tabs.Content value="stats" class="h-full">
				{#if activeTab === 'stats'}
					<PodStats containers={pod.containers ?? []} {envId} {isRunning} />
				{/if}
			</Tabs.Content>

			<Tabs.Content value="processes" class="h-full">
				{#if activeTab === 'processes'}
					<PodProcesses podId={pod.id} {envId} {isRunning} />
				{/if}
			</Tabs.Content>

			<Tabs.Content value="inspect" class="h-full">
				<InspectJsonCard description={m.podman_pod_inspect_description()} json={JSON.stringify(pod, null, 2)} />
			</Tabs.Content>
		{/snippet}
	</TabbedPageLayout>
{:else}
	<ResourceNotFound
		resource={m.podman_pod()}
		resourceListTitle={m.podman_pods_title()}
		backHref={resolve('/(app)/podman/pods')}
		onRetry={() => podQuery.refetch()}
	/>
{/if}
