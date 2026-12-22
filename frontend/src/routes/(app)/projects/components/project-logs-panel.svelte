<script lang="ts">
	import { onMount } from 'svelte';

	import LogsPanel from '#lib/components/logs/logs-panel.svelte';
	import { UseLogPreferences } from '#lib/hooks/use-log-preferences.svelte.js';

	let {
		projectId,
		environmentId,
		autoScroll = $bindable()
	}: {
		projectId: string;
		environmentId: string;
		autoScroll: boolean;
	} = $props();

	let panel = $state<ReturnType<typeof LogsPanel>>();
	const preferences = new UseLogPreferences();

	onMount(() => {
		if (preferences.autoStartLogs && projectId) panel?.start();
	});
</script>

<LogsPanel
	bind:this={panel}
	bind:autoScroll
	class="h-full min-h-0"
	viewerClass="min-h-0 flex-1"
	{preferences}
	type="project"
	{projectId}
	{environmentId}
	serviceLabels
	disabled={!projectId}
	height="100%"
/>
