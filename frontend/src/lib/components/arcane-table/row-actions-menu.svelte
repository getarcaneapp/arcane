<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import type { Snippet } from 'svelte';

	import PluginRowActions from '#lib/components/plugins/plugin-row-actions.svelte';
	import type { PluginResource } from '#lib/hooks/use-plugins.svelte.js';
	import { EllipsisIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		name,
		resource,
		children,
		triggerClass = 'size-7',
		iconClass = 'size-4'
	}: {
		name?: string;
		resource?: { type: PluginResource; id: string; envId: string };
		children: Snippet;
		triggerClass?: string;
		iconClass?: string;
	} = $props();
</script>

<DropdownMenu.Root>
	<DropdownMenu.Trigger>
		{#snippet child({ props })}
			<ArcaneButton {...props} action="base" tone="ghost" size="icon" class={triggerClass}>
				<span class="sr-only">{name ? m.actions_for_name({ name }) : m.common_open_menu()}</span>
				<EllipsisIcon class={iconClass} />
			</ArcaneButton>
		{/snippet}
	</DropdownMenu.Trigger>
	<DropdownMenu.Content align="end">
		<DropdownMenu.Group>
			{@render children()}
			{#if resource}<PluginRowActions {...resource} />{/if}
		</DropdownMenu.Group>
	</DropdownMenu.Content>
</DropdownMenu.Root>
