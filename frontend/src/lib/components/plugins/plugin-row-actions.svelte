<script lang="ts">
	import ActionMenuItem from '#lib/components/arcane-table/cells/action-menu-item.svelte';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { usePluginHooks, type PluginResource } from '#lib/hooks/use-plugins.svelte.js';
	import { CodeIcon } from '#lib/icons/index.js';

	import { runPluginAction } from './actions.js';

	let { type, id, envId }: { type: PluginResource; id: string; envId: string } = $props();
	const hooks = usePluginHooks(() => envId);
	const actions = $derived(
		hooks
			.at(`${type}.actions`)
			.flatMap(({ title, action, plugin }) =>
				action ? [{ title, action, pluginId: plugin.id, resource: type, id, envId }] : []
			)
	);
</script>

{#if actions.length}
	<DropdownMenu.Separator />
	{#each actions as item (`${item.pluginId}:${item.action}`)}
		<ActionMenuItem icon={CodeIcon} label={item.title} title={item.pluginId} onclick={() => runPluginAction(item)} />
	{/each}
{/if}
