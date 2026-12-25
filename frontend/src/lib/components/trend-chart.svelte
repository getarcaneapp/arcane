<script lang="ts">
	import { formatDate, plainDateToInstantString } from '#lib/utils/formatting.js';

	interface Props {
		/** `secondary` draws a second line in the destructive color. */
		points: { date: string; value: number; secondary?: number; tooltip?: string }[];
		days: number;
		/** Accessible summary built from the first and last plotted values. */
		label: (from: number, to: number) => string;
		max?: number;
		ticks?: number[];
		height?: number;
	}

	let { points, days, label, max = 100, ticks = [40, 70, 90], height = 120 }: Props = $props();

	const PAD_TOP = 8;
	const PAD_BOTTOM = 4;
	const PAD_RIGHT = 24;

	let width = $state(0);
	let hoverIndex = $state<number | null>(null);
	let tooltipWidth = $state(0);

	const plotted = $derived.by(() => {
		const last = points.at(-1);
		if (!last) return [];
		const end = Temporal.PlainDate.from(last.date);
		const start = end.subtract({ days: days - 1 });
		return points
			.map((point) => {
				const date = Temporal.PlainDate.from(point.date);
				return { ...point, date, day: start.until(date).days };
			})
			.filter((point) => point.day >= 0);
	});

	const plotWidth = $derived(Math.max(width - PAD_RIGHT, 0));
	const xFor = (day: number) => (days <= 1 ? plotWidth : (day / (days - 1)) * plotWidth);
	const yFor = (value: number) => PAD_TOP + (1 - value / max) * (height - PAD_TOP - PAD_BOTTOM);

	// Consecutive days form a segment; a missing day breaks the line.
	const segments = $derived.by(() => {
		const result: (typeof plotted)[] = [];
		for (const point of plotted) {
			const segment = result.at(-1);
			const previous = segment?.at(-1);
			if (segment && previous && point.day - previous.day === 1) segment.push(point);
			else result.push([point]);
		}
		return result;
	});

	// Paths per multi-day segment, keyed by its first day.
	const segmentPaths = $derived(
		segments.flatMap((segment) => {
			const first = segment.at(0);
			const last = segment.at(-1);
			if (!first || !last || segment.length < 2) return [];
			const line = segment.map((p) => `L${xFor(p.day)},${yFor(p.value)}`).join('');
			const secondary = segment.some((p) => p.secondary === undefined)
				? undefined
				: `M${segment.map((p) => `${xFor(p.day)},${yFor(p.secondary ?? 0)}`).join('L')}`;
			return [
				{
					day: first.day,
					line: `M${line.slice(1)}`,
					secondary,
					area: `M${xFor(first.day)},${yFor(0)}${line}L${xFor(last.day)},${yFor(0)}Z`
				}
			];
		})
	);

	// Single-day segments have no line, so they get a dot.
	const isolatedPoints = $derived(segments.flatMap((segment) => (segment.length === 1 ? segment : [])));
	const latest = $derived(plotted.at(-1));
	const hovered = $derived(hoverIndex === null ? undefined : plotted.at(hoverIndex));
	const summaryLabel = $derived(label(plotted.at(0)?.value ?? 0, latest?.value ?? 0));

	function formatDay(date: Temporal.PlainDate) {
		return formatDate(plainDateToInstantString(date), { dateStyle: 'month-day' });
	}

	function handlePointerMove(event: PointerEvent) {
		if (plotted.length === 0 || plotWidth === 0) return;
		const rect = (event.currentTarget as SVGRectElement).getBoundingClientRect();
		const day = ((event.clientX - rect.left) / plotWidth) * (days - 1);
		let nearest = 0;
		let nearestDistance = Infinity;
		plotted.forEach((point, i) => {
			const distance = Math.abs(point.day - day);
			if (distance < nearestDistance) {
				nearest = i;
				nearestDistance = distance;
			}
		});
		hoverIndex = nearest;
	}
</script>

<div class="relative h-(--chart-height) w-full" bind:clientWidth={width} style="--chart-height: {height}px;">
	{#if width > 0}
		<svg {width} {height} role="img" aria-label={summaryLabel} class="overflow-visible">
			{#each ticks as band (band)}
				<line
					x1="0"
					x2={plotWidth}
					y1={yFor(band)}
					y2={yFor(band)}
					stroke="currentColor"
					stroke-width="1"
					class="text-border/60"
				/>
				<text x={plotWidth + 6} y={yFor(band)} dy="0.32em" class="fill-muted-foreground text-3xs tabular-nums">
					{band}
				</text>
			{/each}
			<line
				x1="0"
				x2={plotWidth}
				y1={yFor(0)}
				y2={yFor(0)}
				stroke="currentColor"
				stroke-width="1"
				class="text-border"
			/>

			{#each segmentPaths as path (path.day)}
				<path d={path.area} fill="currentColor" class="text-primary/10" />
				<path
					d={path.line}
					fill="none"
					stroke="currentColor"
					stroke-width="2"
					stroke-linecap="round"
					stroke-linejoin="round"
					class="text-primary"
				/>
				{#if path.secondary}
					<path
						d={path.secondary}
						fill="none"
						stroke="currentColor"
						stroke-width="2"
						stroke-linecap="round"
						stroke-linejoin="round"
						class="text-destructive"
					/>
				{/if}
			{/each}
			{#each isolatedPoints as point (point.day)}
				<circle cx={xFor(point.day)} cy={yFor(point.value)} r="2.5" class="fill-primary" />
			{/each}

			{#if hovered}
				<line
					x1={xFor(hovered.day)}
					x2={xFor(hovered.day)}
					y1={PAD_TOP}
					y2={yFor(0)}
					stroke="currentColor"
					stroke-width="1"
					class="text-muted-foreground/50"
				/>
				{#if hovered.secondary !== undefined}
					<circle
						cx={xFor(hovered.day)}
						cy={yFor(hovered.secondary)}
						r="4"
						class="fill-destructive stroke-background"
						stroke-width="2"
					/>
				{/if}
				<circle
					cx={xFor(hovered.day)}
					cy={yFor(hovered.value)}
					r="4"
					class="fill-primary stroke-background"
					stroke-width="2"
				/>
			{:else if latest}
				<circle
					cx={xFor(latest.day)}
					cy={yFor(latest.value)}
					r="4"
					class="fill-primary stroke-background"
					stroke-width="2"
				/>
			{/if}

			<rect
				x="0"
				y="0"
				width={plotWidth}
				{height}
				fill="transparent"
				role="presentation"
				onpointermove={handlePointerMove}
				onpointerleave={() => (hoverIndex = null)}
			/>
		</svg>

		{#if hovered}
			<div
				class="pointer-events-none absolute -top-2 left-(--tooltip-x) -translate-x-1/2 -translate-y-full rounded-md border border-border/60 bg-popover px-2 py-1 text-xs whitespace-nowrap shadow-sm"
				bind:offsetWidth={tooltipWidth}
				style="--tooltip-x: {Math.min(Math.max(xFor(hovered.day), tooltipWidth / 2), width - tooltipWidth / 2)}px;"
			>
				{#if hovered.tooltip}
					{hovered.tooltip}
				{:else}
					<span class="text-muted-foreground">{formatDay(hovered.date)}</span>
					<span class="ml-1.5 font-semibold tabular-nums">{hovered.value}</span>
				{/if}
			</div>
		{/if}
	{/if}
	<!-- Per-day text for screen readers; the tooltip is pointer-only. -->
	{#if plotted.some((point) => point.tooltip)}
		<ul class="sr-only">
			{#each plotted as point (point.day)}
				{#if point.tooltip}
					<li>{point.tooltip}</li>
				{/if}
			{/each}
		</ul>
	{/if}
</div>
