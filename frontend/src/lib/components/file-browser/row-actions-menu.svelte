<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import type { Snippet } from 'svelte';

	import { EllipsisIcon } from '#lib/icons/index.js';

	let {
		openMenuLabel,
		children
	}: {
		openMenuLabel: string;
		children: Snippet;
	} = $props();
</script>

<DropdownMenu.Root>
	<DropdownMenu.Trigger>
		{#snippet child({ props })}
			<ArcaneButton
				{...props}
				action="base"
				tone="ghost"
				size="icon"
				class="relative size-8 p-0"
				icon={EllipsisIcon}
				showLabel={false}
				customLabel={openMenuLabel}
			/>
		{/snippet}
	</DropdownMenu.Trigger>
	<DropdownMenu.Content align="end">
		<DropdownMenu.Group>
			{@render children()}
		</DropdownMenu.Group>
	</DropdownMenu.Content>
</DropdownMenu.Root>
