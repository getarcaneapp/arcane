<script lang="ts">
	import UsageRing from '#lib/components/usage-ring.svelte';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		value?: number;
		limit?: number;
		loading?: boolean;
		stopped?: boolean;
		unavailable?: boolean;
		type: 'cpu' | 'memory';
	}

	let { value, limit, loading = false, stopped = false, unavailable = false, type }: Props = $props();
</script>

<div class="mx-auto flex size-stat-ring shrink-0 items-center justify-center whitespace-nowrap">
	{#if stopped}
		<span class="text-xs text-muted-foreground">{m.common_na()}</span>
	{:else if unavailable && value === undefined}
		<span class="text-xs text-muted-foreground">{m.common_unavailable()}</span>
	{:else if loading}
		<span class="size-full animate-pulse rounded-full bg-muted"></span>
	{:else if type === 'cpu' && value !== undefined}
		<UsageRing percent={value} variant="cpu" />
	{:else if type === 'memory' && value !== undefined}
		<UsageRing used={value} total={limit} />
	{:else}
		<span class="text-xs text-muted-foreground">—</span>
	{/if}
</div>
