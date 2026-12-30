<script lang="ts" module>
	import type { Environment, RiskOverview, SystemStats } from '@getarcaneapp/types';

	import type { ActionButton } from '#lib/components/action-button-group/index.js';
	import type { DashboardLiveStatsStatus } from '#lib/types/ui/dashboard.js';

	export interface EnvironmentTableRow {
		environment: Environment;
		online: boolean;
		loading: boolean;
		running: number;
		total: number;
		images: number;
		podCount: number | null;
		updates: number;
		reclaimable: number | null;
		reclaimableLoading: boolean;
		risk: { score: number; band: RiskOverview['riskBand']; status: RiskOverview['scoreStatus'] } | null;
		versionText: string | null;
		updateAvailable: boolean;
		menuButtons: ActionButton[];
	}
</script>

<script lang="ts">
	import { resolve } from '$app/paths';
	import { Badge } from '@getarcaneapp/ui/badge';
	import { Skeleton } from '@getarcaneapp/ui/skeleton';
	import { cn } from '@getarcaneapp/ui/utils';

	import { ActionButtonGroup } from '#lib/components/action-button-group/index.js';
	import { UpdateIcon, VerifiedCheckIcon, type IconType } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { featureStore } from '#lib/stores/features.store.svelte.js';
	import {
		getEnvironmentStatusLabel,
		getEnvironmentStatusVariant,
		resolveEnvironmentStatus
	} from '#lib/utils/docker.js';
	import { bytes, formatRelativeTime } from '#lib/utils/formatting.js';
	import { getRiskBandDisplay } from '#lib/utils/vulnerability.js';

	import EnvironmentUsageCell from '../../agents/components/environment-usage-cell.svelte';
	import {
		getCpuMetric,
		getDiskMetric,
		getMemoryMetric,
		getTemperatureDetails,
		getTemperatureMetric
	} from '../overview.helpers';

	let {
		rows,
		columns,
		getLiveStatsState,
		getLiveStatsStatus
	}: {
		rows: EnvironmentTableRow[];
		columns: { id: string; label: string; align: string }[];
		getLiveStatsState: (environmentId: string) => { stats: SystemStats | null } | null;
		getLiveStatsStatus: (environment: Environment) => DashboardLiveStatsStatus;
	} = $props();
	const visible = $derived(new Set(columns.map((column) => column.id)));
	const metricCount = $derived(columns.length - Number(visible.has('version')) - Number(visible.has('status')));
	const headCell =
		'h-9 px-3 text-left align-middle text-xs-plus leading-5 font-medium whitespace-nowrap text-muted-foreground first:pl-2 last:pr-2';
	const bodyCell = 'px-3 py-2.5 align-middle first:rounded-l-lg first:pl-2 last:rounded-r-lg last:pr-2';
</script>

{#snippet actionCount(count: number, icon: IconType)}
	{const Icon = $derived(count > 0 ? icon : VerifiedCheckIcon)}
	<a
		href={resolve('/(app)/updates')}
		class={cn(
			'inline-flex items-center gap-1.5 text-sm tabular-nums transition-colors hover:underline',
			count === 0 ? 'text-muted-foreground' : 'text-update'
		)}
	>
		<Icon class={cn('size-3.5 shrink-0', count === 0 && 'text-success')} />
		{count}
	</a>
{/snippet}

{#snippet riskScore(risk: EnvironmentTableRow['risk'])}
	{#if risk}
		{const band = $derived(getRiskBandDisplay(risk.band, risk.status))}
		<a
			href={resolve('/(app)/security')}
			class="inline-flex items-center gap-2 text-sm tabular-nums hover:underline"
			title={band.label}
		>
			<span class="size-2 shrink-0 rounded-full {band.barClass}"></span>
			{risk.status === 'unavailable' ? '—' : risk.score}
		</a>
	{:else}
		<span class="text-xs text-muted-foreground">—</span>
	{/if}
{/snippet}

<div class="overflow-x-auto overflow-y-hidden">
	<table class="w-full border-separate border-spacing-0 text-sm">
		<thead>
			<tr>
				<th class={headCell}>{m.common_name()}</th>
				{#each columns as column (column.id)}
					<th class={cn(headCell, column.align)}>{column.label}</th>
				{/each}
				<th class={headCell}></th>
			</tr>
		</thead>
		<tbody>
			{#each rows as row (row.environment.id)}
				{const stats = $derived(getLiveStatsState(row.environment.id)?.stats ?? null)}
				{const status = $derived(resolveEnvironmentStatus(row.environment))}
				{const statsStatus = $derived(getLiveStatsStatus(row.environment))}
				<tr class="*:transition-colors *:duration-150 hover:[&>td]:bg-row-hover">
					<td class={bodyCell}>
						<div class="flex min-w-0 items-center gap-2">
							<a
								class="truncate font-medium hover:underline"
								href={resolve('/(app)/agents/[id]', { id: row.environment.id })}
							>
								{row.environment.name}
							</a>
							{#if row.podCount !== null}
								<Badge variant="purple" size="sm">{m.podman()}</Badge>
							{/if}
						</div>
						{#if statsStatus === 'unavailable'}
							<p class="text-xs text-muted-foreground">{m.stats_unavailable()}</p>
						{/if}
					</td>
					{#if visible.has('version')}
						<td class={bodyCell}>
							{#if row.versionText}
								<Badge variant="gray" size="sm">
									{row.versionText}
									{#if row.updateAvailable}
										<span class="ml-1.5 inline-flex h-2 w-2 rounded-full bg-warning"></span>
									{/if}
								</Badge>
							{:else if row.loading}
								<Skeleton class="h-4 w-20" />
							{:else}
								<span class="text-xs text-muted-foreground">—</span>
							{/if}
						</td>
					{/if}
					{#if visible.has('status')}
						<td class={bodyCell}>
							<Badge variant={getEnvironmentStatusVariant(status)} minWidth="20">
								{getEnvironmentStatusLabel(status)}
							</Badge>
						</td>
					{/if}
					{#if metricCount > 0 && !row.online}
						<td class={bodyCell} colspan={metricCount}>
							<span class="text-sm text-muted-foreground">
								{#if !row.environment.lastSeen}
									{getEnvironmentStatusLabel(status)}
								{:else if status === 'offline'}
									{m.offline_last_seen({ time: formatRelativeTime(row.environment.lastSeen, { past: true }) })}
								{:else}
									{getEnvironmentStatusLabel(status)} ·
									{m.last_seen_time({
										time: formatRelativeTime(row.environment.lastSeen, { past: true })
									})}
								{/if}
							</span>
						</td>
					{:else if metricCount > 0 && row.loading}
						<td class={bodyCell} colspan={metricCount}>
							<Skeleton class="h-4 w-full max-w-md" />
						</td>
					{:else}
						{#if visible.has('containers')}
							<td class={cn(bodyCell, 'text-right')}>
								<span class="tabular-nums">{row.running}/{row.total}</span>
							</td>
						{/if}
						{#if visible.has('images')}
							<td class={cn(bodyCell, 'text-right')}>
								<span class="tabular-nums">{row.images}</span>
							</td>
						{/if}
						{#if visible.has('pods')}
							<td class={cn(bodyCell, 'text-right')}>
								{#if row.podCount === null}
									<span class="text-xs text-muted-foreground">—</span>
								{:else}
									<span class="tabular-nums">{row.podCount}</span>
								{/if}
							</td>
						{/if}
						{#if visible.has('updates')}
							<td class={cn(bodyCell, 'text-right')}>
								{@render actionCount(row.updates, UpdateIcon)}
							</td>
						{/if}
						{#if visible.has('risk')}
							<td class={cn(bodyCell, 'text-right')}>
								{#if featureStore.isEnabled('vulnerabilityManagement', row.environment.id)}
									{@render riskScore(row.risk)}
								{/if}
							</td>
						{/if}
						{#if visible.has('reclaimable')}
							<td class={cn(bodyCell, 'text-right')}>
								{#if row.reclaimableLoading}
									<Skeleton class="ml-auto h-4 w-16" />
								{:else if row.reclaimable === null}
									<span class="text-xs text-muted-foreground">—</span>
								{:else}
									<span class="text-sm whitespace-nowrap tabular-nums">{bytes.format(row.reclaimable) ?? '—'}</span>
								{/if}
							</td>
						{/if}
						{#if visible.has('temperature')}
							<td class={cn(bodyCell, 'text-center')}>
								<EnvironmentUsageCell
									percent={getTemperatureMetric(stats)}
									status={statsStatus}
									variant="temperature"
									title={m.temperature()}
									details={getTemperatureDetails(stats)?.split('\n')}
								/>
							</td>
						{/if}
						{#if visible.has('cpu')}
							<td class={cn(bodyCell, 'text-center')}>
								<EnvironmentUsageCell
									percent={getCpuMetric(stats)}
									status={statsStatus}
									variant="cpu"
									title={m.cpu_usage()}
								/>
							</td>
						{/if}
						{#if visible.has('memory')}
							<td class={cn(bodyCell, 'text-center')}>
								<EnvironmentUsageCell
									percent={getMemoryMetric(stats)}
									status={statsStatus}
									variant="memory"
									title={m.memory_usage()}
									usedBytes={stats?.memoryUsage}
									totalBytes={stats?.memoryTotal}
								/>
							</td>
						{/if}
						{#if visible.has('disk')}
							<td class={cn(bodyCell, 'text-center')}>
								<EnvironmentUsageCell
									percent={getDiskMetric(stats)}
									status={statsStatus}
									variant="disk"
									title={m.dashboard_meter_disk()}
									usedBytes={stats?.diskUsage}
									totalBytes={stats?.diskTotal}
									disks={stats?.disks}
								/>
							</td>
						{/if}
					{/if}
					<td class={cn(bodyCell, 'text-right')}>
						<div class="flex items-center justify-end gap-1">
							<ActionButtonGroup buttons={row.menuButtons} size="sm" />
						</div>
					</td>
				</tr>
			{/each}
		</tbody>
	</table>
</div>
