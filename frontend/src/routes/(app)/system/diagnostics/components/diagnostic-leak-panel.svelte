<script lang="ts">
	import type { GoroutineLeakReport } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as CodeBlock from '@getarcaneapp/ui/code-block';
	import { cn } from '@getarcaneapp/ui/utils';

	import { AlertIcon, DownloadIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { diagnosticsService } from '#lib/services/diagnostics-service.js';
	import { LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
	import { GLOBAL_SCOPE } from '#lib/types/ui/role.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { downloadBlob } from '#lib/utils/browser-download.js';
	import { formatTime } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';
	import type { DiagnosticsWebSocket } from '#lib/utils/ws.js';

	interface Props {
		leakedGoroutines: number;
		leakScannedAt?: string;
		socket: DiagnosticsWebSocket | null;
		onscanned?: (report: GoroutineLeakReport) => void;
	}

	let { leakedGoroutines, leakScannedAt, socket, onscanned }: Props = $props();

	let scanning = $state(false);
	let downloading = $state(false);
	let error = $state<string | null>(null);
	let report = $state.raw<GoroutineLeakReport | null>(null);

	const scannedAt = $derived(report?.scannedAt ?? leakScannedAt);
	const count = $derived(report?.count ?? leakedGoroutines);
	const hasScan = $derived(Boolean(scannedAt) || count > 0);
	const profileText = $derived(report?.profile ?? '');

	async function scan() {
		scanning = true;
		error = null;
		try {
			if (!socket) {
				error = m.disconnected();
				return;
			}
			const scanned = await tryCatch(socket.request({ type: 'leakScan' }));
			if (scanned.error !== null) {
				error = scanned.error.message || m.diagnostics_error_scan_leaks();
				return;
			}
			const next = scanned.data.leakReport;
			if (!next) return;
			report = next;
			onscanned?.(next);
		} finally {
			scanning = false;
		}
	}

	async function download() {
		downloading = true;
		error = null;
		try {
			const downloaded = await tryCatch(
				diagnosticsService.getProfileForEnvironment(LOCAL_DOCKER_ENVIRONMENT_ID, 'goroutineleak')
			);
			if (downloaded.error !== null) {
				error = extractApiErrorMessage(downloaded.error) || m.diagnostics_error_download();
				return;
			}
			downloadBlob(downloaded.data, 'goroutineleak.pprof');
		} finally {
			downloading = false;
		}
	}
</script>

<div class="space-y-4">
	<p class="text-sm text-muted-foreground">
		{m.diagnostics_leaks_hint()}
		{m.diagnostics_leaks_limitations()}
	</p>

	<div class="flex flex-wrap items-center gap-3">
		<div
			class={cn(
				'rounded-lg border px-3 py-2 text-sm',
				hasScan && count > 0
					? 'border-destructive/40 bg-destructive/10 text-destructive'
					: 'border-border/70 bg-card/10'
			)}
		>
			{#if !hasScan}
				{m.diagnostics_leaks_not_scanned()}
			{:else if count > 0}
				<span class="inline-flex items-center gap-1.5 font-medium">
					<AlertIcon class="size-4" />
					{count === 1 ? m.diagnostics_leaks_count_one() : m.diagnostics_leaks_count({ count })}
				</span>
			{:else}
				{m.diagnostics_leaks_none()}
			{/if}
			{#if scannedAt}
				<span class="ml-2 text-xs text-muted-foreground">
					{m.diagnostics_leaks_last_scan({ when: formatTime(scannedAt) })}
				</span>
			{/if}
		</div>

		<ArcaneButton
			action="scan"
			customLabel={m.diagnostics_leaks_scan()}
			loading={scanning}
			disabled={scanning || downloading}
			onclick={scan}
		/>
		{#if hasPermission('diagnostics:profile', GLOBAL_SCOPE)}
			<ArcaneButton
				action="base"
				tone="outline"
				icon={DownloadIcon}
				customLabel={m.diagnostics_profile_goroutineleak()}
				loading={downloading}
				disabled={scanning || downloading}
				onclick={download}
			/>
		{/if}
	</div>

	{#if error}
		<div class="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive">
			{error}
		</div>
	{/if}

	{#if profileText}
		<CodeBlock.Root size="sm">
			<CodeBlock.Content code={profileText} class="max-h-96" />
		</CodeBlock.Root>
	{:else if hasScan && count === 0}
		<p class="text-sm text-muted-foreground">{m.diagnostics_leaks_empty()}</p>
	{/if}
</div>
