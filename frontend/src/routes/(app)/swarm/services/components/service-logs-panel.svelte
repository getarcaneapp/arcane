<script lang="ts">
	import { untrack } from 'svelte';

	import LogControls from '#lib/components/logs/log-controls.svelte';
	import LogViewer from '#lib/components/logs/log-viewer.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { UseLogPreferences } from '#lib/hooks/use-log-preferences.svelte.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		environmentId,
		serviceId
	}: {
		environmentId: string;
		serviceId: string | undefined;
	} = $props();

	let isStreaming = $state(false);
	let viewer = $state<ReturnType<typeof LogViewer>>();
	let autoScroll = $state(true);
	const preferences = new UseLogPreferences();
	let logSearchTerm = $state('');
	let hasAutoStarted = false;

	function handleStart() {
		viewer?.startLogStream();
	}

	function handleStop() {
		viewer?.stopLogStream();
	}

	async function handleRefresh() {
		await viewer?.clearLogs({ hard: true, restart: true });
	}

	$effect(() => {
		if (preferences.autoStartLogs && !hasAutoStarted && !isStreaming && serviceId && viewer) {
			hasAutoStarted = true;
			untrack(handleStart);
		}
	});
</script>

<div class="flex min-w-0 flex-col overflow-hidden rounded-xl bg-table-head">
	<div class="flex h-11 shrink-0 items-center gap-2 pr-1.5 pl-3">
		<h2 class="text-sm font-medium">{m.common_logs()}</h2>
		<div class="ml-auto min-w-0">
			<LogControls
				bind:searchTerm={logSearchTerm}
				bind:autoScroll
				{preferences}
				{isStreaming}
				disabled={!serviceId}
				onStart={handleStart}
				onStop={handleStop}
				onRefresh={handleRefresh}
			/>
		</div>
	</div>
	<div class="shrink-0 px-1.5 pb-1.5 sm:hidden">
		<Input type="search" placeholder={m.common_search()} bind:value={logSearchTerm} size="sm" aria-label={m.common_search()} />
	</div>
	<LogViewer
		searchTerm={logSearchTerm}
		bind:this={viewer}
		bind:autoScroll
		type="service"
		{environmentId}
		{serviceId}
		bind:showParsedJson={preferences.showParsedJson}
		showStreamLabels={preferences.showStreamLabels}
		tailLines={preferences.tailLines}
		maxLines={preferences.maxLines}
		showTimestamps={preferences.showTimestamps}
		height="calc(100vh - 320px)"
		onStart={() => (isStreaming = true)}
		onStop={() => (isStreaming = false)}
	/>
</div>
