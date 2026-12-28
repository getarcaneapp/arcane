<script lang="ts">
	import type { ActivityMessage } from '@getarcaneapp/types';
	import { cn } from '@getarcaneapp/ui/utils';

	import PinnedScrollRegion from '#lib/components/pinned-scroll-region.svelte';
	import { ansiToHtml } from '#lib/utils/formatting.js';

	let {
		messages,
		class: className
	}: {
		messages: ActivityMessage[];
		class?: string;
	} = $props();

	function lineClass(level: ActivityMessage['level']): string {
		switch (level) {
			case 'error':
				return 'text-destructive';
			case 'warning':
				return 'text-warning';
			default:
				return 'text-foreground';
		}
	}
</script>

<PinnedScrollRegion itemCount={messages.length} class={cn('max-h-80 min-h-40 overflow-auto px-4 py-3', className)}>
	{#each messages as message (message.id)}
		<div class={cn('wrap-break-word whitespace-pre-wrap', lineClass(message.level))}>
			<!-- eslint-disable-next-line svelte/no-at-html-tags -- ansiToHtml escapes markup before adding color spans -->
			{@html ansiToHtml(message.message)}
		</div>
	{/each}
</PinnedScrollRegion>
