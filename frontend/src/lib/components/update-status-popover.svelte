<script lang="ts">
	import * as ArcaneTooltip from '@getarcaneapp/ui/arcane-tooltip';
	import { IsMobile } from '@getarcaneapp/ui/hooks/is-mobile';
	import { cn } from '@getarcaneapp/ui/utils';
	import type { Snippet } from 'svelte';

	type TooltipSide = 'top' | 'right' | 'bottom' | 'left';

	interface Props {
		label: string;
		open?: boolean;
		interactive?: boolean;
		directTrigger?: boolean;
		side?: TooltipSide;
		contentWidth?: 'sm' | 'md' | 'lg' | 'xl';
		trigger: Snippet<[{ props: Record<string, unknown> }]>;
		content: Snippet;
	}

	let {
		label,
		open = $bindable(false),
		interactive = false,
		directTrigger = false,
		side = 'right',
		contentWidth = 'lg',
		trigger,
		content
	}: Props = $props();

	// Side placement can't fit beside the trigger on narrow screens; below/above lets it shift into view,
	// and the max height keeps tall panels scrollable instead of clipped.
	const isNarrow = new IsMobile({ honorLayoutMode: false });
</script>

<ArcaneTooltip.Root bind:open {interactive}>
	{#if directTrigger}
		<ArcaneTooltip.Trigger>
			{#snippet child({ props })}
				{@render trigger({ props: { ...props, 'aria-label': label } })}
			{/snippet}
		</ArcaneTooltip.Trigger>
	{:else}
		<ArcaneTooltip.Trigger aria-label={label} class="touch-hit relative">
			{@render trigger({ props: {} })}
		</ArcaneTooltip.Trigger>
	{/if}
	<ArcaneTooltip.Content
		side={isNarrow.current ? 'bottom' : side}
		variant="panel"
		class={cn(
			'max-h-(--bits-floating-available-height) overflow-y-auto',
			contentWidth === 'sm' && 'max-w-55',
			contentWidth === 'md' && 'max-w-60',
			contentWidth === 'lg' && 'max-w-70',
			contentWidth === 'xl' && 'max-w-80'
		)}
		data-open={open ? 'true' : 'false'}
	>
		{@render content()}
	</ArcaneTooltip.Content>
</ArcaneTooltip.Root>
