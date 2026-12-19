<script lang="ts">
	import { m } from '#lib/paraglide/messages.js';
	import type { ContainerSummary } from '#lib/types/container.js';
	import type { EnvironmentRow } from '#lib/utils/environments.js';
	import { bytes } from '#lib/utils/formatting.js';

	import TopContainersPanel from './top-containers-panel.svelte';

	let props: { containers: EnvironmentRow<ContainerSummary>[]; loading: boolean; failed: boolean } = $props();
</script>

<TopContainersPanel
	{...props}
	title={m.top_memory()}
	emptyLabel={m.no_running_containers()}
	usage={(container) => container.resourceSample?.memoryUsageBytes ?? 0}
>
	{#snippet value(container)}
		<span class="text-right text-sm whitespace-nowrap text-muted-foreground tabular-nums">
			{bytes.format(container.resourceSample?.memoryUsageBytes ?? 0) ?? '-'}
		</span>
	{/snippet}
</TopContainersPanel>
