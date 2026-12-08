<script lang="ts">
	import { formatRingPercent, getUsageTone } from '#lib/components/metric-ring.svelte';
	import { Progress } from '#lib/components/ui/progress/index.js';
	import { VolumesIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { HostDiskUsage } from '#lib/types/metrics.js';
	import { bytes } from '#lib/utils/formatting.js';

	interface Props {
		disks: HostDiskUsage[];
	}

	let { disks }: Props = $props();

	const formatBytes = (value: number) => bytes.format(value, { decimalPlaces: 1 }) ?? '';
	const percentOf = (used: number, total: number) => (total > 0 ? (used / total) * 100 : 0);

	const totals = $derived(
		disks.reduce((sum, disk) => ({ used: sum.used + disk.usedBytes, total: sum.total + disk.totalBytes }), { used: 0, total: 0 })
	);
</script>

<div class="rounded-lg border border-border/60 bg-card p-4">
	<div class="mb-3 flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
		<h4 class="flex items-center gap-2 text-sm font-medium">
			<VolumesIcon class="size-4 text-muted-foreground" />
			{m.disks()}
		</h4>
		<span class="text-xs text-muted-foreground tabular-nums">
			{m.usage_of_total({ used: formatBytes(totals.used), total: formatBytes(totals.total) })} · {formatRingPercent(
				percentOf(totals.used, totals.total)
			)}
		</span>
	</div>
	<ul class="divide-y divide-border/60">
		{#each disks as disk (disk.mountpoint)}
			{@const percent = percentOf(disk.usedBytes, disk.totalBytes)}
			<li class="flex flex-wrap items-center gap-x-4 gap-y-2 py-3 first:pt-0 last:pb-0">
				<div class="min-w-0 flex-1 sm:w-64 sm:flex-none">
					<div class="truncate font-mono text-sm" title={disk.mountpoint}>{disk.mountpoint}</div>
					<div class="truncate text-xs text-muted-foreground">
						{[disk.device, disk.fstype].filter(Boolean).join(' · ')}
					</div>
				</div>
				<!-- Below the labels on narrow screens, between them from sm up. -->
				<Progress
					value={Math.min(100, percent)}
					max={100}
					class="order-last h-1.5 w-full sm:order-none sm:w-auto sm:flex-1"
					tone={getUsageTone(percent)}
				/>
				<div class="shrink-0 text-right tabular-nums sm:w-40">
					<div class="text-sm font-medium">{formatRingPercent(percent)}</div>
					<div class="text-xs text-muted-foreground">
						{m.usage_of_total({ used: formatBytes(disk.usedBytes), total: formatBytes(disk.totalBytes) })}
					</div>
				</div>
			</li>
		{/each}
	</ul>
	<p class="mt-3 text-xs text-muted-foreground">{m.host_disks_hint()}</p>
</div>
