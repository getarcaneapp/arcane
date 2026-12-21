<script lang="ts">
	import { resolve } from '$app/paths';

	import PluginFrame from '#lib/components/plugins/plugin-frame.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { environmentName } from '#lib/utils/environments.js';

	import type { PageProps } from './$types';
	let { data }: PageProps = $props();
	const title = $derived(data.plugin.title ?? data.plugin.name);
</script>

<div class="space-y-4">
	<div class="flex items-center justify-between gap-3">
		<h1 class="text-2xl font-semibold tracking-tight">{title} · {environmentName(data.envId)}</h1>
		<Button variant="outline" href={resolve('/(app)/plugins')}>{m.common_back()}</Button>
	</div>
	<PluginFrame envId={data.envId} plugin={data.plugin} target="page" containerId={data.containerId} />
</div>
