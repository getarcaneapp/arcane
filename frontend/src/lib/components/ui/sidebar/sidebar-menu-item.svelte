<script lang="ts">
	import { cn, type WithElementRef } from '@getarcaneapp/ui/utils';
	import type { HTMLAttributes } from 'svelte/elements';

	let {
		ref = $bindable(null),
		class: className,
		children,
		...restProps
	}: WithElementRef<HTMLAttributes<HTMLLIElement>, HTMLLIElement> = $props();
</script>

<li
	bind:this={ref}
	data-slot="sidebar-menu-item"
	data-sidebar="menu-item"
	class={cn('group/menu-item relative flex min-w-0 *:min-w-0 *:flex-1', className)}
	{...restProps}
>
	{@render children?.()}
</li>
