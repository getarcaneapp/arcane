<script lang="ts">
	import { CopyButton } from '@getarcaneapp/ui/copy-button';
	import { cn } from '@getarcaneapp/ui/utils';
	import type { Snippet } from 'svelte';

	import { ExpandIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		text,
		raw = $bindable(),
		expanded,
		ontoggle,
		heading,
		class: className
	}: {
		text: string;
		raw: boolean;
		expanded?: boolean;
		ontoggle?: () => void;
		heading: Snippet;
		class?: string;
	} = $props();
</script>

<div class={cn('flex items-center gap-2 px-4 py-2 text-sm', className)}>
	<div class="mr-auto min-w-0">{@render heading()}</div>
	<div class="flex shrink-0 items-center gap-2">
		{#if text}
			<button
				type="button"
				class="rounded-md px-2 py-1 text-xs text-muted-foreground hover:bg-muted aria-pressed:bg-primary/15 aria-pressed:text-primary"
				aria-pressed={raw}
				onclick={() => (raw = !raw)}
			>
				{m.common_raw()}
			</button>
			<CopyButton {text} tabindex={0} class="size-7" />
		{/if}
		{#if ontoggle}
			<button
				type="button"
				class="rounded-md p-1.5 text-xs text-muted-foreground hover:bg-muted"
				aria-label={expanded ? m.show_agent_list() : m.expand_logs()}
				onclick={ontoggle}
			>
				{#if expanded}{m.workspace_restore()}{:else}<ExpandIcon class="size-4" />{/if}
			</button>
		{/if}
	</div>
</div>
