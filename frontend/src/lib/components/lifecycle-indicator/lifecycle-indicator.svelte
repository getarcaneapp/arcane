<script lang="ts">
	import * as ArcaneTooltip from '@getarcaneapp/ui/arcane-tooltip';
	import { cn } from '@getarcaneapp/ui/utils';

	import { CodeIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		scriptPath,
		class: className = ''
	}: {
		scriptPath: string | null | undefined;
		class?: string;
	} = $props();

	const trimmedPath = $derived(typeof scriptPath === 'string' ? scriptPath.trim() : '');
	const tooltipText = $derived(trimmedPath ? m.lifecycle_indicator_tooltip({ path: trimmedPath }) : '');
</script>

{#if trimmedPath}
	<ArcaneTooltip.Root>
		<ArcaneTooltip.Trigger>
			<span class={cn('inline-flex items-center text-muted-foreground', className)} aria-label={tooltipText}>
				<CodeIcon class="size-3.5" />
			</span>
		</ArcaneTooltip.Trigger>
		<ArcaneTooltip.Content>{tooltipText}</ArcaneTooltip.Content>
	</ArcaneTooltip.Root>
{/if}
