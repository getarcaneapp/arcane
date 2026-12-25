<script lang="ts">
	import { onMount } from 'svelte';

	import LogsPanel from '#lib/components/logs/logs-panel.svelte';
	import { UseLogPreferences } from '#lib/hooks/use-log-preferences.svelte.js';

	let {
		environmentId,
		serviceId
	}: {
		environmentId: string;
		serviceId: string | undefined;
	} = $props();

	let panel = $state<ReturnType<typeof LogsPanel>>();
	let autoScroll = $state(true);
	const preferences = new UseLogPreferences();

	onMount(() => {
		if (preferences.autoStartLogs && serviceId) panel?.start();
	});
</script>

<LogsPanel
	bind:this={panel}
	bind:autoScroll
	class="min-w-0"
	{preferences}
	type="service"
	{environmentId}
	{serviceId}
	disabled={!serviceId}
	height="calc(100vh - 320px)"
/>
