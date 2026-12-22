<script lang="ts">
	import { untrack } from 'svelte';

	import LogsPanel from '#lib/components/logs/logs-panel.svelte';
	import { UseLogPreferences } from '#lib/hooks/use-log-preferences.svelte.js';

	let {
		environmentId,
		serviceId
	}: {
		environmentId: string;
		serviceId: string | undefined;
	} = $props();

	let isStreaming = $state(false);
	let panel = $state<ReturnType<typeof LogsPanel>>();
	let autoScroll = $state(true);
	const preferences = new UseLogPreferences();
	let hasAutoStarted = false;

	$effect(() => {
		if (preferences.autoStartLogs && !hasAutoStarted && !isStreaming && serviceId && panel) {
			hasAutoStarted = true;
			untrack(panel.start);
		}
	});
</script>

<LogsPanel
	bind:this={panel}
	bind:autoScroll
	bind:isStreaming
	class="min-w-0"
	{preferences}
	type="service"
	{environmentId}
	{serviceId}
	disabled={!serviceId}
	height="calc(100vh - 320px)"
/>
