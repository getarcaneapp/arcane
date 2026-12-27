<script lang="ts" module>
	import type { IconType } from '#lib/icons/index.js';

	export interface DetailMetaItem {
		icon?: IconType;
		label?: string;
		value: string;
		mono?: boolean;
		href?: string;
	}
</script>

<script lang="ts">
	import { cn } from '@getarcaneapp/ui/utils';
	import type { Snippet } from 'svelte';

	interface Props {
		items?: DetailMetaItem[];
		class?: string;
		children?: Snippet;
	}

	let { items = [], class: className, children }: Props = $props();
</script>

<div class={cn('flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg bg-muted/40 px-4 py-3', className)}>
	{#each items as item (item)}
		<div class="flex items-center gap-1.5 text-sm text-muted-foreground">
			{#if item.icon}
				<item.icon class="size-4 shrink-0" />
			{/if}
			{#if item.label}
				<span class="text-xs font-medium text-muted-foreground">{item.label}</span>
			{/if}
			{#if item.href}
				<a
					href={item.href}
					class={cn('hover:text-foreground hover:underline', item.mono && 'font-mono break-all')}
					title={item.value}
				>
					{item.value}
				</a>
			{:else}
				<span class={cn(item.mono && 'font-mono break-all select-all')}>{item.value}</span>
			{/if}
		</div>
	{/each}
	{@render children?.()}
</div>
