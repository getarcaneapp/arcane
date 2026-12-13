<script lang="ts">
	import type { TableViewMode } from '#lib/components/arcane-table/arcane-table.types.svelte.js';
	import { formatRingPercent, getUsageTone, usagePercent, type MetricRingVariant } from '#lib/components/metric-ring.svelte';
	import { Progress } from '#lib/components/ui/progress/index.js';
	import UsageRing from '#lib/components/usage-ring.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import type { HostDiskUsage } from '#lib/types/metrics.js';
	import type { DashboardLiveStatsStatus } from '#lib/types/ui/dashboard.js';
	import { bytes } from '#lib/utils/formatting.js';

	import { formatUsagePercent } from '../../containers/container-table.helpers';

	interface Props {
		/** Null when the live stats carry no value for this metric. */
		percent: number | null;
		status: DashboardLiveStatsStatus;
		variant: Exclude<MetricRingVariant, 'backup'>;
		title: string;
		view?: TableViewMode;
		/** Bytes behind the percentage, shown on hover. */
		usedBytes?: number;
		totalBytes?: number;
		/** Disks behind a combined disk total, listed on hover. */
		disks?: HostDiskUsage[];
	}

	let { percent, status, variant, title, view = 'list', usedBytes, totalBytes, disks }: Props = $props();

	// A single disk already reads as the total, so only a combined total lists its disks.
	const details = $derived.by(() => {
		if (!disks || disks.length < 2) return undefined;
		return disks.map((disk) => {
			const amounts = m.usage_of_total({
				used: bytes.format(disk.usedBytes, { decimalPlaces: 1 }) ?? '',
				total: bytes.format(disk.totalBytes, { decimalPlaces: 1 }) ?? ''
			});
			return `${disk.mountpoint}: ${amounts} (${formatRingPercent(usagePercent(disk.usedBytes, disk.totalBytes))})`;
		});
	});

	const value = $derived(percent === null || Number.isNaN(percent) || status === 'denied' ? undefined : percent);
	const emptyTitle = $derived.by(() => {
		if (status === 'denied') return m.common_access_denied();
		return status === 'unavailable' ? m.stats_unavailable() : undefined;
	});
</script>

<!-- The one live usage cell for the dashboard and agents tables: a ring in tables, a labelled meter in grid cards. -->
{#if view === 'grid'}
	<div class={['flex min-w-0 flex-col gap-2', status === 'stale' && 'opacity-60']}>
		<div class="flex items-baseline justify-between gap-2 text-xs">
			<span class="truncate text-muted-foreground">{title}</span>
			{#if status !== 'loading'}
				<span class="font-medium text-foreground tabular-nums" title={value === undefined ? emptyTitle : details?.join('\n')}>
					{formatUsagePercent(value, false)}
				</span>
			{/if}
		</div>
		{#if status === 'loading'}
			<div class="h-1.5 animate-pulse rounded-full bg-muted"></div>
		{:else}
			<Progress value={Math.min(100, value ?? 0)} max={100} class="h-1.5" tone={getUsageTone(value ?? 0)} />
		{/if}
	</div>
{:else if status === 'loading'}
	<div class="mx-auto size-stat-ring animate-pulse rounded-full bg-muted"></div>
{:else if value === undefined}
	<span class="text-xs text-muted-foreground" title={emptyTitle}>—</span>
{:else}
	<span
		class={['flex justify-center', status === 'stale' && 'opacity-60']}
		title={status === 'stale' ? m.stats_stale() : undefined}
	>
		<UsageRing percent={value} used={usedBytes} total={totalBytes} {variant} {details} />
	</span>
{/if}
