<script lang="ts">
	import * as ArcaneTooltip from '#lib/components/arcane-tooltip/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { UpdaterOverview } from '#lib/types/updater.js';
	import { formatDate, plainDateToInstantString } from '#lib/utils/formatting.js';

	let { trend, days }: { trend: UpdaterOverview['trend']; days: number } = $props();

	const points = $derived.by(() => {
		const byDate = new Map(trend.map((point) => [point.date, point]));
		const today = Temporal.Now.plainDateISO('UTC');
		return Array.from({ length: days }, (_, index) => {
			const date = today.subtract({ days: days - index - 1 });
			const point = byDate.get(date.toString());
			const updated = point?.updated ?? 0;
			const failed = point?.failed ?? 0;
			const blocked = point?.blocked ?? 0;
			const label = formatDate(plainDateToInstantString(date), { dateStyle: 'month-day' });
			return {
				label,
				updated,
				failed,
				blocked,
				total: updated + failed + blocked,
				description: m.daily_update_counts({ date: label, updated, failed, blocked })
			};
		});
	});
	const ceiling = $derived(Math.max(1, ...points.map((point) => point.total)));
</script>

<figure class="min-w-0">
	<figcaption class="mb-4 text-sm font-medium">{m.updates_per_day()}</figcaption>
	<div class="relative mx-1 h-24 border-y border-border/60">
		<span class="absolute top-0 right-0 -translate-y-full text-xs text-muted-foreground tabular-nums">{ceiling}</span>
		<div class="flex h-full items-end">
			{#each points as point (point.label)}
				{#if point.total}
					<ArcaneTooltip.Root>
						<ArcaneTooltip.Trigger
							class="flex h-full min-w-0 flex-1 flex-col justify-end hover:bg-muted/60"
							aria-label={point.description}
						>
							{#each
								[
									{ count: point.blocked, color: 'bg-warning' },
									{ count: point.failed, color: 'bg-destructive' },
									{ count: point.updated, color: 'bg-primary' }
								] as segment (segment.color)
							}
								{#if segment.count}
									<span
										class={['mx-auto block h-(--segment-height) w-3/4 max-w-6', segment.color]}
										style:--segment-height={`${(segment.count / ceiling) * 100}%`}
									></span>
								{/if}
							{/each}
						</ArcaneTooltip.Trigger>
						<ArcaneTooltip.Content>{point.description}</ArcaneTooltip.Content>
					</ArcaneTooltip.Root>
				{:else}
					<span class="flex-1"></span>
				{/if}
			{/each}
		</div>
	</div>
	<div class="mt-2 flex justify-between text-xs text-muted-foreground">
		{#each [0, 0.25, 0.5, 0.75, 1] as position (position)}
			<span class={['sm:inline', { hidden: position === 0.25 || position === 0.75 }]}>
				{points[Math.round((days - 1) * position)]?.label}
			</span>
		{/each}
	</div>
</figure>
