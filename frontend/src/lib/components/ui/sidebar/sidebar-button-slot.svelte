<script lang="ts">
	import type { Snippet } from 'svelte';

	let {
		ref = $bindable(null),
		props,
		child,
		children
	}: {
		ref?: HTMLButtonElement | null;
		props: Record<string, unknown>;
		child?: Snippet<[{ props: Record<string, unknown> }]>;
		children?: Snippet;
	} = $props();
</script>

{#if child}
	{@render child({ props })}
{:else}
	<button bind:this={ref} {...props}>
		{@render children?.()}
	</button>
{/if}
