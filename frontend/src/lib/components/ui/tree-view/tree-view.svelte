<script lang="ts">
	import type { HTMLAttributes } from 'svelte/elements';

	import { cn } from '#lib/utils.js';

	let { children, class: className }: HTMLAttributes<HTMLDivElement> = $props();
</script>

<div class={cn('flex flex-col', className)}>
	{@render children?.()}
</div>
