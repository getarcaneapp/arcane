<script lang="ts">
	import { cn } from '@getarcaneapp/ui/utils';
	import type { Snippet } from 'svelte';

	interface Props {
		title?: string;
		description?: string;
		variant?: 'list' | 'plain';
		id?: string;
		actions?: Snippet;
		class?: string;
		children: Snippet;
	}

	let { title, description, variant = 'list', id, actions, class: className, children }: Props = $props();
</script>

<section {id} class={cn('flex flex-col gap-3', className)}>
	{#if title || actions}
		<div
			data-section-title={!description && !actions ? '' : undefined}
			class="flex flex-wrap items-start justify-between gap-x-6 gap-y-2"
		>
			<div class="min-w-0">
				{#if title}
					<h2 data-section-title class="text-base font-semibold">{title}</h2>
				{/if}
				{#if description}
					<p class="text-xs-plus leading-5 text-muted-foreground">{description}</p>
				{/if}
			</div>
			{#if actions}
				<div class="flex max-w-full items-center gap-2">{@render actions()}</div>
			{/if}
		</div>
	{/if}
	{#if variant === 'list'}
		<div class="divide-y divide-border/50 overflow-hidden rounded-xl border border-border/70 bg-card/10">
			{@render children()}
		</div>
	{:else}
		{@render children()}
	{/if}
</section>
