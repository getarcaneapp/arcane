<script lang="ts">
	import { refreshAll } from '$app/navigation';
	import type { UpgradeJob, UpgradeJobResult, VersionInfo } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as Dialog from '@getarcaneapp/ui/dialog';
	import { IsMobile } from '@getarcaneapp/ui/hooks/is-mobile';
	import { Spinner } from '@getarcaneapp/ui/spinner';
	import { cn } from '@getarcaneapp/ui/utils';
	import { createQueries, createQuery } from '@tanstack/svelte-query';
	import type { Attachment } from 'svelte/attachments';
	import { slide } from 'svelte/transition';

	import MarkdownContent from '#lib/components/markdown-content.svelte';
	import { SuccessIcon, AlertIcon, ArrowRightIcon, CloseIcon, ExternalLinkIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { releaseNotesQuery, upgradeAvailableQuery, upgradeVersionInfoQuery } from '#lib/query/system.js';
	import { APIError } from '#lib/services/api-service.js';
	import systemUpgradeService from '#lib/services/api/system-upgrade-service.js';
	import { clientStream } from '#lib/stores/client-stream.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import { MANAGER_ENVIRONMENT_ID, isActiveUpgradeJob, upgradeJobStore } from '#lib/stores/upgrade-job.store.svelte.js';
	import { versionStore } from '#lib/stores/version.store.svelte.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { isEnvironmentOnline } from '#lib/utils/docker.js';
	import { formatRelativeTime, nowInstantString } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import UpdateAllElapsed from './update-all-elapsed.svelte';
	import { updateAllLayout } from './update-all-layout';
	import UpdateAllLayoutMenu from './update-all-layout-menu.svelte';
	import UpdateAllList from './update-all-list.svelte';
	import UpdateAllLog from './update-all-log.svelte';
	import { upgradeStageLabels, upgradeStatusDisplay } from './upgrade-job';
	import UpgradeJobDetail from './upgrade-job-detail.svelte';
	import UpgradeQueueRow from './upgrade-queue-row.svelte';
	import VersionUpdateSummary from './version-update-summary.svelte';

	// open has no $bindable fallback: upstream binds can start out undefined, and
	// binding undefined to a $bindable with a fallback throws props_invalid_value.
	let {
		open = $bindable(undefined),
		versionInformation,
		canConfirm = true,
		debugDemo = false,
		onFinished
	}: {
		open?: boolean;
		versionInformation?: VersionInfo;
		canConfirm?: boolean;
		/** Dev-only: run a scripted fake set of environments instead of calling the API. */
		debugDemo?: boolean;
		onFinished?: () => void | Promise<void>;
	} = $props();

	let jobId = $state<string | null>(null);
	let starting = $state(false);
	let demoJob = $state<UpgradeJob | null>(null);
	let demoReconnecting = $state(false);
	const narrow = new IsMobile({ honorLayoutMode: false });
	let logsExpanded = $state(false);
	let pinnedId = $state<string | null>(null);
	let foldToggles = $state.raw<Record<string, boolean>>({});
	let startAttempt = 0;

	const job = $derived.by(() => {
		if (debugDemo) return demoJob;
		const current = upgradeJobStore.job;
		return current && current.id === jobId ? current : null;
	});

	const phase = $derived.by(() => {
		if (debugDemo) {
			if (!demoJob) return 'confirm';
			return isActiveUpgradeJob(demoJob) ? 'running' : 'finished';
		}
		if (!jobId) return starting ? 'running' : 'confirm';
		return !job || isActiveUpgradeJob(job) ? 'running' : 'finished';
	});

	const reconnecting = $derived(
		debugDemo ? demoReconnecting : job?.status === 'pending_restart' && !clientStream.streamConnected
	);

	function resetState() {
		startAttempt++;
		jobId = null;
		starting = false;
		demoJob = null;
		demoReconnecting = false;
		pinnedId = null;
		logsExpanded = false;
		foldToggles = {};
	}

	function followJob(next: UpgradeJob) {
		upgradeJobStore.follow(next);
		jobId = next.id;
		starting = false;
	}

	// Reopening the dialog picks up an update that is still running on the backend.
	async function restoreActiveJob() {
		const attempt = ++startAttempt;
		starting = true;
		const current = await upgradeJobStore.load();
		if (attempt !== startAttempt) return;
		if (isActiveUpgradeJob(current)) {
			followJob(current);
			return;
		}
		starting = false;
	}

	// Dialog.Content only exists while the dialog is open, so this runs once per
	// opening and its cleanup once per close.
	const observeUpdate: Attachment = () => {
		if (debugDemo) return () => resetState();
		const stopWatching = upgradeJobStore.watch();
		void restoreActiveJob();
		return () => {
			stopWatching();
			resetState();
		};
	};

	async function handleConfirm(environmentIds: string[] = planEnvironments.map(({ env }) => env.id)) {
		if (!debugDemo && environmentIds.length === 0) return;
		const attempt = ++startAttempt;
		starting = true;

		if (debugDemo) {
			void runDebugDemo();
			return;
		}

		const startResult = await tryCatch(systemUpgradeService.startUpgradeJob(environmentIds));
		let next = startResult.data;
		// The backend refuses a second job while one is active (409). Adopt that job
		// and follow it instead of failing; never retry the POST.
		if (startResult.error instanceof APIError && startResult.error.status === 409) {
			const active = await upgradeJobStore.load();
			if (isActiveUpgradeJob(active)) next = active;
		}
		// The dialog closed (or was re-confirmed) while the request was in flight.
		if (attempt !== startAttempt) return;

		if (!next) {
			await handleApiResultWithCallbacks({ result: startResult, message: m.environments_update_all_trigger_failed() });
			if (attempt === startAttempt) starting = false;
			return;
		}

		followJob(next);
	}

	async function handleClose() {
		const attempt = ++startAttempt;
		if (job && !debugDemo) await tryCatch(refreshAll());
		if (attempt !== startAttempt) return;
		resetState();
		open = false;
		await onFinished?.();
	}

	const releaseUrl = $derived(versionInformation?.releaseUrl ?? '');
	const notesQuery = createQuery(() => ({
		...releaseNotesQuery(MANAGER_ENVIRONMENT_ID, releaseUrl),
		enabled: !!open && !!releaseUrl
	}));
	const releasedAgo = $derived.by(() => {
		const at = versionInformation?.releasedAt;
		return at ? formatRelativeTime(at) : '';
	});

	const exactReleaseTagPattern = /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+.*)?$/;

	function parseSemver(raw: string): { major: number; minor: number; patch: number; prerelease: string[] } | null {
		const match = exactReleaseTagPattern.exec(raw.trim());
		if (!match) return null;
		return {
			major: Number(match[1]),
			minor: Number(match[2]),
			patch: Number(match[3]),
			prerelease: match[4] ? match[4].split('.') : []
		};
	}

	function compareSemver(a: string, b: string): number | null {
		const parsedA = parseSemver(a);
		const parsedB = parseSemver(b);
		if (!parsedA || !parsedB) return null;

		if (parsedA.major !== parsedB.major) return parsedA.major - parsedB.major;
		if (parsedA.minor !== parsedB.minor) return parsedA.minor - parsedB.minor;
		if (parsedA.patch !== parsedB.patch) return parsedA.patch - parsedB.patch;

		const preA = parsedA.prerelease;
		const preB = parsedB.prerelease;
		if (preA.length === 0 && preB.length === 0) return 0;
		if (preA.length === 0) return 1;
		if (preB.length === 0) return -1;

		const len = Math.max(preA.length, preB.length);
		for (let i = 0; i < len; i++) {
			const idA = preA[i];
			const idB = preB[i];
			if (idA === undefined) return -1;
			if (idB === undefined) return 1;
			if (idA === idB) continue;

			const numA = /^\d+$/.test(idA);
			const numB = /^\d+$/.test(idB);
			if (numA && numB) return Number(idA) - Number(idB);
			if (numA) return -1;
			if (numB) return 1;
			return idA < idB ? -1 : 1;
		}
		return 0;
	}

	function resolvePlannedUpdate(version: VersionInfo | undefined): { targetVersion: string } | null {
		if (!version) return null;

		const currentTag = version.currentTag?.trim() ?? '';
		const currentVersion = version.currentVersion?.trim() ?? '';
		const currentDigest = version.currentDigest?.trim() ?? '';
		const agentNewestVersion = version.newestVersion?.trim() ?? '';
		const managerNewestVersion = (versionInformation ?? versionStore.current)?.newestVersion?.trim() ?? '';
		// Mirror types/version.go AlreadyOnNewest: mutable channel tags (e.g. :next, :latest)
		// and digest-pinned refs track digests, while exact release tags move to the manager's newest version.
		const tracksReleaseTag = !version.digestPinned && exactReleaseTagPattern.test(currentTag || currentVersion);

		const acceptsManagerVersion = currentTag !== '' || currentDigest !== '' || !managerNewestVersion.includes('-');
		const releaseCandidate =
			tracksReleaseTag && acceptsManagerVersion ? managerNewestVersion || agentNewestVersion : agentNewestVersion;
		const currentRelease = parseSemver(currentVersion) ? currentVersion : currentTag;
		const releaseCmp = releaseCandidate ? compareSemver(releaseCandidate, currentRelease) : null;
		const hasReleaseUpdate = tracksReleaseTag && releaseCmp !== null && releaseCmp > 0;

		const newestDigest = version.newestDigest?.trim() ?? '';
		const hasDigestUpdate = currentDigest !== '' && newestDigest !== '' && currentDigest !== newestDigest;

		if (!version.updateAvailable && !hasReleaseUpdate && !hasDigestUpdate) {
			return null;
		}

		let targetVersion = '';
		if (hasReleaseUpdate) {
			targetVersion = releaseCandidate;
		} else if (agentNewestVersion && agentNewestVersion.replace(/^v/, '') !== currentVersion.replace(/^v/, '')) {
			targetVersion = agentNewestVersion;
		}

		return { targetVersion };
	}

	const planOpen = $derived(foldToggles['plan'] ?? false);
	const onlineEnvironments = $derived(
		environmentStore.available.filter(
			(env) =>
				env.enabled &&
				(env.id === MANAGER_ENVIRONMENT_ID || isEnvironmentOnline(env)) &&
				(!canConfirm || hasPermission('system:upgrade', env.id))
		)
	);
	const versionQueries = createQueries(() => ({
		queries: onlineEnvironments.map((env) => ({
			...upgradeVersionInfoQuery(env.id),
			enabled: !!open,
			staleTime: 5 * 60_000,
			retry: false
		})),
		combine: (results) => ({
			versions: results.map((result) => result.data),
			isPending: results.some((result) => result.isPending),
			isFetching: results.some((result) => result.isFetching),
			failedIndices: results.flatMap((result, index) => (result.isError && !result.data ? [index] : [])),
			refetchFailed: () =>
				Promise.all(results.filter((result) => result.isError && !result.data).map((result) => result.refetch()))
		})
	}));
	const checkManager = $derived(!!open && !debugDemo && hasPermission('system:read', MANAGER_ENVIRONMENT_ID));
	const managerCheck = createQuery(() => ({
		...upgradeAvailableQuery(),
		enabled: checkManager,
		staleTime: 0
	}));
	const checkingManager = $derived(checkManager && (managerCheck.isPending || managerCheck.isFetching));
	const managerUpdatesManually = $derived(
		!debugDemo &&
			(!checkManager ||
				checkingManager ||
				managerCheck.isError ||
				!managerCheck.data?.canUpgrade ||
				managerCheck.data.error)
	);
	const managerMessage = $derived.by(() => {
		if (!checkManager || checkingManager) return '';
		if (managerCheck.isError) return extractApiErrorMessage(managerCheck.error);
		return managerUpdatesManually ? managerCheck.data?.message : m.manager_updates_last();
	});
	const planUpdates = $derived(
		onlineEnvironments.flatMap((env, index) => {
			const version = versionQueries.versions[index];
			const planned = resolvePlannedUpdate(version);
			return version && planned ? [{ env, version, targetVersion: planned.targetVersion }] : [];
		})
	);
	const checkingPlan = $derived(
		versionQueries.isPending || (checkingManager && planUpdates.some(({ env }) => env.id === MANAGER_ENVIRONMENT_ID))
	);
	const planEnvironments = $derived([
		...planUpdates.filter(({ env }) => env.id !== MANAGER_ENVIRONMENT_ID),
		...planUpdates.filter(({ env }) => env.id === MANAGER_ENVIRONMENT_ID && !managerUpdatesManually)
	]);
	const failedPlanEnvironments = $derived(
		versionQueries.failedIndices
			.map((index) => onlineEnvironments[index])
			.filter(
				(env): env is NonNullable<typeof env> => !!env && (env.id !== MANAGER_ENVIRONMENT_ID || !managerUpdatesManually)
			)
	);

	const results = $derived(job?.results ?? []);
	const managerResult = $derived(results.find((r) => r.environmentId === MANAGER_ENVIRONMENT_ID));
	const totalCount = $derived(results.length);
	const outcomeCounts = $derived({
		updated: results.filter((r) => r.status === 'updated').length,
		current: results.filter((r) => r.status === 'up_to_date').length,
		failed: results.filter((r) => r.status === 'failed').length,
		unconfirmed: results.filter((r) => r.status === 'triggered').length
	});
	const versionChange = $derived.by(() => {
		const from = job?.managerVersionAtStart?.trim() ?? '';
		const to = job?.managerTargetVersion?.trim() ?? '';
		return from && to && from !== to ? `${from} → ${to}` : '';
	});
	const hasIssues = $derived(outcomeCounts.failed > 0 || outcomeCounts.unconfirmed > 0);
	const failed = $derived(job?.status === 'failed' || hasIssues);

	const layout = $derived(updateAllLayout.current);
	const title = $derived.by(() => {
		if (phase === 'confirm') return m.environments_update_all_title();
		if (phase === 'finished') {
			if (job?.status === 'failed') return m.environments_update_all_failed();
			return hasIssues ? m.environments_update_all_finished_with_issues() : m.environments_update_all_completed();
		}
		if (layout !== 'classic' && versionChange) {
			const version = job?.managerTargetVersion ?? '';
			return totalCount === 1
				? m.updating_agents_to_version_one({ version })
				: m.updating_agents_to_version({ count: totalCount, version });
		}
		return m.environments_update_all_in_progress();
	});

	const orderedResults = $derived([
		...results.filter((r) => r.environmentId !== MANAGER_ENVIRONMENT_ID),
		...(managerResult ? [managerResult] : [])
	]);
	const failedIds = $derived(
		results
			.filter((r) => r.status === 'failed' && (r.environmentId !== MANAGER_ENVIRONMENT_ID || !managerUpdatesManually))
			.map((r) => r.environmentId)
	);
	const doneFoldable = $derived(outcomeCounts.updated + outcomeCounts.current < totalCount);
	const queueGroups = $derived([
		{
			key: 'failed',
			label: m.environments_update_all_legend_failed,
			foldable: false,
			open: true,
			results: orderedResults.filter((r) => r.status === 'failed')
		},
		{
			key: 'updating',
			label: m.environments_update_all_legend_updating,
			foldable: false,
			open: true,
			results: orderedResults.filter((r) => r.status === 'updating')
		},
		{
			key: 'queued',
			label: m.environments_update_all_legend_queued,
			foldable: true,
			open: foldToggles['queued'] ?? totalCount <= 5,
			results: orderedResults.filter((r) => r.status === 'pending')
		},
		{
			key: 'skipped',
			label: m.environments_update_all_legend_skipped,
			foldable: false,
			open: true,
			results: orderedResults.filter((r) => r.status === 'skipped_offline' || r.status === 'triggered')
		},
		{
			key: 'done',
			label: m.environments_update_all_legend_done,
			foldable: doneFoldable,
			open: foldToggles['done'] ?? (!doneFoldable || outcomeCounts.updated + outcomeCounts.current <= 5),
			results: orderedResults.filter((r) => r.status === 'updated' || r.status === 'up_to_date')
		}
	]);
	const selectedResult = $derived(
		results.find((r) => r.environmentId === pinnedId) ??
			orderedResults.find((r) => r.status === (phase === 'finished' ? 'failed' : 'updating')) ??
			orderedResults[0]
	);

	function toggleLogs() {
		pinnedId = selectedResult?.environmentId ?? null;
		logsExpanded = !logsExpanded;
	}

	async function runDebugDemo() {
		const attempt = startAttempt;
		const live = () => attempt === startAttempt && isActiveUpgradeJob(demoJob);
		const pause = async (ms: number) => {
			await new Promise((resolve) => setTimeout(resolve, ms));
			return live();
		};
		const targetVersion = 'v0.9.2';
		const enterStage = (row: UpgradeJobResult, stage: NonNullable<UpgradeJobResult['stage']>, percent: number) => {
			row.stage = stage;
			row.stageStartedAt = nowInstantString();
			row.percent = percent;
			const manager = row.environmentId === MANAGER_ENVIRONMENT_ID;
			const message =
				stage === 'reconnecting' && manager
					? m.environments_update_all_stage_manager_restart()
					: upgradeStageLabels[stage]();
			let context = '';
			if (stage === 'checking') context = ` version=${row.fromVersion}`;
			const repository = manager ? 'arcane' : 'arcane-agent';
			if (stage === 'pulling') context = ` image=ghcr.io/getarcaneapp/${repository}:${targetVersion}`;
			if (stage === 'upgrading') context = ` version=${targetVersion}`;
			const prefix = `time=${row.stageStartedAt} level=INFO msg=`;
			const lines = [`${prefix}${JSON.stringify(message)}${context}`];
			if (stage === 'upgrading') {
				lines.push(
					`${prefix}${JSON.stringify(m.preserving_volume())} volume=${repository}-data destination=/app/data`,
					`${prefix}${JSON.stringify(m.preserving_bind_mount())} destination=/var/run/docker.sock`,
					`${prefix}${JSON.stringify(m.preserving_network())} network=arcane_default`
				);
			}
			row.logs = [...(row.logs ?? []), ...lines];
		};
		// Enough environments (10) to exercise the scrolling list (#3655).
		const demo: Array<{ name: string; outcome: UpgradeJobResult['status']; to: string; error?: string }> = [
			{ name: 'Local Docker', outcome: 'updated', to: targetVersion },
			{ name: 'palladium', outcome: 'updated', to: targetVersion },
			{ name: 'naswidc1.ofkm.us', outcome: 'up_to_date', to: 'v0.9.1' },
			{ name: 'ofkm-cloud', outcome: 'skipped_offline', to: '' },
			{ name: 'parquetide', outcome: 'failed', to: '', error: 'dial tcp 10.0.0.9:3552: connect: connection refused' },
			{ name: 'edge-nuc-01', outcome: 'updated', to: targetVersion },
			{ name: 'edge-nuc-02', outcome: 'updated', to: targetVersion },
			{ name: 'hetzner-fsn1', outcome: 'triggered', to: targetVersion },
			{ name: 'homelab-pi5', outcome: 'up_to_date', to: 'v0.9.1' },
			{ name: 'staging.ofkm.us', outcome: 'updated', to: targetVersion }
		];

		demoJob = {
			id: 'demo',
			status: 'running',
			createdAt: nowInstantString(),
			userId: 'demo',
			username: 'demo',
			managerVersionAtStart: 'v0.9.1',
			managerDigestAtStart: '',
			managerTargetVersion: targetVersion,
			results: demo.map((entry, index) => ({
				environmentId: index === 0 ? MANAGER_ENVIRONMENT_ID : `demo-${index}`,
				environmentName: entry.name,
				status: 'pending',
				fromVersion: 'v0.9.1',
				percent: 0
			}))
		};
		starting = false;

		// Remotes in batches of the parallel upgrade setting, manager last — the real processing order.
		const runRow = async (index: number, entry: (typeof demo)[number]) => {
			const row = demoJob?.results?.[index];
			if (!live() || !row) return false;
			row.status = 'updating';
			enterStage(row, 'checking', 5);
			if (!(await pause(700))) return false;
			if (entry.outcome !== 'up_to_date' && entry.outcome !== 'skipped_offline') {
				enterStage(row, 'pulling', 30);
				if (!(await pause(700))) return false;
				enterStage(row, 'upgrading', 70);
				if (!(await pause(700))) return false;
				enterStage(row, 'reconnecting', 90);
				if (index === 1 && !(await pause(5000))) return false;
				// The manager restart is the one moment the reconnecting banner shows.
				if (index === 0 && demoJob) {
					demoJob.status = 'pending_restart';
					demoReconnecting = true;
					if (!(await pause(3000))) return false;
					demoReconnecting = false;
				}
				enterStage(row, 'verifying', 95);
				if (!(await pause(700))) return false;
			}
			row.status = entry.outcome;
			row.stage = undefined;
			row.stageStartedAt = undefined;
			row.percent = 100;
			row.toVersion = entry.to;
			if (entry.error) row.error = entry.error;
			const level = entry.error ? 'ERROR' : 'INFO';
			const outcome = upgradeStatusDisplay[entry.outcome].label();
			const detail = entry.error ? ` error=${JSON.stringify(entry.error)}` : '';
			row.logs = [
				...(row.logs ?? []),
				`time=${nowInstantString()} level=${level} msg=${JSON.stringify(outcome)}${detail}`
			];
			return true;
		};
		const parallelAgents = Number(settingsStore.current?.upgradeMaxParallelAgents) || 4;
		const remotes = [...demo.entries()].slice(1);
		for (let start = 0; start < remotes.length; start += parallelAgents) {
			const batch = remotes.slice(start, start + parallelAgents).map(([index, entry]) => runRow(index, entry));
			if ((await Promise.all(batch)).includes(false)) return;
		}
		if (!demo[0] || !(await runRow(0, demo[0]))) return;

		if (!live() || !demoJob) return;
		demoJob.status = 'completed';
		demoJob.completedAt = nowInstantString();
	}
</script>

<Dialog.Root
	{open}
	onOpenChange={(next) => {
		if (next || phase === 'confirm') open = next;
		else void handleClose();
	}}
>
	<Dialog.Content
		{@attach observeUpdate}
		sectioned
		showCloseButton={phase === 'confirm'}
		class={cn(
			'flex max-h-(--max-height-dscreen-90) flex-col overflow-hidden sm:max-w-200',
			phase !== 'confirm' && 'sm:max-w-240',
			logsExpanded && 'sm:max-w-screen-xl'
		)}
	>
		{#if phase === 'confirm'}
			<div class="px-6 py-4">
				<Dialog.Header>
					<div class="space-y-3">
						<Dialog.Title>{title}</Dialog.Title>
						{#if versionInformation}
							<VersionUpdateSummary {versionInformation} {releasedAgo} />
						{/if}
					</div>
				</Dialog.Header>
			</div>

			{#if planEnvironments.length > 0}
				<div class="shrink-0 border-t border-border/60">
					<button
						type="button"
						class="flex w-full items-center gap-3 px-6 py-3 text-left text-sm"
						aria-expanded={planOpen}
						onclick={() => (foldToggles = { ...foldToggles, plan: !planOpen })}
					>
						<span class="font-medium">
							{planEnvironments.length === 1
								? m.all_environments_count_one()
								: m.all_environments_count({ count: planEnvironments.length })}
						</span>
						<ArrowRightIcon
							class={cn('ml-auto size-3.5 text-muted-foreground transition-transform', planOpen && 'rotate-90')}
						/>
					</button>
					{#if planOpen}
						<div class="max-h-56 overflow-y-auto px-6 pb-1" transition:slide={{ duration: 200 }}>
							<table class="w-full text-sm">
								<thead>
									<tr class="text-left text-xs text-muted-foreground">
										<th class="pb-2 font-normal">{m.agent()}</th>
										<th class="pb-2 text-right font-normal">{m.common_version()}</th>
									</tr>
								</thead>
								<tbody>
									{#each planEnvironments as { env, version, targetVersion } (env.id)}
										<tr class="border-t border-border/50">
											<td class="py-2.5">
												<span class="flex items-center gap-1.5">
													<span class="truncate">{env.name}</span>
													{#if env.id === MANAGER_ENVIRONMENT_ID}
														<span class="shrink-0 rounded-xl border px-1 text-3xs text-muted-foreground">
															{m.manager()}
														</span>
													{/if}
												</span>
											</td>
											<td class="py-2.5 text-right text-xs text-muted-foreground tabular-nums">
												{version.displayVersion || version.currentVersion || version.currentTag}
												{#if targetVersion}
													→ {targetVersion}
												{:else if version.newestDigest && version.newestDigest !== version.currentDigest}
													· {(version.currentDigest ?? '').slice(0, 19)} → {version.newestDigest.slice(0, 19)}
												{/if}
											</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					{/if}
				</div>
			{:else if checkingPlan}
				<div class="flex items-center gap-2 border-t border-border/60 px-6 py-3 text-sm text-muted-foreground">
					<Spinner class="size-4" />
					<span>{m.environments_update_all_loading_status()}</span>
				</div>
			{:else if failedPlanEnvironments.length === 0 && !debugDemo && !managerUpdatesManually}
				<div class="border-t border-border/60 px-6 py-3 text-sm text-muted-foreground">
					{m.image_update_up_to_date_desc()}
				</div>
			{/if}

			{#if failedPlanEnvironments.length > 0 && !debugDemo}
				<div
					class="flex items-center justify-between gap-3 border-t border-border/60 px-6 py-3 text-sm text-destructive"
				>
					<div class="flex min-w-0 items-center gap-2">
						<AlertIcon class="size-4 shrink-0" />
						<span class="truncate">
							{m.images_update_check_failed()}: {failedPlanEnvironments.map((env) => env.name).join(', ')}
						</span>
					</div>
					<ArcaneButton
						action="refresh"
						customLabel={m.common_retry()}
						disabled={versionQueries.isFetching}
						onclick={() => void versionQueries.refetchFailed()}
					/>
				</div>
			{/if}

			{#if versionInformation}
				<div class="flex min-h-0 flex-1 flex-col border-t border-border/60">
					<div class="flex items-center justify-between px-6 pt-4 pb-2">
						<h3 class="text-sm font-semibold text-foreground">{m.update_center_whats_new()}</h3>
						{#if releaseUrl}
							<a
								href={releaseUrl}
								target="_blank"
								rel="external noopener noreferrer"
								class="inline-flex items-center gap-1 text-xs text-muted-foreground transition-colors hover:text-foreground"
							>
								{m.update_center_view_full_release()}
								<ExternalLinkIcon class="size-3" />
							</a>
						{/if}
					</div>
					<div class="min-h-0 flex-1 overflow-y-auto px-6 pb-4">
						{#if notesQuery.data}
							<MarkdownContent markdown={notesQuery.data} />
						{:else if notesQuery.isLoading}
							<div class="flex items-center gap-2 text-sm text-muted-foreground">
								<Spinner class="size-3.5" />
								<span>{m.common_loading()}</span>
							</div>
						{:else}
							<p class="text-sm text-muted-foreground italic">{m.update_center_release_notes_unavailable()}</p>
						{/if}
					</div>
				</div>
			{/if}
		{:else}
			<div class="px-6 py-4">
				<Dialog.Header class="flex-row items-center text-left">
					{#if phase === 'finished'}
						{#if failed}
							<AlertIcon class="size-4 shrink-0 text-destructive" />
						{:else}
							<SuccessIcon class="size-4 shrink-0 text-success" />
						{/if}
					{/if}
					<div class="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2">
						<Dialog.Title>{title}</Dialog.Title>
						{#if versionChange && (layout === 'classic' || phase === 'finished')}
							<span class="text-xs text-muted-foreground">{versionChange}</span>
						{/if}
					</div>
					<div class="-my-1 -mr-2 flex shrink-0 items-center gap-2">
						{#if totalCount > 0}<UpdateAllLayoutMenu />{/if}
						<button
							type="button"
							class="flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-muted"
							aria-label={m.common_close()}
							onclick={handleClose}
						>
							<CloseIcon class="size-4 scale-125" />
						</button>
					</div>
				</Dialog.Header>
				{#if totalCount > 0 && layout === 'classic'}
					<div class={cn('mt-4 flex h-1.5 overflow-hidden rounded-full', totalCount <= 40 && 'gap-1')}>
						{#each orderedResults as result (result.environmentId)}
							<div class="flex-1 overflow-hidden rounded-full bg-muted" title={result.environmentName}>
								<div
									class={cn('h-full w-(--segment-width)', upgradeStatusDisplay[result.status].bar)}
									style:--segment-width="{result.status === 'updating' ? result.percent : 100}%"
								></div>
							</div>
						{/each}
					</div>
				{/if}

				{#if phase === 'finished' && job?.error}
					<p class="mt-3 text-sm text-destructive">{job.error}</p>
				{/if}

				{#if reconnecting}
					<div
						class="mt-4 flex items-center gap-2 rounded-lg border border-warning/20 bg-warning/5 px-3 py-2.5 text-sm text-warning"
					>
						<Spinner class="size-4" />
						<div>
							<span>{m.environments_update_all_manager_restarting()}</span>
							<UpdateAllElapsed class="block text-xs" since={managerResult?.stageStartedAt ?? job?.createdAt} />
						</div>
					</div>
				{/if}
			</div>

			{#if totalCount > 0}
				<div
					class={cn(
						'flex min-h-0 flex-col',
						layout !== 'list' && 'border-t border-border/60',
						layout === 'classic' && 'md:flex-row',
						logsExpanded ? 'h-dvh' : 'h-148'
					)}
				>
					{#if layout === 'list'}
						<UpdateAllList
							results={orderedResults}
							selected={selectedResult}
							onselect={(id) => (pinnedId = id)}
							expanded={logsExpanded}
							ontoggle={toggleLogs}
						/>
					{:else if layout === 'log'}
						{#key job?.id}
							<UpdateAllLog results={orderedResults} expanded={logsExpanded} ontoggle={toggleLogs} />
						{/key}
					{:else}
						<!-- Native scroller: ScrollArea's percentage-height viewport resolves to auto
						     under a max-height-only parent, so it never clips (#3655). -->
						<div
							class={cn(
								'shrink-0 overflow-auto border-b border-border/60 p-2 md:w-56 md:border-r md:border-b-0',
								logsExpanded && 'hidden'
							)}
						>
							{#snippet queueRow(result: UpgradeJobResult)}
								<UpgradeQueueRow
									{result}
									selected={result.environmentId === selectedResult?.environmentId}
									onselect={() => (pinnedId = result.environmentId)}
								/>
							{/snippet}
							{#if narrow.current}
								<ul class="flex gap-1">
									{#each orderedResults as result (result.environmentId)}
										{@render queueRow(result)}
									{/each}
								</ul>
							{:else}
								<ul>
									{#each queueGroups as group (group.key)}
										{#if group.results.length > 0}
											<li>
												{#if group.foldable}
													<button
														type="button"
														class="flex w-full items-center justify-between rounded-xl px-2.5 pt-2 pb-1 text-xs text-muted-foreground transition-colors hover:text-foreground"
														aria-expanded={group.open}
														onclick={() => (foldToggles = { ...foldToggles, [group.key]: !group.open })}
													>
														{group.label({ count: group.results.length })}
														<ArrowRightIcon class={cn('size-3.5 transition-transform', group.open && 'rotate-90')} />
													</button>
												{:else}
													<span class="block px-2.5 pt-2 pb-1 text-xs text-muted-foreground tabular-nums">
														{group.label({ count: group.results.length })}
													</span>
												{/if}
												{#if group.open}
													<ul transition:slide={{ duration: 200 }}>
														{#each group.results as result (result.environmentId)}
															{@render queueRow(result)}
														{/each}
													</ul>
												{/if}
											</li>
										{/if}
									{/each}
								</ul>
							{/if}
						</div>
						<div class="flex min-h-0 min-w-0 flex-1 flex-col">
							{#if selectedResult}
								{#key selectedResult.environmentId}
									<UpgradeJobDetail result={selectedResult} expanded={logsExpanded} ontoggle={toggleLogs} />
								{/key}
							{/if}
						</div>
					{/if}
				</div>
			{:else}
				<div class="flex items-center gap-2 border-t border-border/60 px-6 py-4 text-sm text-muted-foreground">
					<Spinner class="size-4" />
					<span>{job ? m.environments_update_all_in_progress() : m.environments_update_all_loading_status()}</span>
				</div>
			{/if}
		{/if}

		{#if phase !== 'running'}
			<Dialog.Footer>
				{#if phase === 'confirm'}
					<p class="text-xs text-muted-foreground sm:mr-auto sm:self-center">
						{managerMessage}
					</p>
					<ArcaneButton action="cancel" tone="outline" onclick={() => (open = false)} />
					{#if canConfirm}
						<ArcaneButton
							action="update"
							customLabel={m.update_all()}
							disabled={!debugDemo && (checkingPlan || planEnvironments.length === 0)}
							onclick={() => handleConfirm()}
						/>
					{/if}
				{:else}
					{#if phase === 'finished' && canConfirm && !debugDemo && failedIds.length > 0}
						<ArcaneButton
							action="refresh"
							customLabel={m.environments_update_all_retry_failed()}
							disabled={starting}
							onclick={() => handleConfirm(failedIds)}
						/>
					{/if}
					<ArcaneButton action="base" customLabel={m.common_close()} onclick={handleClose} />
				{/if}
			</Dialog.Footer>
		{/if}
	</Dialog.Content>
</Dialog.Root>
