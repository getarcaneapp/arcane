<script lang="ts">
	import * as ArcaneTooltip from '@getarcaneapp/ui/arcane-tooltip';

	import { formatDateTime, formatRelativeTime, parseInstant } from '#lib/utils/formatting.js';

	let { value }: { value: unknown } = $props();

	const instant = $derived.by(() => {
		if (!value) return null;
		if (typeof value !== 'number') return parseInstant(String(value));
		return value > 0 ? Temporal.Instant.fromEpochMilliseconds(Math.trunc(value * 1000)) : null;
	});
</script>

{#if instant}
	<ArcaneTooltip.Root>
		<!-- The child snippet renders a plain span: the default trigger wrapper is
		     interactive and would swallow the table's row-expand click. -->
		<ArcaneTooltip.Trigger>
			{#snippet child({ props })}
				<span {...props} class="text-sm whitespace-nowrap">{formatRelativeTime(instant)}</span>
			{/snippet}
		</ArcaneTooltip.Trigger>
		<ArcaneTooltip.Content>{formatDateTime(instant, { includeSeconds: true })}</ArcaneTooltip.Content>
	</ArcaneTooltip.Root>
{:else}
	<span class="text-sm text-muted-foreground">—</span>
{/if}
