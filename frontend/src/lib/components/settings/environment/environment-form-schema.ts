import { z } from 'zod/v4';

import { m } from '#lib/paraglide/messages.js';

export const environmentSettingsSchema = z.object({
	pollingEnabled: z.boolean(),
	imageEventWatcherEnabled: z.boolean(),
	autoUpdate: z.boolean(),
	pruneAfterUpdating: z.boolean(),
	autoInjectEnv: z.boolean(),
	followProjectSymlinks: z.boolean(),
	composeHistoryLimit: z.coerce.number().int().min(0).max(100),
	defaultDeployPullPolicy: z.enum(['missing', 'always', 'never']),
	defaultShell: z.string(),
	projectsDirectory: z.string(),
	projectsDirectories: z
		.array(z.object({ path: z.string().trim().min(1, m.common_required()), enabled: z.boolean() }))
		.superRefine((entries, ctx) => {
			const containerPaths = entries.map((entry) => {
				const separator = entry.path.indexOf(':', 2);
				return separator === -1 ? entry.path : entry.path.slice(0, separator);
			});
			containerPaths.forEach((containerPath, index) => {
				if (containerPath && containerPaths.indexOf(containerPath) !== index) {
					ctx.addIssue({ code: 'custom', message: m.duplicate_directory(), path: [index, 'path'] });
				}
			});
		}),
	templatesDirectory: z.string(),
	swarmStackSourcesDirectory: z.string(),
	diskUsagePath: z.string(),
	dashboardDiskWarningPercent: z.coerce.number().int().min(0).max(100),
	dashboardDiskCriticalPercent: z.coerce.number().int().min(0).max(100),
	maxImageUploadSize: z.coerce.number(),
	gitSyncMaxFiles: z.coerce.number().int().nonnegative(),
	gitSyncMaxTotalSizeMb: z.coerce.number().int().nonnegative(),
	gitSyncMaxBinarySizeMb: z.coerce.number().int().nonnegative(),
	unmanagedBackupRetentionDays: z.coerce.number().int().min(0).max(3650),
	baseServerUrl: z.string(),
	scheduledPruneEnabled: z.boolean(),
	pruneContainerMode: z.enum(['none', 'stopped', 'olderThan']),
	pruneContainerUntil: z.string(),
	pruneImageMode: z.enum(['none', 'dangling', 'all', 'olderThan']),
	pruneImageUntil: z.string(),
	pruneVolumeMode: z.enum(['none', 'anonymous', 'all']),
	pruneNetworkMode: z.enum(['none', 'unused', 'olderThan']),
	pruneNetworkUntil: z.string(),
	pruneBuildCacheMode: z.enum(['none', 'unused', 'all', 'olderThan']),
	pruneBuildCacheUntil: z.string(),
	vulnerabilityScanEnabled: z.boolean(),
	toolsImageRegistry: z.enum(['ghcr.io', 'docker.io']),
	toolsImageVersion: z.string(),
	toolsImageAlwaysPull: z.boolean(),
	updateCheckRegistry: z.enum(['auto', 'ghcr.io', 'docker.io', 'public.ecr.aws']),
	trivyDbRegistry: z.enum(['ghcr.io', 'docker.io']),
	trivyNetwork: z.string(),
	trivySecurityOpts: z.string(),
	trivyPrivileged: z.boolean(),
	trivyResourceLimitsEnabled: z.boolean(),
	trivyCpuLimit: z.coerce.number().nonnegative(),
	trivyMemoryLimitMb: z.coerce.number().int().nonnegative(),
	trivyConcurrentScanContainers: z.coerce.number().int().min(1, m.security_trivy_concurrent_scan_containers_min()),
	trivyServerEnabled: z.boolean(),
	trivyServerUrl: z.string(),
	trivyServerToken: z.string(),
	trivyIgnoreUnfixed: z.boolean(),
	vulnerabilityThreatIntelEnabled: z.boolean(),
	trivyConfig: z.string(),
	trivyIgnore: z.string(),
	imagePatchSuffix: z.string(),
	imagePatchTimeoutSec: z.coerce.number().int().min(1),
	imagePatchAllPlatforms: z.boolean(),
	imageAutoPatchEnabled: z.boolean(),
	imageAutoPatchRefresh: z.boolean(),
	imageAutoPatchDeploy: z.boolean(),
	imageAutoPatchApproval: z.boolean(),
	imageAutoPatchProjects: z.string(),
	imageAutoPatchSources: z.string(),
	vulnerabilityUpdateGateEnabled: z.boolean(),
	vulnerabilityUpdateGateMaxCritical: z.coerce.number().int().min(-1),
	vulnerabilityUpdateGateMaxHigh: z.coerce.number().int().min(-1),
	vulnerabilityUpdateGateMaxMedium: z.coerce.number().int().min(-1),
	vulnerabilityUpdateGateMaxLow: z.coerce.number().int().min(-1),
	lifecycleEnabled: z.boolean(),
	lifecycleDefaultRunnerImage: z.string(),
	lifecycleMaxTimeoutSec: z.coerce.number().int().nonnegative(),
	autoUpdateDelay: z.coerce.number().int().min(0).max(8760),
	autoUpdateMode: z.enum(['exclude', 'include']),
	autoUpdateExcludedContainers: z.string(),
	githubToken: z.string(),
	autoHealEnabled: z.boolean(),
	autoHealMode: z.enum(['exclude', 'include']),
	autoHealExcludedContainers: z.string(),
	autoHealMaxRestarts: z.coerce.number().int().min(1),
	autoHealRestartWindow: z.coerce.number().int().min(1),
	dockerApiTimeout: z.coerce.number().int().nonnegative(),
	dockerImagePullTimeout: z.coerce.number().int().nonnegative(),
	deployWaitTimeout: z.coerce.number().int().nonnegative(),
	jobRunTimeout: z.coerce.number().int().nonnegative(),
	trivyScanTimeout: z.coerce.number().int().nonnegative(),
	gitOperationTimeout: z.coerce.number().int().nonnegative(),
	httpClientTimeout: z.coerce.number().int().nonnegative(),
	registryTimeout: z.coerce.number().int().nonnegative(),
	registryTagTimeout: z.coerce.number().int().nonnegative(),
	proxyRequestTimeout: z.coerce.number().int().nonnegative(),
	containerOperationTimeout: z.coerce.number().int().nonnegative(),
	imageOperationTimeout: z.coerce.number().int().nonnegative(),
	volumeOperationTimeout: z.coerce.number().int().nonnegative(),
	networkOperationTimeout: z.coerce.number().int().nonnegative(),
	swarmOperationTimeout: z.coerce.number().int().nonnegative(),
	projectOperationTimeout: z.coerce.number().int().nonnegative(),
	projectTransferTimeout: z.coerce.number().int().nonnegative(),
	gitSyncTimeout: z.coerce.number().int().nonnegative(),
	http2ReceiveWindowMb: z.coerce.number().int().min(1).max(256),
	agentTunnelStreamWindowMb: z.coerce.number().int().min(1).max(64),
	activityHistoryRetentionDays: z.coerce.number().int().nonnegative(),
	upgradeLogRetentionDays: z.coerce.number().int().min(0).max(3650),
	activityHistoryMaxEntries: z.coerce.number().int().nonnegative(),
	maxConcurrentActivities: z.coerce.number().int().nonnegative(),
	metricsEnabled: z.boolean(),
	metricsSampleInterval: z.coerce.number().int().min(10).max(3600),
	metricsRetentionDays: z.coerce.number().int().min(1).max(90),
	metricsAlertsEnabled: z.boolean(),
	metricsAlertCpuPercent: z.coerce.number().int().min(0).max(100),
	metricsAlertMemoryPercent: z.coerce.number().int().min(0).max(100),
	metricsAlertDiskPercent: z.coerce.number().int().min(0).max(100),
	metricsAlertCpuTemperature: z.coerce.number().int().min(0).max(150),
	metricsAlertDurationMinutes: z.coerce.number().int().min(1).max(1440),
	buildProvider: z.enum(['local', 'depot']),
	buildsDirectory: z.string(),
	buildDefaultPlatforms: z.string(),
	buildDefaultPull: z.boolean(),
	buildDefaultNoCache: z.boolean(),
	buildTimeout: z.coerce.number().int().nonnegative(),
	buildHistoryRetentionDays: z.coerce.number().int().nonnegative(),
	depotProjectId: z.string(),
	depotToken: z.string()
});

export function requireTrivyServerUrl(
	data: { trivyServerEnabled?: boolean; trivyServerUrl?: string },
	ctx: z.RefinementCtx
): void {
	if (data.trivyServerEnabled && !data.trivyServerUrl?.trim()) {
		ctx.addIssue({
			code: 'custom',
			message: m.security_trivy_server_url_required(),
			path: ['trivyServerUrl']
		});
	}
}

type DiskThresholds = { dashboardDiskWarningPercent?: number | null; dashboardDiskCriticalPercent?: number | null };

/** An unchanged mixed field is null in `data`, so each environment keeps its saved value for it. */
export function requireDiskCriticalAboveWarning(
	data: DiskThresholds,
	saved: DiskThresholds[],
	ctx: z.RefinementCtx
): void {
	if (data.dashboardDiskWarningPercent == null && data.dashboardDiskCriticalPercent == null) return;
	const inverted = saved.some((values) => {
		const warning = data.dashboardDiskWarningPercent ?? values.dashboardDiskWarningPercent ?? 0;
		const critical = data.dashboardDiskCriticalPercent ?? values.dashboardDiskCriticalPercent ?? 0;
		return warning > 0 && critical > 0 && critical < warning;
	});
	if (inverted) {
		ctx.addIssue({ code: 'custom', message: m.disk_critical_below_warning(), path: ['dashboardDiskCriticalPercent'] });
	}
}

export type EnvironmentSettingsValues = z.infer<typeof environmentSettingsSchema>;
