<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';

	import EnvironmentAlerts from '#lib/components/environment-alerts.svelte';
	import NetworkDiagram from '#lib/components/network-diagram/network-diagram.svelte';
	import { ResourcePageLayout, type ActionButton } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { networkTopologyQuery } from '#lib/query/networks.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';

	let { data } = $props();

	const scope = $derived(environmentStore.shownKey);

	const topologyQuery = createQuery(() => ({
		...networkTopologyQuery(scope),
		initialData: data.scope === scope ? data.topology : undefined
	}));
	const topology = $derived(topologyQuery.data ?? null);

	async function refresh() {
		await topologyQuery.refetch();
	}

	const isRefreshing = $derived(topologyQuery.isFetching && !topologyQuery.isPending);

	const actionButtons: ActionButton[] = $derived([
		{
			id: 'refresh',
			action: 'refresh',
			placement: 'secondary',
			iconOnly: true,
			label: m.common_refresh(),
			onclick: refresh,
			loading: isRefreshing,
			disabled: topologyQuery.isFetching
		}
	]);
</script>

<ResourcePageLayout title={m.networks_topology_title()} {actionButtons}>
	{#snippet mainContent()}
		{#if topology}
			<div class="space-y-4">
				<EnvironmentAlerts overview={topology} onRetry={refresh} />
				<NetworkDiagram {topology} />
			</div>
		{/if}
	{/snippet}
</ResourcePageLayout>
