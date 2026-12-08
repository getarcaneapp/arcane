<script lang="ts">
	import MetricRing, { formatRingPercent, type MetricRingTone } from '#lib/components/metric-ring.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { bytes } from '#lib/utils/formatting.js';

	interface Props {
		used: number;
		total?: number;
		variant?: 'memory' | 'disk';
		size?: number;
		tone?: MetricRingTone;
		/** Extra hover lines below the totals, such as each disk behind a combined total. */
		details?: string[];
	}

	let { used, total, variant = 'memory', size = 44, tone = 'default', details = [] }: Props = $props();

	const percent = $derived(!total ? undefined : (used / total) * 100);
	const usedText = $derived(bytes.format(used, { decimalPlaces: 1 }) ?? '');
	const totalText = $derived(total ? (bytes.format(total, { decimalPlaces: 1 }) ?? '') : '');
	// Every ring reads as a percentage; the amounts behind it show on hover.
	const title = $derived(
		[
			total ? `${m.usage_of_total({ used: usedText, total: totalText })} (${formatRingPercent(percent ?? 0)})` : usedText,
			...details
		].join('\n')
	);
	const label = $derived.by(() => {
		const [amountText = '', unit = ''] = usedText.split(' ');
		const amount = Number.parseFloat(amountText);
		return { amount: amount >= 100 ? Math.round(amount).toString() : amountText, unit };
	});
</script>

<MetricRing {percent} {variant} {tone} {size} stroke={3} {title}>
	{#if percent !== undefined}
		<span class="text-xs font-medium text-foreground tabular-nums">{formatRingPercent(percent)}</span>
	{:else}
		<!-- Without a total there is no percentage, so the amount stays inside the ring. -->
		<span class="flex flex-col items-center gap-px leading-none">
			<span class="text-2xs font-medium text-foreground tabular-nums">{label.amount}</span>
			<span class="text-3xs text-muted-foreground tabular-nums">{label.unit}</span>
		</span>
	{/if}
</MetricRing>
