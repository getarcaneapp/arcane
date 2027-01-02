<script lang="ts">
	import type {
		GetHostMetricsRange,
		HostMetricPoint,
		HostMetricsHistory,
		MetricsHistoryResourceMetricPoint,
		ResourceMetricPoint
	} from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { Progress } from '@getarcaneapp/ui/progress';
	import { createQuery } from '@tanstack/svelte-query';

	import { getUsageTone, usagePercent } from '#lib/components/metric-ring.svelte';
	import SegmentToggle from '#lib/components/segment-toggle.svelte';
	import { EmptyState, LoadingState } from '#lib/components/states/index.js';
	import TimeSeriesChart, { type TimeSeries } from '#lib/components/time-series-chart.svelte';
	import {
		ActivityIcon,
		AlertIcon,
		CpuIcon,
		DownloadIcon,
		MemoryStickIcon,
		StatsIcon,
		ThermometerIcon,
		UpdateIcon,
		UploadIcon,
		VolumesIcon,
		type IconType
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import {
		containerMetricsQuery,
		hostMetricsQuery,
		isAgentOutdatedError,
		projectMetricsQuery
	} from '#lib/query/metrics.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import {
		bytes,
		formatDate,
		formatDateTimeShort,
		formatTime,
		instantEpochMilliseconds
	} from '#lib/utils/formatting.js';

	import ProjectMetricsBreakdown from './project-metrics-breakdown.svelte';

	type Target = { kind: 'host' } | { kind: 'container'; containerId: string } | { kind: 'project'; projectId: string };

	interface Chart {
		key: string;
		title: string;
		icon: IconType;
		series: TimeSeries[];
		formatValue: (value: number) => string;
		max?: number;
		bytes?: boolean;
		area?: boolean;
	}

	interface Props {
		environmentId: string;
		target: Target;
	}

	let { environmentId, target }: Props = $props();

	let range = $state<GetHostMetricsRange>('1h');

	const rangeOptions: { value: GetHostMetricsRange; label: string }[] = [
		{ value: '1h', label: m.range_1h() },
		{ value: '6h', label: m.range_6h() },
		{ value: '24h', label: m.range_24h() },
		{ value: '7d', label: m.range_7d() }
	];

	const hostQuery = createQuery(() => ({
		...hostMetricsQuery(environmentId, range),
		enabled: target.kind === 'host'
	}));
	const resourceQuery = createQuery(() => {
		if (target.kind === 'container') {
			return containerMetricsQuery(environmentId, target.containerId, range);
		}
		const projectId = target.kind === 'project' ? target.projectId : '';
		return { ...projectMetricsQuery(environmentId, projectId, range), enabled: target.kind === 'project' };
	});

	const activeQuery = $derived(target.kind === 'host' ? hostQuery : resourceQuery);
	const agentOutdated = $derived(isAgentOutdatedError(activeQuery.error));
	const history = $derived<HostMetricsHistory | MetricsHistoryResourceMetricPoint | undefined>(activeQuery.data);
	const timestamps = $derived((history?.points ?? []).map((point) => instantEpochMilliseconds(point.timestamp) ?? 0));
	const chartWindow = $derived({
		from: instantEpochMilliseconds(history?.from) ?? 0,
		to: instantEpochMilliseconds(history?.to) ?? 0,
		// Allow one missing bucket before breaking the line.
		gapMs: (history?.bucketSeconds ?? 30) * 2 * 1000
	});

	// Axis ticks read 0% / 50% / 100%; small values keep enough decimals to stay distinct (0.25%).
	function formatPercent(value: number) {
		if (Number.isInteger(value) || value >= 10) return `${value.toFixed(0)}%`;
		if (value < 1) return `${Number(value.toFixed(2))}%`;
		return `${value.toFixed(1)}%`;
	}
	const formatRate = (value: number) => m.bytes_per_second({ value: bytes.format(value, { decimalPlaces: 1 }) ?? '' });
	const formatBytes = (value: number) => bytes.format(value, { decimalPlaces: 1 }) ?? '';
	const formatLoad = (value: number) => value.toFixed(2);
	const formatTemp = (value: number) => m.temperature_celsius({ value: value.toFixed(1) });

	function formatAxisTime(ms: number) {
		const instant = Temporal.Instant.fromEpochMilliseconds(ms);
		if (range === '7d') return formatDate(instant, { dateStyle: 'month-day' });
		return formatTime(instant, { includeSeconds: false });
	}

	function formatTooltipTime(ms: number) {
		return formatDateTimeShort(Temporal.Instant.fromEpochMilliseconds(ms));
	}

	function hostCharts(points: HostMetricPoint[]): Chart[] {
		const hasTemperature = points.some(
			(p) => p.cpuTemperature !== undefined || p.memoryTemperature !== undefined || p.diskTemperature !== undefined
		);
		const temperatureSeries: TimeSeries[] = [];
		if (points.some((p) => p.cpuTemperature !== undefined)) {
			temperatureSeries.push({
				key: 'cpu_temp',
				label: m.cpu_temperature(),
				colorClass: 'text-metric-cpu',
				values: points.map((p) => p.cpuTemperature ?? null)
			});
		}
		if (points.some((p) => p.memoryTemperature !== undefined)) {
			temperatureSeries.push({
				key: 'memory_temp',
				label: m.memory_temperature(),
				colorClass: 'text-metric-memory',
				values: points.map((p) => p.memoryTemperature ?? null)
			});
		}
		if (points.some((p) => p.diskTemperature !== undefined)) {
			temperatureSeries.push({
				key: 'disk_temp',
				label: m.disk_temperature(),
				colorClass: 'text-metric-disk',
				values: points.map((p) => p.diskTemperature ?? null)
			});
		}
		const temperatureChart: Chart[] = hasTemperature
			? [
					{
						key: 'temperature',
						title: m.temperature(),
						icon: ThermometerIcon,
						formatValue: formatTemp,
						area: false,
						series: temperatureSeries
					}
				]
			: [];

		return [
			{
				key: 'load',
				title: m.load_average(),
				icon: ActivityIcon,
				formatValue: formatLoad,
				area: false,
				series: [
					{
						key: 'load1',
						label: m.load_average_1m(),
						colorClass: 'text-success',
						values: points.map((p) => p.loadAverage1)
					},
					{
						key: 'load5',
						label: m.load_average_5m(),
						colorClass: 'text-info',
						values: points.map((p) => p.loadAverage5)
					},
					{
						key: 'load15',
						label: m.load_average_15m(),
						colorClass: 'text-warning',
						values: points.map((p) => p.loadAverage15)
					}
				]
			},
			{
				key: 'cpu',
				title: m.cpu_usage(),
				icon: CpuIcon,
				formatValue: formatPercent,
				max: 100,
				series: [
					{ key: 'cpu', label: m.cpu_usage(), colorClass: 'text-metric-cpu', values: points.map((p) => p.cpuPercent) }
				]
			},
			{
				key: 'memory',
				title: m.memory_usage(),
				icon: MemoryStickIcon,
				formatValue: formatPercent,
				max: 100,
				series: [
					{
						key: 'memory',
						label: m.memory_usage(),
						colorClass: 'text-metric-memory',
						values: points.map((p) => p.memoryPercent)
					}
				]
			},
			{
				key: 'disk',
				title: m.dashboard_meter_disk(),
				icon: VolumesIcon,
				formatValue: formatPercent,
				max: 100,
				series: [
					{
						key: 'disk',
						label: m.dashboard_meter_disk(),
						colorClass: 'text-metric-disk',
						values: points.map((p) => p.diskPercent)
					}
				]
			},
			...temperatureChart,
			...networkCharts(points)
		];
	}

	function resourceCharts(points: ResourceMetricPoint[]): Chart[] {
		return [
			{
				key: 'cpu',
				title: m.cpu_usage(),
				icon: CpuIcon,
				formatValue: formatPercent,
				series: [
					{ key: 'cpu', label: m.cpu_usage(), colorClass: 'text-metric-cpu', values: points.map((p) => p.cpuPercent) }
				]
			},
			{
				key: 'memory',
				title: m.memory_usage(),
				icon: MemoryStickIcon,
				formatValue: formatBytes,
				bytes: true,
				series: [
					{
						key: 'memory',
						label: m.memory_usage(),
						colorClass: 'text-metric-memory',
						values: points.map((p) => p.memoryUsedBytes)
					}
				]
			},
			...networkCharts(points),
			{
				key: 'block',
				title: m.containers_block_io(),
				icon: VolumesIcon,
				formatValue: formatRate,
				bytes: true,
				area: false,
				series: [
					{
						key: 'read',
						label: m.containers_block_io_read(),
						colorClass: 'text-sky',
						values: points.map((p) => p.blockReadBytesPerSecond)
					},
					{
						key: 'write',
						label: m.containers_block_io_write(),
						colorClass: 'text-orange',
						values: points.map((p) => p.blockWriteBytesPerSecond)
					}
				]
			}
		];
	}

	function networkCharts(points: (HostMetricPoint | ResourceMetricPoint)[]): Chart[] {
		return [
			{
				key: 'ingress',
				title: m.network_ingress(),
				icon: DownloadIcon,
				formatValue: formatRate,
				bytes: true,
				series: [
					{
						key: 'rx',
						label: m.network_ingress(),
						colorClass: 'text-success',
						values: points.map((p) => p.networkRxBytesPerSecond)
					}
				]
			},
			{
				key: 'egress',
				title: m.network_egress(),
				icon: UploadIcon,
				formatValue: formatRate,
				bytes: true,
				series: [
					{
						key: 'tx',
						label: m.network_egress(),
						colorClass: 'text-rose',
						values: points.map((p) => p.networkTxBytesPerSecond)
					}
				]
			}
		];
	}

	const disks = $derived(target.kind === 'host' ? (hostQuery.data?.disks ?? []) : []);

	const charts = $derived.by(() => {
		if (target.kind === 'host') return hostCharts(hostQuery.data?.points ?? []);
		return resourceCharts(resourceQuery.data?.points ?? []);
	});
</script>

<section class="space-y-6">
	<div class="flex justify-end">
		<SegmentToggle
			label={m.metrics_history_range()}
			options={rangeOptions}
			current={range}
			onSelect={(value) => (range = value as GetHostMetricsRange)}
		/>
	</div>

	{#if agentOutdated}
		<Alert.Root variant="warning-subtle" icon={UpdateIcon} heading={m.metrics_history_agent_outdated()}>
			<Alert.Description>{m.metrics_history_agent_outdated_description()}</Alert.Description>
		</Alert.Root>
	{:else if activeQuery.isError}
		<Alert.Root variant="warning-subtle" icon={AlertIcon} heading={m.metrics_history_unavailable()}>
			<Alert.Description>{extractApiErrorMessage(activeQuery.error)}</Alert.Description>
		</Alert.Root>
	{:else if !history}
		<LoadingState icon={StatsIcon} title={m.common_loading()} />
	{:else if history.points.length === 0}
		<EmptyState
			icon={StatsIcon}
			title={history.enabled ? m.metrics_history_empty() : m.metrics_history_disabled()}
			description={history.enabled ? m.metrics_history_empty_description() : m.metrics_history_disabled_description()}
		/>
	{:else}
		{#if !history.enabled}
			<Alert.Root variant="warning-subtle" size="sm" icon={AlertIcon}>
				<Alert.Description>{m.metrics_history_disabled_description()}</Alert.Description>
			</Alert.Root>
		{/if}
		<div class="grid gap-6 lg:grid-cols-2 lg:gap-x-8">
			{#each charts as chart (chart.key)}
				<div class="min-w-0">
					<h3 class="mb-3 flex items-center gap-2 text-sm font-medium">
						<chart.icon class="size-4 text-muted-foreground" />
						{chart.title}
					</h3>
					<TimeSeriesChart
						{timestamps}
						series={chart.series}
						from={chartWindow.from}
						to={chartWindow.to}
						gapMs={chartWindow.gapMs}
						label={chart.title}
						formatValue={chart.formatValue}
						{formatAxisTime}
						{formatTooltipTime}
						max={chart.max}
						bytes={chart.bytes}
						area={chart.area}
					/>
					{#if chart.key === 'disk' && disks.length}
						<ul class="mt-3 space-y-3 text-xs text-muted-foreground">
							{#each disks as disk (disk.mountpoint)}
								{const percent = $derived(usagePercent(disk.usedBytes, disk.totalBytes))}
								<li class="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1.5">
									<span class="font-mono break-all" title={[disk.device, disk.fstype].filter(Boolean).join(' · ')}>
										{disk.mountpoint}
									</span>
									<span class="tabular-nums">
										{m.usage_of_total({ used: formatBytes(disk.usedBytes), total: formatBytes(disk.totalBytes) })}
										<span class="ml-2 text-foreground">{formatPercent(percent)}</span>
									</span>
									<Progress
										aria-label={disk.mountpoint}
										value={Math.min(100, percent)}
										max={100}
										class="h-1.5 w-full"
										tone={getUsageTone(percent)}
									/>
								</li>
							{/each}
						</ul>
					{/if}
				</div>
			{/each}
		</div>
		{#if target.kind === 'host' && hasPermission('projects:list', environmentId)}
			<ProjectMetricsBreakdown {environmentId} {range} />
		{/if}
	{/if}
</section>
