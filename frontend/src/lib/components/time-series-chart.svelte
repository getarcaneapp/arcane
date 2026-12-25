<script lang="ts" module>
	export interface TimeSeries {
		key: string;
		label: string;
		/** Text color utility; the series strokes and fills with currentColor. */
		colorClass: string;
		/** One value per timestamp; null leaves a gap. */
		values: (number | null)[];
	}
</script>

<script lang="ts">
	interface Props {
		/** Epoch milliseconds, ascending. */
		timestamps: number[];
		series: TimeSeries[];
		/** Visible window in epoch milliseconds. */
		from: number;
		to: number;
		/** Consecutive points further apart than this are not joined. */
		gapMs: number;
		label: string;
		formatValue: (value: number) => string;
		formatAxisTime: (ms: number) => string;
		formatTooltipTime: (ms: number) => string;
		/** Fixed top of the y axis, such as 100 for percentages; otherwise it follows the data. */
		max?: number;
		/** Round the y axis to powers of 1024 so byte labels land on whole KB, MB and GB. */
		bytes?: boolean;
		area?: boolean;
		height?: number;
	}

	let {
		timestamps,
		series,
		from,
		to,
		gapMs,
		label,
		formatValue,
		formatAxisTime,
		formatTooltipTime,
		max,
		bytes = false,
		area = true,
		height = 160
	}: Props = $props();

	const PAD_TOP = 8;
	const PAD_BOTTOM = 20;
	const PAD_LEFT = 64;
	const PAD_RIGHT = 8;
	// Roughly one time label per this many pixels, so labels never collide on narrow screens.
	const X_TICK_SPACING = 96;

	let width = $state(0);
	let hoverIndex = $state<number | null>(null);
	let tooltipWidth = $state(0);

	const plotWidth = $derived(Math.max(width - PAD_LEFT - PAD_RIGHT, 0));
	const plotBottom = $derived(height - PAD_BOTTOM);

	// Round the data maximum up to 1, 2, 2.5 or 5 times a power of ten so tick labels stay readable.
	const yMax = $derived.by(() => {
		if (max !== undefined) return max;
		const peak = Math.max(0, ...series.flatMap((s) => s.values.filter((v): v is number => v !== null)));
		if (peak <= 0) return 1;
		const unit = bytes ? 1024 ** Math.max(Math.floor(Math.log(peak) / Math.log(1024)), 0) : 1;
		const magnitude = 10 ** Math.floor(Math.log10(peak / unit));
		const step = [1, 2, 2.5, 5, 10].find((candidate) => candidate * magnitude * unit >= peak) ?? 10;
		// 1000 of a byte unit reads better as one of the next unit (1000 B/s -> 1 KB/s).
		if (bytes && step * magnitude >= 1000) return 1024 * unit;
		return step * magnitude * unit;
	});
	const yTicks = $derived([0, yMax / 2, yMax]);
	const xTickCount = $derived(Math.min(Math.max(Math.floor(plotWidth / X_TICK_SPACING) + 1, 2), 7));
	// Ticks are keyed by time, so an empty window gets one tick rather than repeats.
	const xTicks = $derived(
		to > from ? Array.from({ length: xTickCount }, (_, i) => from + ((to - from) * i) / (xTickCount - 1)) : [from]
	);

	const xFor = (ms: number) => PAD_LEFT + (to <= from ? plotWidth : ((ms - from) / (to - from)) * plotWidth);
	const yFor = (value: number) => PAD_TOP + (1 - Math.min(value, yMax) / yMax) * (plotBottom - PAD_TOP);

	// Each series splits into runs of consecutive non-null values; a missing value or a time gap starts a new run.
	const paths = $derived(
		series.map((s) => {
			const runs: { ms: number; x: number; y: number }[][] = [];
			let previous: number | undefined;
			s.values.forEach((value, i) => {
				const ms = timestamps[i];
				if (value === null || ms === undefined) {
					previous = undefined;
					return;
				}
				const point = { ms, x: xFor(ms), y: yFor(value) };
				const run = runs.at(-1);
				if (run && previous !== undefined && ms - previous <= gapMs) run.push(point);
				else runs.push([point]);
				previous = ms;
			});
			// A run is keyed by the time it starts, which no other run in the series shares.
			const lineRuns = runs.filter((run) => run.length > 1);
			return {
				...s,
				lines: lineRuns.map((run) => ({ key: run[0]?.ms ?? 0, d: `M${run.map((p) => `${p.x},${p.y}`).join('L')}` })),
				areas: lineRuns.map((run) => ({
					key: run[0]?.ms ?? 0,
					d: `M${run[0]?.x},${plotBottom}L${run.map((p) => `${p.x},${p.y}`).join('L')}L${run.at(-1)?.x},${plotBottom}Z`
				})),
				dots: runs.filter((run) => run.length === 1).flat()
			};
		})
	);

	const hoveredTime = $derived(hoverIndex === null ? undefined : timestamps[hoverIndex]);
	const hasData = $derived(series.some((s) => s.values.some((v) => v !== null)));

	function xTickAnchor(index: number) {
		if (index === 0) return 'start';
		if (index === xTickCount - 1) return 'end';
		return 'middle';
	}

	function handlePointerMove(event: PointerEvent) {
		if (timestamps.length === 0 || plotWidth === 0) return;
		const rect = (event.currentTarget as SVGRectElement).getBoundingClientRect();
		const ms = from + ((event.clientX - rect.left) / plotWidth) * (to - from);
		let nearest = 0;
		let nearestDistance = Infinity;
		timestamps.forEach((t, i) => {
			const distance = Math.abs(t - ms);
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
		<svg {width} {height} role="img" aria-label={label} class="overflow-visible">
			{#each yTicks as tick (tick)}
				<line
					x1={PAD_LEFT}
					x2={PAD_LEFT + plotWidth}
					y1={yFor(tick)}
					y2={yFor(tick)}
					stroke="currentColor"
					stroke-width="1"
					stroke-dasharray={tick === 0 ? undefined : '3 3'}
					class={tick === 0 ? 'text-border' : 'text-border/60'}
				/>
				<text
					x={PAD_LEFT - 6}
					y={yFor(tick)}
					dy="0.32em"
					text-anchor="end"
					class="fill-muted-foreground text-3xs tabular-nums"
				>
					{formatValue(tick)}
				</text>
			{/each}
			{#each xTicks as tick, i (tick)}
				<text
					x={xFor(tick)}
					y={height - 4}
					text-anchor={xTickAnchor(i)}
					class="fill-muted-foreground text-3xs tabular-nums"
				>
					{formatAxisTime(tick)}
				</text>
			{/each}

			{#each paths as path (path.key)}
				<g class={path.colorClass}>
					{#if area}
						{#each path.areas as fill (fill.key)}
							<path d={fill.d} fill="currentColor" fill-opacity="0.12" />
						{/each}
					{/if}
					{#each path.lines as line (line.key)}
						<path
							d={line.d}
							fill="none"
							stroke="currentColor"
							stroke-width="1.75"
							stroke-linecap="round"
							stroke-linejoin="round"
						/>
					{/each}
					{#each path.dots as dot (dot.ms)}
						<circle cx={dot.x} cy={dot.y} r="2" fill="currentColor" />
					{/each}
				</g>
			{/each}

			{#if hoverIndex !== null && hoveredTime !== undefined}
				<line
					x1={xFor(hoveredTime)}
					x2={xFor(hoveredTime)}
					y1={PAD_TOP}
					y2={plotBottom}
					stroke="currentColor"
					stroke-width="1"
					class="text-muted-foreground/50"
				/>
				{#each series as s (s.key)}
					{const value = $derived(s.values[hoverIndex])}
					{#if value !== null && value !== undefined}
						<circle
							cx={xFor(hoveredTime)}
							cy={yFor(value)}
							r="3.5"
							fill="currentColor"
							class="{s.colorClass} stroke-background"
							stroke-width="2"
						/>
					{/if}
				{/each}
			{/if}

			<rect
				x={PAD_LEFT}
				y="0"
				width={plotWidth}
				height={plotBottom}
				fill="transparent"
				role="presentation"
				onpointermove={handlePointerMove}
				onpointerleave={() => (hoverIndex = null)}
			/>
		</svg>

		{#if hoverIndex !== null && hoveredTime !== undefined}
			<div
				class="pointer-events-none absolute top-0 left-(--tooltip-x) z-10 -translate-x-1/2 -translate-y-full rounded-md border border-border/60 bg-popover px-2 py-1 text-xs whitespace-nowrap shadow-sm"
				bind:offsetWidth={tooltipWidth}
				style="--tooltip-x: {Math.min(Math.max(xFor(hoveredTime), tooltipWidth / 2), width - tooltipWidth / 2)}px;"
			>
				<div class="text-muted-foreground">{formatTooltipTime(hoveredTime)}</div>
				{#each series as s (s.key)}
					{const value = $derived(s.values[hoverIndex])}
					<div class="flex items-center gap-1.5">
						<span class="size-2 rounded-full bg-current {s.colorClass}"></span>
						{#if series.length > 1}<span class="text-muted-foreground">{s.label}</span>{/if}
						<span class="ml-auto font-semibold tabular-nums">
							{value === null || value === undefined ? '—' : formatValue(value)}
						</span>
					</div>
				{/each}
			</div>
		{/if}
	{/if}
	{#if hasData}
		<!-- The tooltip is pointer-only; the latest values are announced instead. -->
		<ul class="sr-only">
			{#each series as s (s.key)}
				{const latest = $derived(s.values.findLast((v) => v !== null))}
				{#if latest !== undefined && latest !== null}
					<li>{s.label}: {formatValue(latest)}</li>
				{/if}
			{/each}
		</ul>
	{/if}
</div>

{#if series.length > 1}
	<div class="mt-2 flex flex-wrap items-center justify-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
		{#each series as s (s.key)}
			<span class="inline-flex items-center gap-1.5">
				<span class="size-2 rounded-full bg-current {s.colorClass}"></span>
				{s.label}
			</span>
		{/each}
	</div>
{/if}
