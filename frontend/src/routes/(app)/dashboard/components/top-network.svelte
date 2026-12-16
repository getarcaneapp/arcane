<script lang="ts">
	import { resolve } from '$app/paths';

	import EnvironmentCell from '#lib/components/arcane-table/cells/environment-cell.svelte';
	import ResourceName from '#lib/components/resource-name.svelte';
	import { Skeleton } from '#lib/components/ui/skeleton/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { ContainerSummary } from '#lib/types/container.js';
	import type { EnvironmentRow } from '#lib/utils/environments.js';
	import { bytes } from '#lib/utils/formatting.js';

	import { getContainerDisplayName } from '../../containers/container-table.helpers';
	import DashboardPanel from './dashboard-panel.svelte';

	const CONTAINER_LIMIT = 5;

	let {
		containers,
		loading,
		failed
	}: {
		containers: EnvironmentRow<ContainerSummary>[];
		loading: boolean;
		failed: boolean;
	} = $props();

	function totalRate(container: ContainerSummary): number {
		return (container.resourceSample?.networkRxBytesPerSecond ?? 0) + (container.resourceSample?.networkTxBytesPerSecond ?? 0);
	}

	const topContainers = $derived(
		containers
			.filter((container) => totalRate(container) > 0)
			.sort((a, b) => totalRate(b) - totalRate(a))
			.slice(0, CONTAINER_LIMIT)
	);
</script>

<DashboardPanel title={m.top_network()}>
	{#if loading && containers.length === 0}
		<div class="space-y-3 py-2">
			<Skeleton class="h-4 w-3/4" />
			<Skeleton class="h-4 w-1/2" />
		</div>
	{:else if topContainers.length === 0}
		<p class="py-2 text-sm text-muted-foreground">{failed ? m.common_unavailable() : m.no_network_traffic()}</p>
	{:else}
		<ul>
			{#each topContainers as container (`${container.environmentId}:${container.id}`)}
				<li>
					<a
						href={resolve(`/(app)/containers/[containerId]?env=${encodeURIComponent(container.environmentId)}`, {
							containerId: container.id
						})}
						class="-mx-2 grid grid-cols-content-action items-center gap-3 rounded-md hover-glow px-2 py-2.5"
					>
						<span class="flex min-w-0 flex-col items-start gap-1">
							<ResourceName name={getContainerDisplayName(container)} class="text-sm font-medium" />
							<EnvironmentCell value={container.environmentId} />
						</span>
						<span class="flex flex-col items-end text-sm whitespace-nowrap text-muted-foreground tabular-nums">
							<span title={m.network_received()}>
								<span aria-hidden="true">↓</span><span class="sr-only">{m.network_received()}</span>
								{m.bytes_per_second({ value: bytes.format(container.resourceSample?.networkRxBytesPerSecond ?? 0) ?? '' })}
							</span>
							<span title={m.network_sent()}>
								<span aria-hidden="true">↑</span><span class="sr-only">{m.network_sent()}</span>
								{m.bytes_per_second({ value: bytes.format(container.resourceSample?.networkTxBytesPerSecond ?? 0) ?? '' })}
							</span>
						</span>
					</a>
				</li>
			{/each}
		</ul>
	{/if}
</DashboardPanel>
