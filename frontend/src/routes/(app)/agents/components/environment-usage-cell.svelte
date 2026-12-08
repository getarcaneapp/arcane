<script lang="ts">
	import type { TableViewMode } from '#lib/components/arcane-table/arcane-table.types.svelte.js';
	import MetricRing, { formatRingPercent, getUsageTone, type MetricRingVariant } from '#lib/components/metric-ring.svelte';
	import { Progress } from '#lib/components/ui/progress/index.js';
	import UsageRing from '#lib/components/usage-ring.svelte';
	import { m } from '#lib/paraglide/messages.js';

	import { formatUsagePercent } from '../../containers/container-table.helpers';

	interface Props {
		/** Undefined when the environment reports no host stats. */
		percent: number | undefined;
		variant: Exclude<MetricRingVariant, 'backup'>;
		title: string;
		view: TableViewMode;
		/** Bytes behind the percentage, shown on hover like the dashboard and container list. */
		usedBytes?: number;
		totalBytes?: number;
		/** Hover lines for what makes up the total, such as each disk. */
		details?: string[];
	}

	let { percent, variant, title, view, usedBytes, totalBytes, details }: Props = $props();
</script>

<!-- Mirrors the container list: a ring in the table, a labelled meter in grid cards. -->
{#if view === 'grid'}
	<div class="flex min-w-0 flex-col gap-2">
		<div class="flex items-baseline justify-between gap-2 text-xs">
			<span class="truncate text-muted-foreground">{title}</span>
			<span
				class="font-medium text-foreground tabular-nums"
				title={percent === undefined ? m.host_stats_unavailable() : details?.join('\n')}
			>
				{formatUsagePercent(percent, false)}
			</span>
		</div>
		<Progress value={Math.min(100, percent ?? 0)} max={100} class="h-1.5" tone={getUsageTone(percent ?? 0)} />
	</div>
{:else}
	<div class="mx-auto flex size-stat-ring shrink-0 items-center justify-center whitespace-nowrap">
		{#if percent === undefined}
			<span class="text-xs text-muted-foreground" title={m.host_stats_unavailable()}>—</span>
			<span class="sr-only">{m.host_stats_unavailable()}</span>
		{:else if usedBytes !== undefined && variant !== 'cpu'}
			<UsageRing used={usedBytes} total={totalBytes} {variant} tone={getUsageTone(percent)} size={44} {details} />
		{:else}
			<MetricRing {percent} {variant} tone={getUsageTone(percent)} size={44} stroke={3}>
				<span class="text-xs font-medium text-foreground tabular-nums">{formatRingPercent(percent)}</span>
			</MetricRing>
		{/if}
	</div>
{/if}
