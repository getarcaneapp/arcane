<script lang="ts">
	import { ActionButtonGroup, type ActionButton } from '#lib/components/action-button-group/index.js';
	import * as ArcaneTooltip from '#lib/components/arcane-tooltip/index.js';
	import { formatTemperature, getTemperatureTone, temperaturePercent } from '#lib/components/metric-ring.svelte';
	import { Badge, badgeVariants } from '#lib/components/ui/badge/index.js';
	import * as Card from '#lib/components/ui/card/index.js';
	import { Skeleton } from '#lib/components/ui/skeleton/index.js';
	import { CpuIcon, GpuIcon, MemoryStickIcon, ThermometerIcon, VolumesIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { SystemStats } from '#lib/types/system.js';
	import type { DashboardEnvironmentOverview, DashboardLiveStatsStatus } from '#lib/types/ui/dashboard.js';
	import type { VersionInfo } from '#lib/types/version.js';
	import { cn } from '#lib/utils.js';
	import { isEnvironmentOnline } from '#lib/utils/docker.js';

	import {
		formatPercent,
		getActivityMeta,
		getCapacityLabel,
		getCpuMetric,
		getCpuMetricLabel,
		getDiskMetric,
		getAgentConnectionStateLabel,
		getAgentTransportLabel,
		getGpuMetric,
		getGpuMetricLabel,
		getMemoryMetric,
		getRoleBadge,
		getTemperatureLabel,
		getTemperatureMetric,
		shouldLoadEnvironment
	} from '../overview.helpers';
	import EnvironmentUpgradeAction from './environment-upgrade-action.svelte';
	import MetricTile from './metric-tile.svelte';

	// These bindings target record entries that start undefined; Svelte rejects a bindable fallback here.
	let {
		overview,
		systemStats,
		liveStatsStatus,
		countsLoading,
		attentionCount,
		menuButtons,
		debugUpgrade = false,
		debugVersionInfo,
		canUpgrade,
		upgradeOpen = $bindable(undefined),
		upgradeLoading = $bindable(undefined),
		onRefreshRequested
	}: {
		overview: DashboardEnvironmentOverview;
		systemStats: SystemStats | null;
		liveStatsStatus: DashboardLiveStatsStatus;
		countsLoading: boolean;
		attentionCount: number;
		menuButtons: ActionButton[];
		debugUpgrade?: boolean;
		debugVersionInfo: VersionInfo;
		canUpgrade: boolean;
		upgradeOpen?: boolean;
		upgradeLoading?: boolean;
		onRefreshRequested: () => void | Promise<void>;
	} = $props();

	const environment = $derived(overview.environment);
	const roleBadge = $derived(getRoleBadge(environment));
	const activity = $derived(getActivityMeta(environment));
	const versionInfo = $derived(overview.versionInfo ?? (debugUpgrade ? debugVersionInfo : null));
	const newestVersionLabel = $derived(versionInfo?.newestVersion ?? versionInfo?.newestDigest?.slice(0, 12));
	const cpuMetric = $derived(getCpuMetric(systemStats));
	const memoryMetric = $derived(getMemoryMetric(systemStats));
	const diskMetric = $derived(getDiskMetric(systemStats));
	const gpuMetric = $derived(getGpuMetric(systemStats));
	const temperatureMetric = $derived(getTemperatureMetric(systemStats));
	const tileCount = $derived(3 + Number(gpuMetric !== null) + Number(temperatureMetric !== null));
</script>

<Card.Root variant="embedded" class="@container overflow-hidden">
	<Card.Content>
		<div class="flex flex-col gap-3">
			<div class="flex flex-col gap-3 border-b border-border/60 pb-4 sm:flex-row sm:items-start sm:justify-between">
				<div class="min-w-0 space-y-2">
					<div class="flex min-w-0 flex-wrap items-center gap-2">
						<div class="max-w-full min-w-0 text-base font-semibold tracking-tight break-words">{environment.name}</div>
						<Badge variant={roleBadge.variant} size="sm">{roleBadge.text}</Badge>
						{#if overview.podCount !== undefined}
							<Badge variant="purple" size="sm">{m.podman()}</Badge>
						{/if}
						{#if versionInfo}
							<div class="flex items-center">
								{#if versionInfo.updateAvailable || debugUpgrade}
									<ArcaneTooltip.Root>
										<ArcaneTooltip.Trigger
											class={cn(badgeVariants({ variant: 'gray', size: 'sm' }), 'hover:text-foreground')}
										>
											{versionInfo.displayVersion ||
												versionInfo.currentTag ||
												versionInfo.currentVersion ||
												m.common_unknown()}
											<span class="ml-1.5 inline-flex size-1.5 rounded-full bg-warning"></span>
										</ArcaneTooltip.Trigger>
										<ArcaneTooltip.Content>
											<div class="flex flex-col items-start gap-2">
												<span>{m.sidebar_update_available()}{#if newestVersionLabel}: {newestVersionLabel}{/if}</span>
												<EnvironmentUpgradeAction
													{environment}
													{versionInfo}
													{canUpgrade}
													debug={debugUpgrade}
													{onRefreshRequested}
													render="trigger"
													bind:open={upgradeOpen}
													bind:upgrading={upgradeLoading}
												/>
											</div>
										</ArcaneTooltip.Content>
									</ArcaneTooltip.Root>
								{:else}
									<Badge variant="gray" size="sm">
										{versionInfo.displayVersion ||
											versionInfo.currentTag ||
											versionInfo.currentVersion ||
											m.common_unknown()}
									</Badge>
								{/if}
							</div>
						{/if}
					</div>

					<div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-muted-foreground">
						{#if environment.id !== '0'}
							<span>{getAgentTransportLabel(environment)}</span>
							<span>{getAgentConnectionStateLabel(environment)}</span>
						{/if}
						<span title={activity.title}>{activity.label}: {activity.value}</span>
					</div>
				</div>

				<div class="flex shrink-0 items-center gap-1 pt-1 sm:pt-0">
					<ActionButtonGroup buttons={menuButtons} size="sm" />
				</div>
			</div>

			{#if shouldLoadEnvironment(environment) || isEnvironmentOnline(environment)}
				{#if countsLoading}
					<Skeleton class="h-4 w-64" />
				{:else}
					<div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-muted-foreground">
						<span>
							<span class="font-semibold text-foreground tabular-nums">
								{overview.containers.runningContainers}/{overview.containers.totalContainers}
							</span>
							{String(m.common_running()).toLowerCase()}
						</span>
						<span>
							<span class="font-semibold text-foreground tabular-nums">{overview.imageUsageCounts.totalImages}</span>
							{String(m.images()).toLowerCase()}
						</span>
						{#if overview.podCount !== undefined}
							<span>
								<span class="font-semibold text-foreground tabular-nums">{overview.podCount}</span>
								{String(m.podman_pods_title()).toLowerCase()}
							</span>
						{/if}
						<span>
							<span class="font-semibold text-foreground tabular-nums">{attentionCount}</span>
							{String(m.needs_attention()).toLowerCase()}
						</span>
					</div>
				{/if}
			{:else}
				<div class="border-t border-border/60 pt-3 text-sm">
					<p class="font-medium">{m.dashboard_all_environment_unavailable_title()}</p>
					<p class="mt-1 text-muted-foreground">{m.dashboard_all_environment_unavailable_description()}</p>
				</div>
			{/if}

			{#if shouldLoadEnvironment(environment)}
				<div class="border-t border-border/60 pt-3">
					{#if liveStatsStatus === 'denied'}
						<p class="px-2.5 text-sm text-muted-foreground">{m.common_access_denied()}</p>
					{:else}
						<div
							class={cn(
								'grid grid-cols-1 gap-1',
								tileCount >= 4 ? 'sm:grid-cols-2 lg:grid-cols-4' : 'sm:grid-cols-3',
								liveStatsStatus === 'stale' && 'opacity-60'
							)}
						>
							{#if liveStatsStatus === 'loading'}
								{#each [1, 2, 3] as tile (tile)}
									<div class="min-w-0 px-2.5 py-2.5">
										<div class="flex items-start justify-between gap-2">
											<Skeleton class="h-3 w-20" />
											<Skeleton class="h-5 w-12" />
										</div>
										<Skeleton class="mt-2 h-3 w-24" />
										<Skeleton class="mt-3 h-1.5 w-full" />
									</div>
								{/each}
							{:else}
								<MetricTile
									title={m.cpu_usage()}
									variant="cpu"
									icon={CpuIcon}
									value={formatPercent(cpuMetric)}
									label={getCpuMetricLabel(systemStats)}
									meterValue={cpuMetric}
								/>
								<MetricTile
									title={m.memory_usage()}
									variant="memory"
									icon={MemoryStickIcon}
									value={formatPercent(memoryMetric)}
									label={getCapacityLabel(systemStats?.memoryUsage, systemStats?.memoryTotal)}
									labelClass="truncate"
									meterValue={memoryMetric}
								/>
								<MetricTile
									title={m.dashboard_meter_disk()}
									variant="disk"
									icon={VolumesIcon}
									value={formatPercent(diskMetric)}
									label={getCapacityLabel(systemStats?.diskUsage, systemStats?.diskTotal)}
									labelClass="truncate"
									meterValue={diskMetric}
								/>
								{#if temperatureMetric !== null}
									<MetricTile
										title={m.temperature()}
										variant="temperature"
										icon={ThermometerIcon}
										value={formatTemperature(temperatureMetric)}
										label={getTemperatureLabel(systemStats)}
										meterValue={temperaturePercent(temperatureMetric)}
										tone={getTemperatureTone(temperatureMetric)}
									/>
								{/if}
								{#if gpuMetric !== null}
									<MetricTile
										title={m.dashboard_meter_gpu()}
										variant="cpu"
										icon={GpuIcon}
										value={formatPercent(gpuMetric)}
										label={getGpuMetricLabel(systemStats)}
										meterValue={gpuMetric}
									/>
								{/if}
							{/if}
						</div>
						{#if liveStatsStatus === 'unavailable'}
							<p class="mt-2 px-2.5 text-xs text-muted-foreground">{m.stats_unavailable()}</p>
						{:else if liveStatsStatus === 'stale'}
							<p class="mt-2 px-2.5 text-xs text-warning-foreground">{m.stats_stale()}</p>
						{/if}
					{/if}
				</div>
			{/if}

			{#if overview.error}
				<div class="rounded-lg border border-destructive/20 bg-destructive/5 px-3 py-2 text-xs text-destructive">
					{m.dashboard_all_summary_unavailable({ error: overview.error })}
				</div>
			{/if}
		</div>
	</Card.Content>
</Card.Root>
