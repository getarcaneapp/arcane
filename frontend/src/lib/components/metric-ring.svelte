<script module lang="ts">
	import { m } from '#lib/paraglide/messages.js';

	export type MetricRingVariant = 'cpu' | 'memory' | 'disk' | 'backup' | 'temperature';
	export type MetricRingTone = 'default' | 'warning' | 'destructive';

	const variantClass: Record<MetricRingVariant, string> = {
		cpu: 'text-metric-cpu',
		memory: 'text-metric-memory',
		disk: 'text-metric-disk',
		backup: 'text-metric-backup',
		temperature: 'text-success'
	};

	const toneClass: Record<Exclude<MetricRingTone, 'default'>, string> = {
		warning: 'text-warning',
		destructive: 'text-destructive'
	};

	export function metricColorClass(variant: MetricRingVariant, tone: MetricRingTone): string {
		return tone === 'default' ? variantClass[variant] : toneClass[tone];
	}

	export function getUsageTone(percent: number): MetricRingTone {
		if (percent > 80) return 'destructive';
		if (percent > 60) return 'warning';
		return 'default';
	}

	export function getTemperatureTone(celsius: number): MetricRingTone {
		if (celsius >= 80) return 'destructive';
		if (celsius >= 65) return 'warning';
		return 'default';
	}

	export function temperaturePercent(celsius: number): number {
		return Math.max(0, Math.min(100, celsius));
	}

	export function formatTemperature(celsius: number): string {
		return m.temperature_celsius({ value: Math.round(celsius) });
	}

	export function usagePercent(used: number, total: number): number {
		return total > 0 ? (used / total) * 100 : 0;
	}

	/** Ring label: one decimal below 10% so small values do not read as 0%. */
	export function formatRingPercent(percent: number): string {
		const tenths = Math.round(percent * 10) / 10;
		return tenths < 10 ? `${tenths.toFixed(1)}%` : `${Math.round(percent)}%`;
	}
</script>

<script lang="ts">
	import type { Snippet } from 'svelte';

	interface Props {
		percent?: number;
		variant: MetricRingVariant;
		tone?: MetricRingTone;
		size?: number;
		stroke?: number;
		/** Shown on hover, e.g. the absolute amount behind the percentage. */
		title?: string;
		children?: Snippet;
	}

	let { percent, variant, tone = 'default', size = 26, stroke = 3.5, title, children }: Props = $props();

	const clampedPercent = $derived(percent === undefined ? 0 : Math.max(0, Math.min(100, percent)));
	const radius = $derived((size - stroke) / 2);
	const circumference = $derived(2 * Math.PI * radius);
	const dashOffset = $derived(circumference * (1 - clampedPercent / 100));
</script>

<span
	class="relative inline-flex size-(--ring-size) shrink-0 items-center justify-center"
	style:--ring-size="{size}px"
	{title}
>
	<svg width={size} height={size} viewBox="0 0 {size} {size}" class="absolute inset-0 -rotate-90" aria-hidden="true">
		<circle
			cx={size / 2}
			cy={size / 2}
			r={radius}
			fill="none"
			stroke="currentColor"
			stroke-width={stroke}
			class="text-border"
		/>
		{#if clampedPercent > 0}
			<circle
				cx={size / 2}
				cy={size / 2}
				r={radius}
				fill="none"
				stroke="currentColor"
				stroke-width={stroke}
				stroke-linecap={clampedPercent >= 3 ? 'round' : 'butt'}
				stroke-dasharray={circumference}
				stroke-dashoffset={dashOffset}
				class={['transition-stroke-dashoffset duration-300 ease-out', metricColorClass(variant, tone)]}
			/>
		{/if}
	</svg>
	{#if children}
		<span class="relative flex items-center leading-none">{@render children()}</span>
	{/if}
</span>
