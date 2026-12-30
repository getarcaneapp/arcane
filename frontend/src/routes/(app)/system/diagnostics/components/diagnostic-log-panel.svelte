<script lang="ts">
	import type { Entry } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Checkbox } from '@getarcaneapp/ui/checkbox';
	import { Input } from '@getarcaneapp/ui/input';
	import { Label } from '@getarcaneapp/ui/label';
	import { cn } from '@getarcaneapp/ui/utils';
	import { onMount, tick } from 'svelte';

	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { FileTextIcon, TrashIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { formatTime } from '#lib/utils/formatting.js';
	import { createBackendLogsWebSocket } from '#lib/utils/ws.js';

	import { attrsText } from '../diagnostic-log-formatting';

	interface Props {
		height?: string;
		maxLines?: number;
	}

	let { height = '360px', maxLines = 1000 }: Props = $props();

	interface DisplayLogEntry {
		id: number;
		entry: Entry;
	}

	let nextLogId = 0;
	let logs: DisplayLogEntry[] = [];
	let pending: DisplayLogEntry[] = [];
	let flushFrame: number | null = null;
	let connected = $state(false);
	let autoScroll = $state(true);
	let filterText = $state('');
	let levelFilter = $state('all');
	let viewport = $state<HTMLElement>();

	const matches = $derived.by(() => {
		const level = levelFilter;
		const text = filterText.toLowerCase();
		if (level === 'all' && !text) return null;
		return ({ entry }: DisplayLogEntry) =>
			(level === 'all' || entry.level.toLowerCase().startsWith(level)) &&
			(!text || entry.message.toLowerCase().includes(text));
	});
	// Only filter changes rebuild the view; each frame appends its own matches.
	let filtered = $derived(matches ? logs.filter(matches) : logs);

	function push(entry: Entry) {
		pending.push({ id: nextLogId++, entry });
		if (pending.length > maxLines * 2) pending = pending.slice(pending.length - maxLines);
		flushFrame ??= requestAnimationFrame(flush);
	}

	async function flush() {
		flushFrame = null;
		const batch = pending.length > maxLines ? pending.slice(-maxLines) : pending;
		pending = [];
		const previous = filtered;
		logs = logs.concat(batch);
		if (logs.length > maxLines) logs = logs.slice(logs.length - maxLines);
		if (matches) {
			const firstId = nextLogId - logs.length;
			let start = 0;
			while (start < previous.length && previous[start]!.id < firstId) start++;
			const added = batch.filter(matches);
			if (start || added.length) filtered = previous.slice(start).concat(added);
		} else {
			filtered = logs;
		}
		await tick();
		if (autoScroll && viewport) viewport.scrollTop = viewport.scrollHeight;
	}

	function clearLogs() {
		if (flushFrame !== null) cancelAnimationFrame(flushFrame);
		flushFrame = null;
		pending = [];
		logs = [];
		filtered = logs;
	}

	function levelClass(level: string): string {
		const l = level.toLowerCase();
		if (l.startsWith('error')) return 'text-destructive';
		if (l.startsWith('warn')) return 'text-warning';
		if (l.startsWith('debug')) return 'text-muted-foreground';
		return 'text-success';
	}

	function fmtTime(t: string): string {
		return formatTime(t) || t;
	}

	onMount(() => {
		const ws = createBackendLogsWebSocket({
			onMessage: push,
			onOpen: () => {
				clearLogs();
				connected = true;
			},
			onClose: () => (connected = false)
		});
		ws.connect();
		return () => {
			ws.close();
			clearLogs();
		};
	});
</script>

<div class="overflow-hidden rounded-xl border border-border/60">
	<div class="flex flex-wrap items-center gap-2 border-b border-border/60 bg-muted/30 px-3 py-2">
		<span class="text-xs text-muted-foreground tabular-nums">
			{filtered.length === 1 ? m.diagnostics_logs_count_one() : m.diagnostics_logs_count({ count: filtered.length })}
		</span>

		<div class="ml-auto flex flex-wrap items-center gap-2">
			<SelectWithLabel
				id="diagnostics-log-level"
				label={m.diagnostics_logs_all_levels()}
				hideLabel
				compact
				bind:value={levelFilter}
				options={[
					{ value: 'all', label: m.diagnostics_logs_all_levels() },
					{ value: 'error', label: m.common_error() },
					{ value: 'warn', label: m.diagnostics_logs_level_warn() },
					{ value: 'info', label: m.info() },
					{ value: 'debug', label: m.diagnostics_logs_level_debug() }
				]}
			/>
			<Input bind:value={filterText} placeholder={m.diagnostics_logs_filter_placeholder()} class="w-40" />
			<div class="flex items-center gap-2">
				<Checkbox id="diagnostics-autoscroll" bind:checked={autoScroll} />
				<Label for="diagnostics-autoscroll" weight="normal">{m.common_autoscroll()}</Label>
			</div>
			<ArcaneButton action="base" tone="ghost" icon={TrashIcon} customLabel={m.common_clear()} onclick={clearLogs} />
		</div>
	</div>

	<div
		bind:this={viewport}
		class="h-(--panel-height) overflow-y-auto bg-background px-3 py-2 font-mono text-xs leading-relaxed"
		style:--panel-height={height}
		role="log"
		aria-live={connected ? 'polite' : 'off'}
	>
		{#if filtered.length === 0}
			<div class="font-sans">
				<EmptyState icon={FileTextIcon} title={m.diagnostics_logs_empty()} />
			</div>
		{:else}
			{#each filtered as item (item.id)}
				{const entry = $derived(item.entry)}
				<div class="flex gap-2 rounded-xl px-1 py-0.5 hover:bg-foreground/5">
					<span class="shrink-0 text-muted-foreground tabular-nums">{fmtTime(entry.time)}</span>
					<span class={cn('w-12 shrink-0 font-semibold uppercase', levelClass(entry.level))}>{entry.level}</span>
					<span class="min-w-0 break-words whitespace-pre-wrap">
						{entry.message}
						{#if entry.attrs}<span class="ml-2 text-muted-foreground">{attrsText(entry.attrs)}</span>{/if}
					</span>
				</div>
			{/each}
		{/if}
	</div>
</div>
