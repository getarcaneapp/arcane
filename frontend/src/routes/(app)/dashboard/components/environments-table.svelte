<script lang="ts" module>
	import type { ActionButton } from '#lib/components/action-button-group/index.js';
	import type { Environment } from '#lib/types/environment.js';
	import type { SystemStats } from '#lib/types/system.js';
	import type { DashboardLiveStatsStatus } from '#lib/types/ui/dashboard.js';
	import type { RiskBand, VulnerabilityScoreStatus } from '#lib/types/vulnerability.js';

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
		risk: { score: number; band: RiskBand; status: VulnerabilityScoreStatus } | null;
		versionText: string | null;
		updateAvailable: boolean;
		menuButtons: ActionButton[];
	}
</script>

<script lang="ts">
	import { resolve } from '$app/paths';

	import { ActionButtonGroup } from '#lib/components/action-button-group/index.js';
	import MetricRing, {
		formatTemperature,
		getTemperatureTone,
		temperaturePercent,
		type MetricRingVariant
	} from '#lib/components/metric-ring.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Skeleton } from '#lib/components/ui/skeleton/index.js';
	import UsageRing from '#lib/components/usage-ring.svelte';
	import { UpdateIcon, VerifiedCheckIcon, type IconType } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { featureStore } from '#lib/stores/features.store.svelte.js';
	import { cn } from '#lib/utils.js';
	import { bytes, formatRelativeTime } from '#lib/utils/formatting.js';
	import { getRiskBandDisplay } from '#lib/utils/vulnerability.js';

	import { getCpuMetric, getDiskMetric, getMemoryMetric, getTemperatureDetails, getTemperatureMetric } from '../overview.helpers';

	let {
		rows,
		getLiveStatsState,
		getLiveStatsStatus
	}: {
		rows: EnvironmentTableRow[];
		getLiveStatsState: (environmentId: string) => { stats: SystemStats | null } | null;
		getLiveStatsStatus: (environment: Environment) => DashboardLiveStatsStatus;
	} = $props();
	const showVulnerabilities = $derived(rows.some((row) => featureStore.isEnabled('vulnerabilityManagement', row.environment.id)));
	const showPods = $derived(rows.some((row) => row.podCount !== null));
	const headCell =
		'h-9 px-3 text-left align-middle text-xs-plus leading-5 font-medium whitespace-nowrap text-muted-foreground first:pl-2 last:pr-2';
	const bodyCell = 'px-3 py-2.5 align-middle first:rounded-l-lg first:pl-2 last:rounded-r-lg last:pr-2';
</script>

{#snippet actionCount(count: number, icon: IconType)}
	{@const Icon = count > 0 ? icon : VerifiedCheckIcon}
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
		{@const band = getRiskBandDisplay(risk.band, risk.status)}
		<a
			href={resolve('/(app)/security')}
			class="inline-flex items-center gap-2 text-sm tabular-nums hover:underline"
			title={band.label}
		>
			<span class="size-2 shrink-0 rounded-full {band.barClass}"></span>
			{risk.status === 'unavailable' ? '–' : risk.score}
		</a>
	{:else}
		<span class="text-xs text-muted-foreground">—</span>
	{/if}
{/snippet}

{#snippet temperatureMetric(value: number | null, status: DashboardLiveStatsStatus, details?: string)}
	{#if status === 'loading'}
		<div class="mx-auto size-11 animate-pulse rounded-full bg-muted"></div>
	{:else if status === 'denied'}
		<span class="text-xs text-muted-foreground" title={m.common_access_denied()}>—</span>
	{:else if value === null || Number.isNaN(value)}
		<span class="text-xs text-muted-foreground" title={status === 'unavailable' ? m.stats_unavailable() : undefined}>—</span>
	{:else}
		{@const title = status === 'stale' ? m.stats_stale() : details}
		<span class={cn('flex justify-center', status === 'stale' && 'opacity-60')}>
			<MetricRing percent={temperaturePercent(value)} variant="temperature" tone={getTemperatureTone(value)} size={44} stroke={3} {title}>
				<span class="text-xs font-medium text-foreground tabular-nums">{formatTemperature(value)}</span>
			</MetricRing>
		</span>
	{/if}
{/snippet}

{#snippet metric(
	value: number | null,
	variant: MetricRingVariant,
	status: DashboardLiveStatsStatus,
	usedBytes?: number,
	totalBytes?: number
)}
	{#if status === 'loading'}
		<div class="mx-auto size-11 animate-pulse rounded-full bg-muted"></div>
	{:else if status === 'denied'}
		<span class="text-xs text-muted-foreground" title={m.common_access_denied()}>—</span>
	{:else if value === null || Number.isNaN(value)}
		<span class="text-xs text-muted-foreground" title={status === 'unavailable' ? m.stats_unavailable() : undefined}>—</span>
	{:else}
		<span
			class={cn('flex justify-center', status === 'stale' && 'opacity-60')}
			title={status === 'stale' ? m.stats_stale() : undefined}
		>
			<UsageRing percent={value} used={usedBytes} total={totalBytes} {variant} />
		</span>
	{/if}
{/snippet}

<div class="overflow-x-auto overflow-y-hidden">
	<table class="w-full border-separate border-spacing-0 text-sm">
		<thead>
			<tr>
				<th class={headCell}>{m.common_name()}</th>
				<th class={headCell}>{m.common_version()}</th>
				<th class={headCell}>{m.common_status()}</th>
				<th class={cn(headCell, 'text-right')}>{m.containers()}</th>
				<th class={cn(headCell, 'text-right')}>{m.images()}</th>
				{#if showPods}<th class={cn(headCell, 'text-right')}>{m.podman_pods_title()}</th>{/if}
				<th class={cn(headCell, 'text-right')}>{m.updates()}</th>
				{#if showVulnerabilities}<th class={cn(headCell, 'text-right')}>{m.risk()}</th>{/if}
				<th class={cn(headCell, 'text-right')}>{m.reclaimable()}</th>
				<th class={cn(headCell, 'text-center')}>{m.temperature()}</th>
				<th class={cn(headCell, 'text-center')}>{m.cpu_usage()}</th>
				<th class={cn(headCell, 'text-center')}>{m.memory_usage()}</th>
				<th class={cn(headCell, 'text-center')}>{m.dashboard_meter_disk()}</th>
				<th class={headCell}></th>
			</tr>
		</thead>
		<tbody>
			{#each rows as row (row.environment.id)}
				{@const stats = getLiveStatsState(row.environment.id)?.stats ?? null}
				{@const statsStatus = getLiveStatsStatus(row.environment)}
				<tr class="*:transition-colors *:duration-150 hover:*:bg-row-hover">
					<td class={bodyCell}>
						<div class="flex min-w-0 items-center gap-2">
							<a class="truncate font-medium hover:underline" href={resolve('/(app)/agents/[id]', { id: row.environment.id })}>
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
					<td class={bodyCell}>
						<span class="flex items-center gap-2">
							<span class={cn('size-2 rounded-full', row.online ? 'bg-success' : 'bg-muted-foreground/40')}></span>
							<span class="text-sm text-muted-foreground">{row.online ? m.common_online() : m.common_offline()}</span>
						</span>
					</td>
					{#if !row.online}
						<td class={bodyCell} colspan={8 + Number(showVulnerabilities) + Number(showPods)}>
							<span class="text-sm text-muted-foreground">
								{row.environment.lastSeen
									? m.offline_last_seen({ time: formatRelativeTime(row.environment.lastSeen) })
									: m.common_offline()}
							</span>
						</td>
					{:else if row.loading}
						<td class={bodyCell} colspan={8 + Number(showVulnerabilities) + Number(showPods)}>
							<Skeleton class="h-4 w-full max-w-md" />
						</td>
					{:else}
						<td class={cn(bodyCell, 'text-right')}><span class="tabular-nums">{row.running}/{row.total}</span></td>
						<td class={cn(bodyCell, 'text-right')}><span class="tabular-nums">{row.images}</span></td>
						{#if showPods}
							<td class={cn(bodyCell, 'text-right')}>
								{#if row.podCount === null}
									<span class="text-xs text-muted-foreground">—</span>
								{:else}
									<span class="tabular-nums">{row.podCount}</span>
								{/if}
							</td>
						{/if}
						<td class={cn(bodyCell, 'text-right')}>{@render actionCount(row.updates, UpdateIcon)}</td>
						{#if showVulnerabilities}
							<td class={cn(bodyCell, 'text-right')}>
								{#if featureStore.isEnabled('vulnerabilityManagement', row.environment.id)}
									{@render riskScore(row.risk)}
								{/if}
							</td>
						{/if}
						<td class={cn(bodyCell, 'text-right')}>
							{#if row.reclaimableLoading}
								<Skeleton class="ml-auto h-4 w-16" />
							{:else if row.reclaimable === null}
								<span class="text-xs text-muted-foreground">—</span>
							{:else}
								<span class="text-sm whitespace-nowrap tabular-nums">{bytes.format(row.reclaimable) ?? '-'}</span>
							{/if}
						</td>
						<td class={cn(bodyCell, 'text-center')}>
							{@render temperatureMetric(getTemperatureMetric(stats), statsStatus, getTemperatureDetails(stats))}
						</td>
						<td class={cn(bodyCell, 'text-center')}>{@render metric(getCpuMetric(stats), 'cpu', statsStatus)}</td>
						<td class={cn(bodyCell, 'text-center')}
							>{@render metric(getMemoryMetric(stats), 'memory', statsStatus, stats?.memoryUsage, stats?.memoryTotal)}</td
						>
						<td class={cn(bodyCell, 'text-center')}
							>{@render metric(getDiskMetric(stats), 'disk', statsStatus, stats?.diskUsage, stats?.diskTotal)}</td
						>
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
