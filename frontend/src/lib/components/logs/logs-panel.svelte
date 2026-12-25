<script lang="ts">
	import { Input } from '#lib/components/ui/input/index.js';
	import type { UseLogPreferences } from '#lib/hooks/use-log-preferences.svelte.js';
	import { m } from '#lib/paraglide/messages.js';
	import { cn } from '#lib/utils.js';

	import LogControls from './log-controls.svelte';
	import LogViewer from './log-viewer.svelte';

	let {
		class: className,
		viewerClass,
		preferences,
		type,
		environmentId,
		containerId,
		projectId,
		serviceId,
		autoScroll = $bindable(),
		isStreaming = $bindable(false),
		serviceLabels = false,
		disabled = false,
		groupAdjacentLines = false,
		height,
		onStart,
		onStop,
		onDownload
	}: {
		class?: string;
		viewerClass?: string;
		preferences: UseLogPreferences;
		type: 'container' | 'project' | 'service';
		environmentId: string;
		containerId?: string;
		projectId?: string;
		serviceId?: string;
		autoScroll: boolean;
		isStreaming?: boolean;
		serviceLabels?: boolean;
		disabled?: boolean;
		groupAdjacentLines?: boolean;
		height: string;
		onStart?: () => void;
		onStop?: () => void;
		onDownload?: () => void;
	} = $props();

	let viewer = $state<ReturnType<typeof LogViewer>>();
	let searchTerm = $state('');

	export function start() {
		viewer?.startLogStream();
	}
</script>

<div class={cn('flex flex-col overflow-hidden rounded-xl bg-table-head', className)}>
	<div class="flex h-11 shrink-0 items-center gap-2 pr-1.5 pl-3">
		<h2 class="text-sm font-medium">{m.common_logs()}</h2>
		<div class="ml-auto min-w-0">
			<LogControls
				bind:searchTerm
				bind:autoScroll
				{preferences}
				{serviceLabels}
				{isStreaming}
				{disabled}
				onStart={start}
				onStop={() => viewer?.stopLogStream()}
				onRefresh={() => viewer?.clearLogs({ hard: true, restart: true })}
				{onDownload}
			/>
		</div>
	</div>
	<div class="shrink-0 px-1.5 pb-1.5 sm:hidden">
		<Input
			type="search"
			placeholder={m.common_search()}
			bind:value={searchTerm}
			size="sm"
			aria-label={m.common_search()}
		/>
	</div>
	<LogViewer
		class={viewerClass}
		{searchTerm}
		bind:this={viewer}
		bind:autoScroll
		{type}
		{containerId}
		{projectId}
		{serviceId}
		{environmentId}
		bind:showParsedJson={preferences.showParsedJson}
		showStreamLabels={preferences.showStreamLabels}
		tailLines={preferences.tailLines}
		maxLines={preferences.maxLines}
		showTimestamps={preferences.showTimestamps}
		{groupAdjacentLines}
		{height}
		onStart={() => {
			isStreaming = true;
			onStart?.();
		}}
		onStop={() => {
			isStreaming = false;
			onStop?.();
		}}
	/>
</div>
