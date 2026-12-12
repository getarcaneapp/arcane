<script lang="ts">
	import MetricRing, {
		formatRingPercent,
		getUsageTone,
		usagePercent,
		type MetricRingTone,
		type MetricRingVariant
	} from '#lib/components/metric-ring.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { bytes } from '#lib/utils/formatting.js';

	interface Props {
		percent?: number;
		used?: number;
		total?: number;
		variant?: MetricRingVariant;
		size?: number;
		tone?: MetricRingTone;
		/** Extra hover lines below the totals, such as each disk behind a combined total. */
		details?: string[];
	}

	let { percent, used, total, variant = 'memory', size = 44, tone, details = [] }: Props = $props();

	const byteUsage = $derived(used !== undefined && (variant === 'memory' || variant === 'disk') ? used : undefined);
	const resolvedPercent = $derived.by(() => {
		if (byteUsage === undefined) return percent;
		if (!total) return undefined;
		return usagePercent(byteUsage, total);
	});
	const resolvedTone = $derived(tone ?? getUsageTone(resolvedPercent ?? 0));
	const usedText = $derived(byteUsage !== undefined ? (bytes.format(byteUsage, { decimalPlaces: 1 }) ?? '') : '');
	const totalText = $derived(byteUsage !== undefined && total ? (bytes.format(total, { decimalPlaces: 1 }) ?? '') : '');
	// Every ring reads as a percentage; the amounts behind it show on hover.
	const title = $derived.by(() => {
		const lines: string[] = [];
		if (byteUsage !== undefined) {
			lines.push(
				total
					? `${m.usage_of_total({ used: usedText, total: totalText })} (${formatRingPercent(resolvedPercent ?? 0)})`
					: usedText
			);
		}
		lines.push(...details);
		return lines.length > 0 ? lines.join('\n') : undefined;
	});
	const label = $derived.by(() => {
		const [amountText = '', unit = ''] = usedText.split(' ');
		const amount = Number.parseFloat(amountText);
		return { amount: amount >= 100 ? Math.round(amount).toString() : amountText, unit };
	});
</script>

<MetricRing percent={resolvedPercent} {variant} tone={resolvedTone} {size} stroke={3} {title}>
	{#if resolvedPercent !== undefined}
		<span class="text-xs font-medium text-foreground tabular-nums">{formatRingPercent(resolvedPercent)}</span>
	{:else}
		<!-- Without a total there is no percentage, so the amount stays inside the ring. -->
		<span class="flex flex-col items-center gap-px leading-none">
			<span class="text-2xs font-medium text-foreground tabular-nums">{label.amount}</span>
			<span class="text-3xs text-muted-foreground tabular-nums">{label.unit}</span>
		</span>
	{/if}
</MetricRing>
