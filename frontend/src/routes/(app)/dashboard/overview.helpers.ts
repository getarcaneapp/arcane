import { resolve } from '$app/paths';

import { activityTarget, activityTitle } from '#lib/components/activity/activity-labels.js';
import { jobNameLabel } from '#lib/components/job-card/job-status.js';
import * as m from '#lib/paraglide/messages.js';
import { LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
import type { Activity, ActivityType } from '#lib/types/activity.js';
import type { ApiKey } from '#lib/types/apikey.js';
import type { ContainerStatusCounts } from '#lib/types/container.js';
import type { Environment } from '#lib/types/environment.js';
import type { Event } from '#lib/types/event.js';
import type { ImageUsageCounts } from '#lib/types/image.js';
import type { JobStatus } from '#lib/types/jobschedule.js';
import type { RunStatus } from '#lib/types/scheduler.js';
import type { Settings } from '#lib/types/settings.js';
import type { SystemDiskUsage, SystemStats } from '#lib/types/system.js';
import type { DashboardEnvironmentOverview } from '#lib/types/ui/dashboard.js';
import type { VersionInfo } from '#lib/types/version.js';
import type { RiskFinding } from '#lib/types/vulnerability.js';
import { isEnvironmentOnline, resolveEnvironmentStatus } from '#lib/utils/docker.js';
import type { EnvironmentRow } from '#lib/utils/environments.js';
import { bytes, formatDateTime, formatRelativeTime, parseInstant } from '#lib/utils/formatting.js';

export function shouldLoadEnvironment(environment: Environment): boolean {
	return environment.enabled && isEnvironmentOnline(environment);
}

export function createBaseEnvironmentOverview(environment: Environment): DashboardEnvironmentOverview {
	return {
		environment,
		containers: {
			runningContainers: 0,
			stoppedContainers: 0,
			totalContainers: 0,
			unhealthyContainers: 0,
			updatesAvailable: 0
		},
		imageUsageCounts: { imagesInuse: 0, imagesUnused: 0, totalImages: 0, totalImageSize: 0 },
		updates: 0,
		vulnerabilities: 0
	};
}

export function getRoleBadge(environment: Environment): { text: string; variant: 'primary' | 'gray' } {
	if (environment.id === LOCAL_DOCKER_ENVIRONMENT_ID) {
		return { text: m.manager(), variant: 'primary' };
	}
	return { text: m.agent(), variant: 'gray' };
}

function getResolvedStatusLabel(environment: Environment): string {
	switch (resolveEnvironmentStatus(environment)) {
		case 'online':
			return m.common_online();
		case 'pending':
			return m.common_pending();
		case 'error':
			return m.common_error();
		default:
			return m.common_offline();
	}
}

export function getAgentTransportLabel(environment: Environment): string {
	const transport = environment.connected ? environment.agentTransport : undefined;
	switch (transport ?? environment.lastAgentTransport) {
		case 'websocket':
			return m.environments_agent_websocket_label();
		case 'grpc':
			return m.environments_agent_grpc_label();
		default:
			return m.environments_agent_label();
	}
}

export function getAgentConnectionStateLabel(environment: Environment): string {
	switch (resolveEnvironmentStatus(environment)) {
		case 'online':
			return m.environments_agent_status_connected();
		case 'pending':
			return m.environments_agent_status_connecting();
		default:
			return m.disconnected();
	}
}

function getActivityLabelAndValue(environment: Environment): { label: string; raw: string } | null {
	if (environment.lastHeartbeat)
		return { label: m.environments_agent_last_heartbeat_label(), raw: environment.lastHeartbeat };
	if (environment.connectedAt)
		return { label: m.environments_agent_connected_since_label(), raw: environment.connectedAt };
	if (environment.lastSeen) return { label: m.dashboard_all_last_seen(), raw: environment.lastSeen };
	return null;
}

export function getActivityMeta(environment: Environment): { label: string; value: string; title: string } {
	if (!isEnvironmentOnline(environment)) {
		const statusLabel = getResolvedStatusLabel(environment);
		return { label: m.activity(), value: statusLabel, title: statusLabel };
	}

	const labelAndValue = getActivityLabelAndValue(environment);

	if (!labelAndValue?.raw) return { label: m.activity(), value: m.common_never(), title: m.common_never() };
	const parsed = parseInstant(labelAndValue.raw);
	if (!parsed) return { label: labelAndValue.label, value: m.common_unknown(), title: m.common_unknown() };
	return {
		label: labelAndValue.label,
		value: formatRelativeTime(parsed, { past: true }),
		title: formatDateTime(parsed)
	};
}

export function formatPercent(value: number | null | undefined): string {
	return value === null || value === undefined ? '--' : `${value.toFixed(1)}%`;
}

export function getCpuMetric(stats: SystemStats | null): number | null {
	return stats?.cpuUsage ?? null;
}

export function getTemperatureMetric(stats: SystemStats | null): number | null {
	return stats?.cpuTemperature ?? stats?.diskTemperature ?? stats?.memoryTemperature ?? null;
}

export function getTemperatureLabel(stats: SystemStats | null): string {
	if (!stats) return m.cpu_temperature();
	if (stats.cpuTemperature !== undefined) return m.cpu_temperature();
	if (stats.diskTemperature !== undefined) return m.disk_temperature();
	if (stats.memoryTemperature !== undefined) return m.memory_temperature();
	return m.cpu_temperature();
}

export function getTemperatureDetails(stats: SystemStats | null): string | undefined {
	if (!stats) return undefined;
	const lines: string[] = [];
	if (stats.cpuTemperature !== undefined)
		lines.push(`${m.cpu_temperature()}: ${m.temperature_celsius({ value: stats.cpuTemperature.toFixed(1) })}`);
	if (stats.memoryTemperature !== undefined)
		lines.push(`${m.memory_temperature()}: ${m.temperature_celsius({ value: stats.memoryTemperature.toFixed(1) })}`);
	if (stats.diskTemperature !== undefined)
		lines.push(`${m.disk_temperature()}: ${m.temperature_celsius({ value: stats.diskTemperature.toFixed(1) })}`);
	return lines.length > 0 ? lines.join('\n') : undefined;
}

export function getMemoryMetric(stats: SystemStats | null): number | null {
	return stats?.memoryUsage === undefined || !stats.memoryTotal ? null : (stats.memoryUsage / stats.memoryTotal) * 100;
}

export function getDiskMetric(stats: SystemStats | null): number | null {
	if (stats?.diskUsage === undefined || !stats.diskTotal || stats.diskTotal <= 0) {
		return null;
	}
	return (stats.diskUsage / stats.diskTotal) * 100;
}

export function getCpuMetricLabel(stats: SystemStats | null): string {
	return stats ? `${stats.cpuCount ?? 0} ${m.common_cpus()}` : '--';
}

export function getCapacityLabel(used: number | undefined, total: number | undefined): string {
	if (used === undefined || total === undefined || total <= 0) return '--';
	return `${bytes.format(used) ?? '-'} / ${bytes.format(total) ?? '-'}`;
}

export function getGpuMetric(stats: SystemStats | null): number | null {
	const gpus = stats?.gpus?.filter((gpu) => gpu.memoryTotal > 0) ?? [];
	if (gpus.length === 0) return null;
	return gpus.reduce((sum, gpu) => sum + (gpu.memoryUsed / gpu.memoryTotal) * 100, 0) / gpus.length;
}

export function getGpuMetricLabel(stats: SystemStats | null): string {
	const count = stats?.gpuCount ?? 0;
	if (count <= 0) return '--';
	const unit = count === 1 ? m.dashboard_meter_gpu_device() : m.dashboard_meter_gpu_devices();
	return `${count} ${unit}`;
}

export type AttentionSeverity = 'critical' | 'warning' | 'info';
export type AttentionTarget = { kind: 'link'; href: string } | { kind: 'upgrade' };
export type AttentionSort = 'impact' | 'newest';

export interface AttentionItem {
	key: string;
	severity: AttentionSeverity;
	environmentId: string;
	title: string;
	detail: string;
	timestamp: string | Temporal.Instant | null;
	actionLabel: string;
	target: AttentionTarget;
	count?: number;
	fullId?: string;
	activityKey?: string;
}

export interface CollapsedActivity {
	key: string;
	activity: Activity;
	ids: string[];
}

export interface EnvironmentJob {
	environmentId: string;
	job: JobStatus;
}

export interface EnvironmentEvent {
	environmentId: string;
	event: Event;
	at: Temporal.Instant;
}

export interface DiskPressure {
	percent: number;
	detail: string;
}

export interface AttentionSources {
	environments: Environment[];
	containers: Map<string, ContainerStatusCounts>;
	images: Map<string, ImageUsageCounts>;
	events: EnvironmentEvent[];
	findings: EnvironmentRow<RiskFinding>[];
	disk: ReadonlyMap<string, DiskPressure>;
	/** Each environment's settings once known; disk items wait for them, and unset thresholds use the defaults. */
	settings: ReadonlyMap<string, Partial<Settings>>;
	jobs: EnvironmentJob[];
	activityGroups: CollapsedActivity[];
	expiringApiKeys: ApiKey[];
	versions: Map<string, VersionInfo>;
	upgradable: ReadonlySet<string>;
	now: Temporal.Instant;
}

const ATTENTION_SEVERITY_RANK: Record<AttentionSeverity, number> = { critical: 0, warning: 1, info: 2 };
const CONTAINER_EVENT_WINDOW_HOURS = 1;
const DISK_WARNING_PERCENT = 85;
const DISK_CRITICAL_PERCENT = 95;
const REPEATED_FAILURE_THRESHOLD = 3;
const CONTAINER_RECOVERY_QUIET_MINUTES = 10;
const REPEATED_FAILURE_WINDOW_HOURS = 24;
const FAILED_RUN_STATUSES: ReadonlySet<RunStatus> = new Set(['failed', 'partial', 'needs_attention']);

function environmentDetailHref(environmentId: string): string {
	return resolve('/(app)/agents/[id]', { id: environmentId });
}

function failedJobHref(environmentId: string, jobId: string): string {
	const [group = '', ...target] = jobId.split(':');
	if (group === 'gitops-sync') return resolve('/(app)/gitops');
	if (group === 'volume-backup' && target.length > 0) {
		return resolve(`/(app)/volumes/[volumeName]?tab=backups&env=${encodeURIComponent(environmentId)}`, {
			volumeName: target.join(':')
		});
	}
	return resolve(`/(app)/agents/[id]?tab=history&job=${encodeURIComponent(jobId)}`, { id: environmentId });
}

function isBatchImageCheck(activity: Activity): boolean {
	return activity.type === 'image_update_check' && activity.resourceType === 'images';
}

/** Tells apart operations that share a type and resource: a project's jobs, and check-all from partial image checks. */
function activityScope(activity: Activity): string {
	if (activity.type === 'project_job_run') {
		const job = activity.metadata?.['job'];
		return typeof job === 'string' ? job : '';
	}
	if (isBatchImageCheck(activity) && activity.metadata?.['all'] === true) return 'all';
	return '';
}

function activityGroupKey(activity: Activity, status = activity.status, scope = activityScope(activity)): string {
	return [
		activity.type,
		activity.resourceType ?? '',
		activity.resourceId || activity.resourceName || '',
		scope,
		status,
		activity.sourceEnvironmentId || activity.environmentId
	].join('|');
}

export function collapseActivities(activities: Activity[]): CollapsedActivity[] {
	const groups = new Map<string, CollapsedActivity>();
	for (const activity of activities) {
		const key = activityGroupKey(activity);
		const existing = groups.get(key);
		groups.set(
			key,
			existing ? { ...existing, ids: [...existing.ids, activity.id] } : { key, activity, ids: [activity.id] }
		);
	}
	return [...groups.values()];
}

function failingActivityHref(activity: Activity, environmentId: string): string {
	switch (activity.type) {
		case 'image_update_check':
		case 'auto_update':
			return resolve('/(app)/updates');
		case 'vulnerability_scan':
		case 'image_patch':
			return resolve('/(app)/security');
		case 'job_run':
			return resolve('/(app)/agents/[id]?tab=history', { id: environmentId });
	}
	if (activity.resourceId && activity.type.startsWith('container_')) {
		return resolve(`/(app)/containers/[containerId]?env=${encodeURIComponent(environmentId)}`, {
			containerId: activity.resourceId
		});
	}
	if (activity.resourceId && activity.type.startsWith('project_')) {
		return resolve(`/(app)/projects/[projectId]?env=${encodeURIComponent(environmentId)}`, {
			projectId: activity.resourceId
		});
	}
	return environmentDetailHref(environmentId);
}

function failedJobAndRepeatedFailureItems(sources: AttentionSources): AttentionItem[] {
	const cutoff = sources.now.subtract({ hours: REPEATED_FAILURE_WINDOW_HOURS });
	const failedGroups = sources.activityGroups.filter(({ activity }) => activity.status === 'failed');
	const failedJobs = sources.jobs.filter(
		({ job }) => job.lastRun !== undefined && FAILED_RUN_STATUSES.has(job.lastRun.status)
	);
	const failedGroupIndex = new Map<string, number>();
	if (failedJobs.length > 0) {
		for (const [index, group] of failedGroups.entries()) {
			for (const id of group.ids) {
				if (!failedGroupIndex.has(id)) failedGroupIndex.set(id, index);
			}
		}
	}

	const matchedJobs = failedJobs.map((entry) => {
		const run = entry.job.lastRun;
		let firstIndex = failedGroups.length;
		for (const source of [run, run?.outcome, ...(run?.outcome.targets ?? [])]) {
			if (source?.activityId === undefined) continue;
			const index = failedGroupIndex.get(source.activityId);
			if (index !== undefined && index < firstIndex) firstIndex = index;
		}
		return { ...entry, group: failedGroups[firstIndex] };
	});
	const jobGroupKeys = new Set(matchedJobs.flatMap(({ group }) => (group ? [group.key] : [])));
	const groupsByKey = new Map(sources.activityGroups.map((group) => [group.key, group]));

	return [
		...matchedJobs.map(({ environmentId, job, group }): AttentionItem => ({
			key: `job:${environmentId}:${job.id}`,
			severity: job.lastRun?.status === 'failed' ? 'critical' : 'warning',
			environmentId,
			title: m.job_failed({ job: group ? activityTitle(group.activity) : jobNameLabel(job) }),
			detail: job.lastError || job.lastRun?.outcome.message || '',
			timestamp: job.lastRun?.finishedAt ?? job.lastRun?.updatedAt ?? null,
			actionLabel: m.common_view(),
			target: { kind: 'link', href: failedJobHref(environmentId, job.id) },
			count: group?.ids.length,
			activityKey: group?.key
		})),
		...failedGroups
			.filter((group) => {
				if (jobGroupKeys.has(group.key) || group.ids.length < REPEATED_FAILURE_THRESHOLD) return false;
				const failedAt = parseInstant(group.activity.endedAt || group.activity.startedAt);
				if (failedAt === null || Temporal.Instant.compare(failedAt, cutoff) < 0) return false;
				// A later success of the same operation means it recovered; only a check-all covers a batch image check.
				const scope = isBatchImageCheck(group.activity) ? 'all' : activityScope(group.activity);
				const succeeded = groupsByKey.get(activityGroupKey(group.activity, 'success', scope))?.activity;
				const succeededAt = parseInstant(succeeded?.endedAt || succeeded?.startedAt);
				return succeededAt === null || Temporal.Instant.compare(succeededAt, failedAt) < 0;
			})
			.map(({ key, activity, ids }): AttentionItem => {
				const environmentId = activity.sourceEnvironmentId || activity.environmentId;
				const title = activityTitle(activity);
				const target = activityTarget(activity);
				const timestamp = activity.endedAt || activity.startedAt;
				return {
					key: `failing:${key}`,
					severity: 'critical',
					environmentId,
					title: m.job_failed({ job: target ? `${title} ${target}` : title }),
					detail: activity.error || formatRelativeTime(timestamp),
					timestamp,
					actionLabel: m.common_view(),
					target: { kind: 'link', href: failingActivityHref(activity, environmentId) },
					count: ids.length,
					activityKey: key
				};
			})
	];
}

function eventMetadataText(value: unknown, fallback = ''): string {
	if (typeof value === 'string' || typeof value === 'number') return String(value);
	return fallback;
}

function containerEventItems(events: EnvironmentEvent[], now: Temporal.Instant): AttentionItem[] {
	const cutoff = now.subtract({ hours: CONTAINER_EVENT_WINDOW_HOURS });
	const latest = new Map<string, EnvironmentEvent>();
	const failures = new Map<string, number>();
	const started = new Map<string, Temporal.Instant>();
	const deleted = new Map<string, Temporal.Instant>();
	for (const entry of events) {
		const { event, at } = entry;
		if (Temporal.Instant.compare(at, cutoff) < 0) continue;
		const key = `${entry.environmentId}:${event.resourceId}`;
		if (event.type === 'container.delete') {
			const previous = deleted.get(key);
			if (!previous || Temporal.Instant.compare(at, previous) > 0) deleted.set(key, at);
			continue;
		}
		if (event.type === 'container.start' || event.type === 'container.restart') {
			const previous = started.get(key);
			if (!previous || Temporal.Instant.compare(at, previous) > 0) started.set(key, at);
			continue;
		}
		const failedExit = event.type === 'container.die' && eventMetadataText(event.metadata?.['exitCode'], '0') !== '0';
		if (failedExit) failures.set(key, (failures.get(key) ?? 0) + 1);
		if (!failedExit && event.type !== 'container.oom') continue;
		const existing = latest.get(key);
		if (!existing || Temporal.Instant.compare(existing.at, at) < 0) {
			latest.set(key, entry);
		}
	}
	const quietSince = now.subtract({ minutes: CONTAINER_RECOVERY_QUIET_MINUTES });
	const failing = [...latest.entries()]
		.filter(([key, { at }]) => {
			const deletedAt = deleted.get(key);
			if (deletedAt !== undefined && Temporal.Instant.compare(deletedAt, at) >= 0) return false;
			const startedAt = started.get(key);
			if (startedAt === undefined || Temporal.Instant.compare(startedAt, at) <= 0) return true;
			return (failures.get(key) ?? 0) > 1 && Temporal.Instant.compare(startedAt, quietSince) > 0;
		})
		.map(([key, entry]) => ({
			key,
			entry,
			name: entry.event.resourceName || eventMetadataText(entry.event.metadata?.['name'], entry.event.resourceId)
		}));
	const nameCounts = new Map<string, number>();
	for (const { entry, name } of failing) {
		nameCounts.set(`${entry.environmentId}:${name}`, (nameCounts.get(`${entry.environmentId}:${name}`) ?? 0) + 1);
	}
	return failing.map(({ key, entry: { environmentId, event, at }, name: displayName }): AttentionItem => {
		const sharedName = (nameCounts.get(`${environmentId}:${displayName}`) ?? 0) > 1;
		const name = sharedName
			? m.name_with_short_id({ name: displayName, id: (event.resourceId ?? '').slice(0, 8) })
			: displayName;
		const oom = event.type === 'container.oom';
		let title = m.name_exited_with_code({ name, code: eventMetadataText(event.metadata?.['exitCode']) });
		if (oom) {
			title = m.name_ran_out_of_memory({ name });
		}
		return {
			key: `event:${key}`,
			severity: oom ? 'critical' : 'warning',
			environmentId,
			title,
			detail: formatRelativeTime(at),
			timestamp: at,
			actionLabel: m.common_logs(),
			target: {
				kind: 'link',
				href: resolve(`/(app)/containers/[containerId]?tab=logs&env=${encodeURIComponent(environmentId)}`, {
					containerId: event.resourceId ?? ''
				})
			},
			count: failures.get(key),
			fullId: sharedName ? event.resourceId : undefined
		};
	});
}

export function diskPressure(stats: SystemStats | null): DiskPressure | null {
	const percent = getDiskMetric(stats);
	if (percent === null) return null;
	return { percent: Math.round(percent), detail: getCapacityLabel(stats?.diskUsage, stats?.diskTotal) };
}

/** A threshold of 0 turns that level off. */
function diskSeverity(percent: number, settings: Partial<Settings>): AttentionSeverity | null {
	const critical = settings.dashboardDiskCriticalPercent ?? DISK_CRITICAL_PERCENT;
	const warning = settings.dashboardDiskWarningPercent ?? DISK_WARNING_PERCENT;
	if (critical > 0 && percent >= critical) return 'critical';
	if (warning > 0 && percent >= warning) return 'warning';
	return null;
}

function hardenedImageItems(environmentId: string, counts: ImageUsageCounts | undefined): AttentionItem[] {
	const item = (key: string, severity: AttentionSeverity, title: string): AttentionItem => ({
		key: `${key}:${environmentId}`,
		severity,
		environmentId,
		title,
		detail: m.hardened_images_eol_detail(),
		timestamp: null,
		actionLabel: m.common_view(),
		target: { kind: 'link', href: resolve('/(app)/images') }
	});
	const endOfLife = counts?.hardenedEndOfLife ?? 0;
	const endingSoon = counts?.hardenedEndingSoon ?? 0;
	return [
		...(endOfLife > 0
			? [item('hardened-eol', 'warning', m.count_hardened_images_end_of_life({ count: endOfLife }))]
			: []),
		...(endingSoon > 0
			? [item('hardened-ending', 'info', m.count_hardened_images_ending_soon({ count: endingSoon }))]
			: [])
	];
}

export function buildAttentionItems(sources: AttentionSources): AttentionItem[] {
	const offline = sources.environments.filter((environment) => !isEnvironmentOnline(environment));
	const online = sources.environments.filter((environment) => isEnvironmentOnline(environment));
	const soonestKeyExpiry = sources.expiringApiKeys
		.flatMap((apiKey) => {
			const expiresAt = parseInstant(apiKey.expiresAt);
			return expiresAt ? [expiresAt] : [];
		})
		.sort((a, b) => Temporal.Instant.compare(a, b))[0];
	const apiKeyItems: AttentionItem[] = [];
	if (sources.expiringApiKeys.length > 0) {
		apiKeyItems.push({
			key: 'apikeys',
			severity: 'warning',
			environmentId: LOCAL_DOCKER_ENVIRONMENT_ID,
			title: m.count_api_keys_expiring_soon({ count: sources.expiringApiKeys.length }),
			detail: soonestKeyExpiry ? m.expires_time({ time: formatRelativeTime(soonestKeyExpiry) }) : '',
			timestamp: null,
			actionLabel: m.manage(),
			target: { kind: 'link', href: resolve('/(app)/system/api-keys') }
		});
	}

	return [
		...offline.map((environment): AttentionItem => {
			let detail = getResolvedStatusLabel(environment);
			if (environment.lastSeen) {
				detail = m.last_seen_time({ time: formatRelativeTime(environment.lastSeen, { past: true }) });
			}
			return {
				key: `offline:${environment.id}`,
				severity: 'critical',
				environmentId: environment.id,
				title: m.name_is_offline({ name: environment.name }),
				detail,
				timestamp: environment.lastSeen ?? null,
				actionLabel: m.common_view(),
				target: { kind: 'link', href: environmentDetailHref(environment.id) }
			};
		}),
		...online.flatMap((environment): AttentionItem[] => {
			const unhealthy = sources.containers.get(environment.id)?.unhealthyContainers ?? 0;
			if (unhealthy <= 0) {
				return [];
			}
			return [
				{
					key: `unhealthy:${environment.id}`,
					severity: 'critical',
					environmentId: environment.id,
					title: m.count_unhealthy_containers({ count: unhealthy }),
					detail: m.health_status_unhealthy(),
					timestamp: null,
					actionLabel: m.common_view(),
					target: { kind: 'link', href: resolve('/(app)/containers') }
				}
			];
		}),
		...containerEventItems(sources.events, sources.now),
		...sources.findings
			.filter((finding) => finding.knownExploited && finding.runningImagesAffected > 0)
			.map((finding): AttentionItem => ({
				key: `kev:${finding.environmentId}:${finding.vulnerabilityId}`,
				severity: 'critical',
				environmentId: finding.environmentId,
				title: m.cve_known_exploited_running({ cve: finding.vulnerabilityId }),
				detail: `${finding.pkgName} → ${finding.fixedVersion || m.vuln_no_fix()}`,
				timestamp: null,
				actionLabel: m.common_view(),
				target: { kind: 'link', href: resolve('/(app)/security') }
			})),
		...online.flatMap((environment) => hardenedImageItems(environment.id, sources.images.get(environment.id))),
		...online.flatMap((environment): AttentionItem[] => {
			const disk = sources.disk.get(environment.id);
			const settings = sources.settings.get(environment.id);
			const severity = disk && settings ? diskSeverity(disk.percent, settings) : null;
			if (!disk || !severity) return [];
			return [
				{
					key: `disk:${environment.id}`,
					severity,
					environmentId: environment.id,
					title: m.disk_percent_full({ percent: disk.percent }),
					detail: disk.detail,
					timestamp: null,
					actionLabel: m.common_view(),
					target: { kind: 'link', href: environmentDetailHref(environment.id) }
				}
			];
		}),
		...failedJobAndRepeatedFailureItems(sources),
		...apiKeyItems,
		...online.flatMap((environment): AttentionItem[] => {
			const version = sources.versions.get(environment.id);
			if (!version?.updateAvailable) return [];
			const upgradable = sources.upgradable.has(environment.id);
			return [
				{
					key: `version:${environment.id}`,
					severity: 'info',
					environmentId: environment.id,
					title: m.sidebar_update_available_tooltip({
						version: version.newestVersion || version.newestDigest?.slice(0, 12) || ''
					}),
					detail: version.displayVersion || version.currentTag || version.currentVersion,
					timestamp: version.releasedAt ?? null,
					actionLabel: upgradable ? m.upgrade() : m.common_view(),
					target: upgradable ? { kind: 'upgrade' } : { kind: 'link', href: environmentDetailHref(environment.id) }
				}
			];
		})
	];
}

export function sortAttentionItems(items: AttentionItem[], sort: AttentionSort): AttentionItem[] {
	const time = (item: AttentionItem) => parseInstant(item.timestamp)?.epochMilliseconds ?? 0;
	const rank = (item: AttentionItem) => ATTENTION_SEVERITY_RANK[item.severity];
	return [...items].sort((a, b) =>
		sort === 'impact' ? rank(a) - rank(b) || time(b) - time(a) : time(b) - time(a) || rank(a) - rank(b)
	);
}

const DEPLOY_ACTIVITY_TYPES: ReadonlySet<ActivityType> = new Set([
	'project_deploy',
	'project_redeploy',
	'container_redeploy'
]);

export function isDeployActivity(activity: Activity): boolean {
	return DEPLOY_ACTIVITY_TYPES.has(activity.type);
}

export function totalReclaimableBytes(usage: SystemDiskUsage): number {
	return usage.unusedImagesBytes + usage.buildCacheBytes + usage.unusedVolumesBytes + usage.stoppedContainersBytes;
}
