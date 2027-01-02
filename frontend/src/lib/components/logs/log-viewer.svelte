<script lang="ts">
	// Dozzle reference: the grouped row shell and left-side timestamp treatment here were
	// informed by amir20/dozzle's LogItem.vue and GroupedLogItem.vue.
	import { dev } from '$app/env';
	import { page } from '$app/state';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { IsMobile } from '@getarcaneapp/ui/hooks/is-mobile';
	import { cn } from '@getarcaneapp/ui/utils';
	import { onDestroy, tick, untrack } from 'svelte';
	import type { Attachment } from 'svelte/attachments';
	import { SvelteSet } from 'svelte/reactivity';

	import RetryBoundary from '#lib/components/retry-boundary.svelte';
	import { createVirtualizer } from '#lib/components/ui/virtualizer.svelte.js';
	import VirtualRows from '#lib/components/virtual-rows.svelte';
	import { ArrowDownIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { scopedStreamNeedsAgentUpgrade } from '#lib/utils/auth.js';
	import { nowInstantString } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';
	import { ReconnectingWebSocket } from '#lib/utils/ws.js';

	import LogRow from './log-row.svelte';
	import {
		buildLogDisplayEntries,
		getStructuredLog,
		type LogViewerDisplayEntry,
		type LogViewerEntry
	} from './log-viewer.utils';

	interface Props {
		class?: string;
		containerId?: string | null;
		environmentId: string;
		projectId?: string | null;
		serviceId?: string | null;
		type?: 'container' | 'project' | 'service';
		maxLines?: number;
		autoScroll?: boolean;
		showTimestamps?: boolean;
		height?: string;
		tailLines?: number;
		onStart?: () => void;
		onStop?: () => void;
		showParsedJson?: boolean;
		showStreamLabels?: boolean;
		groupAdjacentLines?: boolean;
		searchTerm?: string;
	}

	let {
		class: className,
		containerId = null,
		environmentId,
		projectId = null,
		serviceId = null,
		type = 'container',
		maxLines = 1000,
		autoScroll = $bindable(true),
		showTimestamps = false,
		height = '400px',
		tailLines = 100,
		onStart,
		onStop,
		showParsedJson = $bindable(false),
		showStreamLabels = true,
		groupAdjacentLines = false,
		searchTerm = ''
	}: Props = $props();

	const isMobile = new IsMobile();

	let logs = $state.raw<LogViewerEntry[]>([]);
	let pending: LogViewerEntry[] = [];
	let flushFrame: number | null = null;
	let seq = 0;
	let lastTimestamp = '';
	let resumeTimestamp = '';
	let lastAppend: { from: LogViewerEntry[]; to: LogViewerEntry[]; batch: LogViewerEntry[] } | null = null;
	let displayCache: { term: string; group: boolean; source: LogViewerEntry[]; result: LogViewerDisplayEntry[] } | null =
		null;

	const lineCap = $derived(Math.max(1, maxLines));

	function matchesSearch(entry: LogViewerEntry, term: string): boolean {
		return entry.message.toLowerCase().includes(term) || !!entry.service?.toLowerCase().includes(term);
	}

	const displayLogs = $derived.by(() => {
		const term = searchTerm.trim().toLowerCase();
		const group = groupAdjacentLines && type === 'container';
		const cache = displayCache;
		const append = lastAppend;
		const reuse =
			cache &&
			append &&
			cache.term === term &&
			cache.group === group &&
			cache.source === append.from &&
			append.to === logs &&
			append.batch.length < logs.length;
		const batch = reuse ? append.batch : logs;
		const added = term ? batch.filter((entry) => matchesSearch(entry, term)) : batch;
		const result = buildLogDisplayEntries(added, {
			group,
			firstId: logs[0]?.id ?? 0,
			previous: reuse ? cache.result : []
		});
		displayCache = { term, group, source: logs, result };
		return result;
	});
	const expandedGroups = new SvelteSet<number>();
	let hasAutoEnabledStructuredView = false;
	let trimmed = $state(false);

	function scheduleFlush() {
		if (flushFrame !== null) return;
		flushFrame = requestAnimationFrame(async () => {
			flushFrame = null;
			if (!pending.length) return;
			const batch = pending;
			pending = [];
			const merged = logs.concat(batch);
			if (merged.length > lineCap) trimmed = true;
			const next = merged.length > lineCap ? merged.slice(-lineCap) : merged;
			lastAppend = { from: logs, to: next, batch };
			logs = next;
			await tick();
			lastScrollTop = logContainer?.scrollTop ?? 0;
		});
	}

	function cancelFlush() {
		if (flushFrame !== null) cancelAnimationFrame(flushFrame);
		flushFrame = null;
	}

	function clearBuffer() {
		cancelFlush();
		pending = [];
		lastAppend = null;
		logs = [];
		trimmed = false;
		// An emptied view fires no scroll event, so the pause would otherwise survive a refresh.
		following = true;
		lastScrollTop = 0;
	}

	function resetLogState() {
		clearBuffer();
		seq = 0;
		lastTimestamp = '';
		resumeTimestamp = '';
		expandedGroups.clear();
		hasAutoEnabledStructuredView = false;
	}

	export async function clearLogs(opts?: { hard?: boolean; restart?: boolean }) {
		const hard = opts?.hard === true;

		if (hard) {
			resetLogState();
		} else {
			clearBuffer();
		}

		if (opts?.restart) {
			await stopLogStream();
			startLogStream();
		}
	}

	let logContainer: HTMLElement | undefined = $state();
	let isStreaming = $state(false);
	let shouldBeStreaming = false;
	let connecting = false;
	let error: string | null = $state(null);
	let eventSource: EventSource | null = null;
	let wsClient: ReconnectingWebSocket<string> | null = null;
	let streamSession = 0;
	let currentStreamSession = 0;
	let closingForRestart: Promise<void> | null = null;
	// Docker's follow stream has no end-of-history marker; history arrives right after open, so a quiet connected stream means no output.
	let noOutputYet = $state(false);
	let noOutputTimer: ReturnType<typeof setTimeout> | null = null;

	function resetNoOutput() {
		if (noOutputTimer !== null) clearTimeout(noOutputTimer);
		noOutputTimer = null;
		noOutputYet = false;
	}

	const streamKey = $derived.by(() => {
		if (type === 'project') return projectId ? `${environmentId}:project:${projectId}` : null;
		if (type === 'service') return serviceId ? `${environmentId}:svc:${serviceId}` : null;
		return containerId ? `${environmentId}:ctr:${containerId}` : null;
	});

	const humanType = $derived.by(() => {
		if (type === 'project') return m.project();
		if (type === 'service') return m.swarm_service();
		return m.container();
	});
	const targetId = $derived.by(() => {
		if (type === 'project') return projectId;
		if (type === 'service') return serviceId;
		return containerId;
	});
	const logWsBasePath = $derived.by(() => {
		if (type === 'project') return `/api/agents/${environmentId}/ws/projects/${encodeURIComponent(projectId)}/logs`;
		if (type === 'service') return `/api/agents/${environmentId}/ws/swarm/services/${serviceId}/logs`;
		return `/api/agents/${environmentId}/ws/containers/${containerId}/logs`;
	});
	const fillParent = $derived(height === '100%');
	const minHeight = $derived(height === '100%' ? '0' : '300px');

	function buildWebSocketEndpoint(path: string): string {
		const protocol = page.url.protocol === 'https:' ? 'wss' : 'ws';
		return `${protocol}://${page.url.host}${path}`;
	}

	async function buildLogWsEndpoint(): Promise<string> {
		resumeTimestamp = lastTimestamp;
		if (lastTimestamp) {
			return buildWebSocketEndpoint(
				`${logWsBasePath}?follow=true&tail=all&since=${encodeURIComponent(lastTimestamp)}&timestamps=true&format=json&batched=true`
			);
		}
		return buildWebSocketEndpoint(
			`${logWsBasePath}?follow=true&tail=${tailLines}&timestamps=true&format=json&batched=true`
		);
	}

	export async function startLogStream() {
		if (!targetId) {
			error = type === 'project' ? m.log_stream_no_project_selected() : m.log_stream_no_container_selected();
			isStreaming = false;
			shouldBeStreaming = false;
			return;
		}

		const logPermissions = { container: 'containers:logs', project: 'projects:logs', service: 'swarm-services:logs' };
		if (scopedStreamNeedsAgentUpgrade(environmentId, logPermissions[type])) {
			error = m.agent_upgrade_required_scoped_stream();
			isStreaming = false;
			shouldBeStreaming = false;
			return;
		}

		if (connecting || (shouldBeStreaming && wsClient)) {
			return;
		}

		resetLogState();

		connecting = true;
		const sessionId = ++streamSession;
		currentStreamSession = sessionId;
		try {
			shouldBeStreaming = true;
			error = null;
			const started = await tryCatch(startWebSocketStream(sessionId));
			if (started.error === null) {
				isStreaming = true;
				onStart?.();
			} else {
				console.error('Failed to start log stream:', started.error);
				error = m.log_stream_failed_connect({ type: humanType });
				isStreaming = false;
				shouldBeStreaming = false;
				if (currentStreamSession === sessionId) {
					currentStreamSession = 0;
				}
			}
		} finally {
			connecting = false;
		}
	}

	async function startWebSocketStream(sessionId: number) {
		if (wsClient) {
			try {
				wsClient.close();
			} catch {}
			wsClient = null;
		}
		resetNoOutput();

		wsClient = new ReconnectingWebSocket<string>({
			buildUrl: async () => {
				return await buildLogWsEndpoint();
			},
			parseMessage: (evt) => {
				if (typeof evt.data !== 'string') return null;
				try {
					return JSON.parse(evt.data);
				} catch {
					return null;
				}
			},
			onOpen: () => {
				if (sessionId !== currentStreamSession) return;
				if (dev) console.log(m.log_viewer_connected({ type: humanType }));
				error = null;
				isStreaming = true;
				resetNoOutput();
				noOutputTimer = setTimeout(() => (noOutputYet = true), 2000);
			},
			onMessage: (payload) => {
				if (sessionId !== currentStreamSession) return;
				if (!payload) return;
				if (Array.isArray(payload)) {
					for (const obj of payload) processLogObject(obj);
				} else if (typeof payload === 'object') {
					processLogObject(payload);
				}
			},
			onError: (e) => {
				if (sessionId !== currentStreamSession) return;
				console.error('WebSocket log stream error:', e);
				error = m.log_stream_connection_lost({ type: humanType });
			},
			onClose: () => {
				if (sessionId !== currentStreamSession) return;
				isStreaming = false;
				resetNoOutput();
				if (!error && shouldBeStreaming) {
					error = m.log_stream_closed_by_server({ type: humanType });
				}
			},
			shouldReconnect: () => shouldBeStreaming && sessionId === currentStreamSession,
			maxBackoff: 10000
		});

		await wsClient.connect();
	}

	function processLogObject(obj: unknown) {
		if (!obj || typeof obj !== 'object' || Array.isArray(obj)) return;
		const timestamp = 'timestamp' in obj && typeof obj.timestamp === 'string' ? obj.timestamp : '';
		if (timestamp && !('level' in obj && obj.level === 'error')) {
			if (timestamp === resumeTimestamp) return;
			resumeTimestamp = '';
			lastTimestamp = timestamp;
		}
		addLogEntry({
			level: 'level' in obj && typeof obj.level === 'string' ? obj.level : 'stdout',
			message: 'message' in obj && typeof obj.message === 'string' ? obj.message : '',
			timestamp: timestamp || nowInstantString(),
			service: 'service' in obj && typeof obj.service === 'string' ? obj.service : undefined,
			containerId: 'containerId' in obj && typeof obj.containerId === 'string' ? obj.containerId : undefined
		});
	}

	export async function stopLogStream(notifyCallback = true): Promise<void> {
		shouldBeStreaming = false;
		currentStreamSession = 0;

		if (eventSource) {
			if (dev) console.log(m.log_viewer_stopping({ type: humanType }));
			eventSource.close();
			eventSource = null;
		}

		let closePromise: Promise<void> | undefined;
		if (wsClient) {
			closePromise = wsClient.closeAndWait?.();
			wsClient = null;
		}

		isStreaming = false;
		resetNoOutput();
		connecting = false;
		if (notifyCallback) {
			onStop?.();
		}

		await closePromise;
	}

	function addLogEntry(logData: {
		level: string;
		message: string;
		timestamp?: string;
		service?: string;
		containerId?: string;
	}) {
		const entry: LogViewerEntry = {
			id: seq++,
			timestamp: logData.timestamp || nowInstantString(),
			level: logData.level as LogViewerEntry['level'],
			message: logData.message,
			service: logData.service,
			containerId: logData.containerId ?? (type === 'container' ? (containerId ?? undefined) : undefined)
		};

		if (!hasAutoEnabledStructuredView && !showParsedJson && getStructuredLog(entry).isStructured) {
			hasAutoEnabledStructuredView = true;
			showParsedJson = true;
		}

		resetNoOutput();
		pending.push(entry);
		if (pending.length > lineCap * 2) {
			trimmed = true;
			pending = pending.slice(-lineCap);
		}
		scheduleFlush();
	}

	onDestroy(() => {
		cancelFlush();
		stopLogStream(false);
	});

	const VIRTUALIZE_THRESHOLD = 100;
	const shouldVirtualize = $derived(displayLogs.length > VIRTUALIZE_THRESHOLD);
	const rootFontSize = parseFloat(getComputedStyle(document.documentElement).fontSize);
	const lineHeight = $derived(Math.round(rootFontSize * (isMobile.current ? 1.75 : 1.5)));
	const rowVirtualizer = createVirtualizer<HTMLElement, HTMLDivElement>(() => ({
		count: displayLogs.length,
		getScrollElement: () => logContainer ?? null,
		getItemKey: (index) => displayLogs[index]?.key ?? index,
		estimateSize: () => lineHeight,
		overscan: 12,
		enabled: shouldVirtualize && !!logContainer
	}));

	// False while the user has scrolled up to read; back at the bottom resumes following.
	// Writable derived: toggling the Autoscroll setting clears the pause.
	let following = $derived.by(() => {
		void autoScroll;
		return true;
	});
	let lastScrollTop = 0;

	function handleScroll(event: Event & { currentTarget: HTMLElement }) {
		const el = event.currentTarget;
		const end = el.scrollHeight - el.clientHeight;
		const gap = end - el.scrollTop;
		if (end < lastScrollTop - 1 || (gap < 16 && el.scrollTop > lastScrollTop)) {
			following = true;
		} else if (gap >= 1 && el.scrollTop < lastScrollTop) {
			// Only an upward move pauses: content growing under a still viewport is not the user leaving.
			following = false;
		}
		lastScrollTop = el.scrollTop;
	}

	const followUserInput: Attachment<HTMLElement> = (node) => {
		node.addEventListener(
			'wheel',
			(event) => {
				if (event.deltaY < 0 && !event.ctrlKey && node.scrollTop > 0) following = false;
			},
			{ passive: true }
		);
		node.addEventListener('keydown', ({ key }) => {
			if (key === 'End') following = true;
			else if (['ArrowUp', 'PageUp', 'Home'].includes(key) && node.scrollTop > 0) following = false;
		});
	};

	function jumpToBottom() {
		following = true;
		logContainer?.scrollTo({ top: logContainer.scrollHeight });
	}

	// Follow new output (and late row measurements) to the bottom while auto-scroll is on.
	$effect(() => {
		void displayLogs;
		void rowVirtualizer.totalSize;
		const container = logContainer;
		if (!container || !following || !untrack(() => autoScroll)) return;
		queueMicrotask(() => {
			container.scrollTop = container.scrollHeight;
			lastScrollTop = container.scrollTop;
		});
	});

	$effect(() => {
		if (!streamKey) {
			closingForRestart = null;
			return;
		}
		let current = true;
		void closingForRestart?.then(() => {
			if (!current) return;
			closingForRestart = null;
			startLogStream();
		});
		return () => {
			current = false;
			if (shouldBeStreaming) closingForRestart = stopLogStream(false);
			else if (!closingForRestart) resetLogState();
		};
	});

	function setGroupExpanded(displayEntry: LogViewerDisplayEntry, open: boolean) {
		if (open) {
			expandedGroups.add(displayEntry.id);
		} else {
			expandedGroups.delete(displayEntry.id);
		}
	}
</script>

{#snippet logRow(displayLog: LogViewerDisplayEntry, _index: number)}
	<LogRow
		{displayLog}
		mobile={isMobile.current}
		{type}
		{showTimestamps}
		{showParsedJson}
		{showStreamLabels}
		expanded={expandedGroups.has(displayLog.id)}
		onExpandedChange={(open) => setGroupExpanded(displayLog, open)}
	/>
{/snippet}

<div class={cn('relative min-w-0 text-foreground', fillParent && 'flex h-full min-h-0 flex-col', className)}>
	{#if error && displayLogs.length > 0}
		<div class="bg-destructive/10 px-3 py-2 text-xs text-destructive">
			{error}
		</div>
	{/if}

	{#if trimmed && logs.length > 0}
		<div class="shrink-0 border-b border-border/50 bg-muted/40 px-3 py-1.5 text-xs text-muted-foreground" role="status">
			{m.showing_latest_log_lines({ count: logs.length.toLocaleString() })}
		</div>
	{/if}

	<div
		bind:this={logContainer}
		onscroll={handleScroll}
		{@attach followUserInput}
		class={cn(
			'overflow-x-hidden overflow-y-auto pb-1.5 font-code text-xs text-foreground',
			fillParent ? 'min-h-0 flex-1' : 'h-(--log-height) min-h-(--log-min-height)'
		)}
		style:--log-height={height}
		style:--log-min-height={minHeight}
		role="log"
		aria-live={isStreaming ? 'polite' : 'off'}
		aria-relevant="additions"
		aria-busy={isStreaming}
		tabindex="-1"
		data-auto-scroll={autoScroll}
		data-is-streaming={isStreaming}
	>
		{#if displayLogs.length === 0}
			{#if error}
				<div class="flex flex-col items-center gap-1 p-4 text-center" role="status">
					<span class="font-semibold text-destructive">{m.common_unavailable()}</span>
					<span class="text-muted-foreground">{error}</span>
				</div>
			{:else}
				<div class="p-4 text-center text-muted-foreground">
					{#if !(containerId || projectId || serviceId)}
						{m.log_viewer_no_selection({ type: humanType })}
					{:else if !isStreaming}
						{m.log_viewer_no_logs_available()}
					{:else if noOutputYet && logs.length === 0}
						{m.no_log_output_yet()}
					{:else}
						{m.log_viewer_waiting_for_logs()}
					{/if}
				</div>
			{/if}
		{:else}
			<RetryBoundary fallbackClass="p-4">
				{#if shouldVirtualize}
					<VirtualRows virtualizer={rowVirtualizer} rows={displayLogs} row={logRow} />
				{:else}
					{#each displayLogs as displayLog, index (displayLog.key)}
						{@render logRow(displayLog, index)}
					{/each}
				{/if}
			</RetryBoundary>
		{/if}
	</div>

	{#if !following && displayLogs.length > 0}
		<ArcaneButton
			action="base"
			icon={ArrowDownIcon}
			customLabel={m.jump_to_bottom()}
			onclick={jumpToBottom}
			class="absolute right-4 bottom-3 shadow-md"
		/>
	{/if}
</div>
