<script lang="ts" module>
	const insetFocusRing = '**:data-[slot=arcane-button]:ring-inset **:data-[slot=arcane-button]:ring-offset-0!';

	const pinnedStyles = {
		floating:
			'top-1/2 right-2 -translate-y-1/2 items-center gap-0.5 rounded-xl border border-border/60 bg-popover py-1.5 pr-3.5 pl-2.5 shadow-sm',
		compact: `top-1/2 right-2 -translate-y-1/2 items-center rounded-md border border-border bg-popover shadow-sm *:gap-0 ${insetFocusRing}`,
		plain:
			'isolate inset-y-0 right-0 items-center rounded-inherit pr-2.5 pl-12 ' +
			'before:absolute before:inset-0 before:-z-10 before:rounded-inherit before:bg-background before:mask-l-from-60% ' +
			`group-hover/row:before:bg-row-hover-solid group-data-[state=selected]/row:before:bg-row-selected-solid ${insetFocusRing}`,
		edge:
			'inset-y-0 right-0 overflow-hidden rounded-inherit bg-popover *:gap-0 ' +
			'**:data-[slot=arcane-button]:h-auto **:data-[slot=arcane-button]:w-9 **:data-[slot=arcane-button]:self-stretch ' +
			'**:data-[slot=arcane-button]:rounded-none **:data-[slot=arcane-button]:border-y-0 **:data-[slot=arcane-button]:border-r-0 ' +
			`**:data-[slot=arcane-button]:border-l-border **:data-[slot=arcane-button]:last:rounded-r-lg ${insetFocusRing}`
	};
</script>

<script lang="ts">
	import type { HTMLTdAttributes } from 'svelte/elements';

	import { cn, type WithElementRef } from '#lib/utils.js';

	let {
		ref = $bindable(null),
		class: className,
		pinned = false,
		pinnedStyle = 'floating',
		variant = 'default',
		indent = false,
		children,
		...restProps
	}: WithElementRef<HTMLTdAttributes> & {
		pinned?: boolean;
		pinnedStyle?: keyof typeof pinnedStyles;
		variant?: 'default' | 'checkbox' | 'expander' | 'flush';
		indent?: boolean;
	} = $props();
</script>

<td
	bind:this={ref}
	data-slot="table-cell"
	data-pinned={pinned || undefined}
	class={cn(
		'bg-transparent px-4 py-3 align-middle whitespace-nowrap',
		'first:rounded-l-lg first:pl-6 last:rounded-r-lg last:pr-6 [&:has(+[data-pinned]:last-child)]:rounded-r-lg [&:has([role=checkbox])]:pr-0',
		variant === 'checkbox' && 'w-0 pr-4!',
		variant === 'expander' && 'w-8 px-2',
		variant === 'flush' && 'p-0',
		indent && 'pl-10',
		pinned && 'sticky right-0 z-(--arcane-z-sticky) w-0 p-0! whitespace-nowrap',
		className
	)}
	{...restProps}
>
	{#if pinned}
		<div
			class={cn(
				'pointer-events-none absolute flex opacity-0 transition-opacity duration-150 group-hover/row:pointer-events-auto group-hover/row:opacity-100 focus-within:pointer-events-auto focus-within:opacity-100 has-data-[state=open]:pointer-events-auto has-data-[state=open]:opacity-100 pointer-coarse:pointer-events-auto pointer-coarse:opacity-100',
				pinnedStyles[pinnedStyle]
			)}
		>
			{@render children?.()}
		</div>
	{:else}
		{@render children?.()}
	{/if}
</td>
