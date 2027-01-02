<script lang="ts">
	import { cn } from '@getarcaneapp/ui/utils';
	import type { Snippet } from 'svelte';

	import type { ParsedUpgradeLogLine } from './upgrade-job';

	let {
		entry,
		raw,
		live = false,
		source
	}: {
		entry: ParsedUpgradeLogLine;
		raw: boolean;
		live?: boolean;
		source?: Snippet;
	} = $props();
</script>

{#snippet original()}
	<span class="min-w-0 whitespace-pre-wrap">
		{#each entry.tokens as token (token)}<span class={token.class}>{token.content}</span>{/each}
	</span>
{/snippet}

{#snippet lead()}
	{@render source?.()}
	{#if !raw && entry.summary?.time}
		<span class={cn('shrink-0 text-muted-foreground tabular-nums', source && 'max-sm:hidden')}>
			{entry.summary.time}
		</span>
	{/if}
{/snippet}

<div
	class={cn(
		'rounded-md px-2 py-1',
		live && 'bg-primary/10',
		entry.level === 'error' && 'bg-destructive/10',
		entry.level === 'warn' && 'bg-warning/10'
	)}
>
	{#if !raw && entry.summary}
		<details>
			<summary class="flex cursor-pointer items-baseline gap-3 rounded-sm hover:bg-muted/50 sm:gap-4">
				{@render lead()}
				<span class={cn('min-w-0', entry.summary.class)}>
					<span class={live ? 'shimmer font-medium shimmer-color-primary' : undefined}>
						{entry.summary.message}
					</span>{#if entry.summary.context}
						<span class={entry.level === 'info' ? 'text-(--syntax-string)' : ''}>
							{` ${entry.summary.context}`}
						</span>
					{/if}
				</span>
			</summary>
			<div class="my-2 border-l-2 border-primary/40 pl-3 text-xs">{@render original()}</div>
		</details>
	{:else}
		<div class="flex items-baseline gap-3 sm:gap-4">
			{@render lead()}
			{#if live && !raw}
				<span class="min-w-0 shimmer font-medium shimmer-color-primary">{@render original()}</span>
			{:else}
				{@render original()}
			{/if}
		</div>
	{/if}
</div>
