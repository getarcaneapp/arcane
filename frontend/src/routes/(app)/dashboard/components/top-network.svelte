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
	title={m.top_network()}
	emptyLabel={m.no_network_traffic()}
	usage={(container) =>
		(container.resourceSample?.networkRxBytesPerSecond ?? 0) + (container.resourceSample?.networkTxBytesPerSecond ?? 0)
	}
>
	{#snippet value(container)}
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
	{/snippet}
</TopContainersPanel>
