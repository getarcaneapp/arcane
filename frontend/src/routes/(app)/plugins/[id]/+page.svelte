<script lang="ts">
	import { resolve } from '$app/paths';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import PluginFrame from '#lib/components/plugins/plugin-frame.svelte';
	import { ArrowLeftIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	import type { PageProps } from './$types';
	let { data }: PageProps = $props();
	const title = $derived(data.plugin.title ?? data.plugin.name);
</script>

<div class="space-y-4">
	<div class="flex items-center justify-between gap-3">
		<h1 class="text-2xl font-semibold tracking-tight">{title}</h1>
		<ArcaneButton action="base" icon={ArrowLeftIcon} customLabel={m.common_back()} href={resolve('/(app)/plugins')} />
	</div>
	{#each data.failures as failure (failure.environment.id)}
		<p class="text-sm text-destructive">{failure.environment.name} · {failure.message}</p>
	{/each}
	<PluginFrame environments={data.environments} plugin={data.plugin} target="page" containerId={data.containerId} />
</div>
