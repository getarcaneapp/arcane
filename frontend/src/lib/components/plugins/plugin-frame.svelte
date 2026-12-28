<script lang="ts">
	import type { PluginInfo } from '@getarcaneapp/types';
	import { createQuery } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';

	import { m } from '#lib/paraglide/messages.js';
	import { pluginPageQuery } from '#lib/query/plugins.js';
	import type { PluginEnvironment } from '#lib/types/ui/plugin.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';

	import { callPlugin } from './actions.js';
	import { bootstrap, connect } from './bridge.js';
	import PluginForm from './plugin-form.svelte';

	let {
		environments,
		plugin,
		target,
		containerId
	}: {
		environments: PluginEnvironment[];
		plugin: PluginInfo;
		target: string;
		containerId?: string;
	} = $props();
	const page = createQuery(() => ({ ...pluginPageQuery(environments, plugin.id), enabled: !plugin.form }));

	const source = $derived(
		bootstrap({
			pluginId: plugin.id,
			environments: environments.map(({ id, name }) => ({ id, name })),
			target,
			containerId
		}) + (page.data ?? '')
	);

	function attach(frame: HTMLIFrameElement) {
		const id = untrack(() => plugin.id);
		const available = untrack(() => environments);
		return connect(frame, source, async (method, params = {}, environmentIds) => {
			const selected = available.filter((environment) => !environmentIds || environmentIds.includes(environment.id));
			if (environmentIds?.some((environmentId) => !selected.some((environment) => environment.id === environmentId))) {
				throw new Error(m.common_not_found_title({ resource: m.resource_environment_cap() }));
			}
			return callPlugin(selected, id, method, params);
		});
	}
</script>

{#if plugin.form}
	{#key JSON.stringify([environments.map(({ id }) => id), plugin.id, containerId])}
		<PluginForm environments={environments.filter(({ form }) => form)} pluginId={plugin.id} {containerId} />
	{/key}
{:else if page.error}
	<p class="text-sm text-destructive">{extractApiErrorMessage(page.error)}</p>
{:else if page.data}
	{#key source}
		<iframe
			{@attach attach}
			title={plugin.title ?? plugin.name}
			hidden={target === 'app'}
			referrerpolicy="no-referrer"
			class={[
				'w-full',
				target !== 'dashboard.widget' && 'rounded-xl bg-card/10 outline -outline-offset-1 outline-border/70'
			]}
		></iframe>
	{/key}
{:else}
	<p class="text-sm text-muted-foreground">{m.common_loading()}</p>
{/if}
