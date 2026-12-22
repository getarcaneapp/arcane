<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';

	import { m } from '#lib/paraglide/messages.js';
	import { pluginPageQuery } from '#lib/query/plugins.js';
	import { pluginService } from '#lib/services/plugin-service.js';
	import type { PluginInfo } from '#lib/types/plugin.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';

	import { bootstrap, connect } from './bridge.js';
	import PluginForm from './plugin-form.svelte';

	let {
		envId,
		plugin,
		target,
		containerId
	}: {
		envId: string;
		plugin: PluginInfo;
		target: string;
		containerId?: string;
	} = $props();
	const page = createQuery(() => ({ ...pluginPageQuery(envId, plugin.id), enabled: !plugin.form }));

	const source = $derived(bootstrap({ pluginId: plugin.id, environmentId: envId, target, containerId }) + (page.data ?? ''));

	function attach(frame: HTMLIFrameElement) {
		const id = plugin.id;
		const env = envId;
		return connect(frame, source, (method, params = {}) => pluginService.call(env, id, method, params));
	}
</script>

{#if plugin.form}
	{#key JSON.stringify([envId, plugin.id, containerId])}
		<PluginForm form={plugin.form} {envId} pluginId={plugin.id} {containerId} />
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
			class={['w-full', target !== 'dashboard.widget' && 'rounded-xl bg-card/10 outline -outline-offset-1 outline-border/70']}
		></iframe>
	{/key}
{:else}
	<p class="text-sm text-muted-foreground">{m.common_loading()}</p>
{/if}
