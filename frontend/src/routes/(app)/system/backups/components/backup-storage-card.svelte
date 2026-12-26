<script lang="ts">
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Skeleton } from '#lib/components/ui/skeleton/index.js';
	import { AlertIcon, ArrowDownIcon, InfoIcon } from '#lib/icons/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { backupStorageStatsQuery } from '#lib/query/backups.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { systemBackupService } from '#lib/services/system-backup-service.js';
	import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';
	import { cn } from '#lib/utils.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import {
		backupDestinationDisplay,
		backupManagementLabel,
		backupStorageMetrics,
		backupStorageTotals
	} from '#lib/utils/backups.js';
	import { actAcrossEnvironments, environmentScope } from '#lib/utils/environments.js';
	import { bytes, formatRelativeTime, instantEpochMilliseconds } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import BackupStorageBar from './backup-storage-bar.svelte';
	import BackupStorageBreakdown from './backup-storage-breakdown.svelte';

	interface Props {
		environments: EnvironmentRef[];
	}

	let { environments }: Props = $props();

	const queryClient = useQueryClient();
	const statsQuery = createQuery(() => ({
		...backupStorageStatsQuery(environments),
		refetchInterval: 60_000
	}));
	const report = $derived(statsQuery.data);
	const failures = $derived(report?.failedEnvironments ?? []);
	const repositories = $derived(report?.byEnvironment.flatMap(({ data }) => data.repositories) ?? []);
	const totals = $derived(backupStorageTotals(repositories));
	const metrics = $derived(backupStorageMetrics(totals));
	function latestBy<T>(items: T[], timestamp: (item: T) => string): T | undefined {
		return items.reduce<T | undefined>((latest, item) => {
			if (
				latest &&
				(instantEpochMilliseconds(timestamp(item)) ?? 0) <= (instantEpochMilliseconds(timestamp(latest)) ?? 0)
			) {
				return latest;
			}
			return item;
		}, undefined);
	}

	const updatedAt = $derived(latestBy(repositories, (repository) => repository.updatedAt)?.updatedAt);
	const lastBackup = $derived(
		latestBy(
			(report?.byEnvironment ?? []).flatMap(({ data }) => (data.lastBackup ? [data.lastBackup] : [])),
			(entry) => entry.createdAt
		)
	);
	const storedPercent = $derived(
		metrics.totalBytes > 0 ? Math.round((metrics.storedBytes / metrics.totalBytes) * 100) : 0
	);
	let refreshing = $state(false);
	let breakdownOpen = $state(false);

	async function refresh() {
		refreshing = true;
		const result = await tryCatch(
			actAcrossEnvironments(environments, (id, config) => systemBackupService.refreshStorageStats(id, config))
		);
		await handleApiResultWithCallbacks({
			result,
			message: m.common_refresh_failed({ resource: m.backup_storage() }),
			setLoadingState: (value) => (refreshing = value)
		});
		await queryClient.invalidateQueries({
			queryKey: queryKeys.systemBackups.storageStats(environmentScope(environments))
		});
	}
</script>

{#snippet stat(label: string, value: string, detail: string, swatch?: string)}
	<div class="min-w-0 @2xl:px-4 @2xl:first:pl-0">
		<dt class="flex items-center gap-1.5 text-xs text-muted-foreground">
			{#if swatch}
				<span class={cn('size-2.5 shrink-0 rounded-full', swatch)}></span>
			{/if}
			<span class="truncate">{label}</span>
		</dt>
		<dd class="mt-0.5 truncate text-base font-semibold tabular-nums">{value}</dd>
		<dd class="truncate text-xs text-muted-foreground">{detail}</dd>
	</div>
{/snippet}

<section
	class="@container overflow-hidden rounded-xl border border-border/70 bg-card/10"
	data-testid="backup-storage-card"
>
	<div class="p-4 @lg:px-5 @lg:pt-5">
		<div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-2">
			<h2 class="text-sm font-semibold">{m.backup_storage()}</h2>
			<div class="flex shrink-0 items-center gap-2">
				{#if updatedAt}
					<span class="hidden text-xs text-muted-foreground @lg:inline">
						{m.updated_time({ time: formatRelativeTime(updatedAt) })}
					</span>
				{/if}
				{#if report && (repositories.length > 0 || failures.length > 0)}
					<button
						type="button"
						class="pressable rounded-sm text-xs-plus font-medium text-primary-text hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
						onclick={() => (breakdownOpen = true)}
						data-testid="backup-storage-breakdown"
					>
						{m.view_breakdown()}
					</button>
				{/if}
				<ArcaneButton
					action="refresh"
					size="icon"
					loading={refreshing}
					disabled={environments.length === 0}
					onclick={refresh}
					class="size-8"
					data-testid="backup-storage-refresh"
				/>
			</div>
		</div>

		{#if statsQuery.isPending}
			<Skeleton class="mt-4 h-7 w-40" />
			<Skeleton class="mt-3 h-3 w-full" />
			<Skeleton class="mt-4 h-14 w-full" />
		{:else if statsQuery.isError}
			<div class="mt-4 flex items-start gap-2 text-sm text-muted-foreground">
				<AlertIcon class="mt-0.5 size-4 shrink-0 text-warning" />
				<div class="min-w-0">
					<p class="text-foreground">{m.storage_figures_unavailable()}</p>
					<p class="break-words">{extractApiErrorMessage(statsQuery.error)}</p>
				</div>
			</div>
		{:else if repositories.length === 0}
			<div class="mt-4 mb-3 flex items-baseline gap-2.5">
				<span class="text-3xl leading-none font-semibold text-muted-foreground">–</span>
				<span class="text-sm text-muted-foreground">{m.no_storage_figures_yet()}</span>
			</div>
			<BackupStorageBar segments={metrics} />
			<p class="mt-3 flex items-start gap-2 text-sm text-muted-foreground">
				<InfoIcon class="mt-0.5 size-4 shrink-0" />
				{m.storage_figures_recorded_after_backup()}
			</p>
		{:else}
			<div class="mt-4 mb-3 flex flex-wrap items-baseline gap-x-2.5 gap-y-1.5">
				<span class="text-2xl leading-none font-semibold tracking-tight tabular-nums @lg:text-3xl">
					{bytes.format(metrics.storedBytes)}
				</span>
				<span class="text-sm text-muted-foreground">
					{m.stored_of_backed_up({ total: bytes.format(metrics.totalBytes) ?? '-' })}
				</span>
				{#if metrics.totalBytes > metrics.storedBytes}
					<Badge variant="green" size="sm" class="self-center @lg:ml-auto">
						<ArrowDownIcon />
						{m.size_saved({ size: bytes.format(metrics.totalBytes - metrics.storedBytes) ?? '-' })}
					</Badge>
				{/if}
			</div>
			<BackupStorageBar segments={metrics} />
			<dl class="mt-4 grid grid-cols-2 gap-x-4 gap-y-3 @2xl:grid-cols-5 @2xl:gap-0 @2xl:divide-x @2xl:divide-border/60">
				{@render stat(
					m.stored(),
					bytes.format(metrics.storedBytes) ?? '-',
					m.percent_of_backed_up({ percent: storedPercent }),
					'bg-primary'
				)}
				{@render stat(
					m.compression(),
					m.ratio_times({ ratio: metrics.compressionRatio.toFixed(2) }),
					m.size_saved({ size: bytes.format(metrics.compressionBytes) ?? '-' }),
					'bg-saved-hatch'
				)}
				{@render stat(
					m.deduplication(),
					m.ratio_times({ ratio: metrics.deduplicationRatio.toFixed(2) }),
					m.size_saved({ size: bytes.format(metrics.deduplicationBytes) ?? '-' }),
					'bg-deduplicated-hatch'
				)}
				{@render stat(
					m.snapshots(),
					totals.snapshotCount.toLocaleString(),
					repositories.length === 1
						? m.in_repository_count_one()
						: m.in_repository_count({ count: repositories.length.toLocaleString() })
				)}
				{@render stat(
					m.last_backup(),
					lastBackup ? formatRelativeTime(lastBackup.createdAt) : m.common_never(),
					lastBackup ? `${backupManagementLabel(lastBackup.type)} · ${backupDestinationDisplay(lastBackup)}` : ''
				)}
			</dl>
		{/if}
	</div>

	{#if failures.length > 0}
		<p class="flex items-center gap-1.5 px-4 pb-4 text-xs-plus text-warning @lg:px-5">
			<AlertIcon class="size-3.5 shrink-0" />
			<span class="truncate">
				{failures.length === 1
					? m.environments_not_reporting_one()
					: m.environments_not_reporting({ count: failures.length })}
			</span>
		</p>
	{/if}
</section>

<BackupStorageBreakdown
	bind:open={breakdownOpen}
	environments={report?.byEnvironment ?? []}
	{failures}
	{updatedAt}
	{refreshing}
	onRefresh={refresh}
/>
