<script lang="ts">
	import { Tabs as TabsPrimitive } from 'bits-ui';

	import { cn } from '#lib/utils.js';

	let { ref = $bindable(null), class: className, children, ...restProps }: TabsPrimitive.ContentProps = $props();

	let opened = false;
	const isOpened = (hidden: unknown) => (opened ||= !hidden);
</script>

<TabsPrimitive.Content
	bind:ref
	class={cn(
		'h-full min-h-0 ring-offset-background focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:outline-none',
		className
	)}
	{...restProps}
>
	{#snippet child({ props })}
		<div {...props}>
			{#if isOpened(props['hidden'])}{@render children?.()}{/if}
		</div>
	{/snippet}
</TabsPrimitive.Content>
