<script lang="ts">
	import type { ResolvedPathname } from '$app/types';
	import { DropdownMenu as DropdownMenuPrimitive } from 'bits-ui';

	import { cn } from '#lib/utils.js';

	import { getDropdownMenuContext, hasDropdownMenuContext } from './dropdown-menu-context';

	let {
		ref = $bindable(null),
		class: className,
		inset,
		variant = 'default',
		closeOnSelect = true,
		onclick,
		href,
		disabled,
		children,
		...restProps
	}: Omit<DropdownMenuPrimitive.ItemProps, 'child'> & {
		inset?: boolean;
		variant?: 'default' | 'destructive';
		closeOnSelect?: boolean;
		onclick?: (event: MouseEvent) => void;
		href?: ResolvedPathname;
	} = $props();

	const menuContext = hasDropdownMenuContext() ? getDropdownMenuContext() : undefined;

	function handleClick(event: MouseEvent) {
		onclick?.(event);
		if (closeOnSelect) {
			menuContext?.close();
		}
	}
</script>

<DropdownMenuPrimitive.Item
	bind:ref
	data-slot="dropdown-menu-item"
	data-inset={inset}
	data-variant={variant}
	onclick={handleClick}
	{disabled}
	class={cn(
		"relative flex cursor-default items-center gap-2 rounded-lg px-2 py-1.5 text-sm outline-hidden select-none data-highlighted:bg-accent data-highlighted:text-accent-foreground data-[disabled]:pointer-events-none data-[disabled]:opacity-50 data-[inset]:pl-8 data-[variant=destructive]:text-destructive data-[variant=destructive]:data-highlighted:bg-destructive/10 data-[variant=destructive]:data-highlighted:text-destructive dark:data-[variant=destructive]:data-highlighted:bg-destructive/20 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4 [&_svg:not([class*='text-'])]:text-muted-foreground data-[variant=destructive]:*:[svg]:!text-destructive",
		className
	)}
	{...restProps}
>
	{#snippet child({ props })}
		<svelte:element this={href ? 'a' : 'div'} {...props} href={disabled ? undefined : href}>
			{@render children?.()}
		</svelte:element>
	{/snippet}
</DropdownMenuPrimitive.Item>
