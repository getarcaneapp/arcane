import { z } from 'zod/v4';

import { m } from '#lib/paraglide/messages.js';

function wholeNumber(min: number, max?: number) {
	const error = () => (max === undefined ? m.whole_number_min({ min }) : m.whole_number_range({ min, max }));
	const schema = z.int({ error }).min(min, { error });
	return max === undefined ? schema : schema.max(max, { error });
}

export const environmentSettingsSchema = z.object({
	pollingEnabled: z.boolean(),
	imageEventWatcherEnabled: z.boolean(),
	checkUnusedImages: z.boolean(),
	autoUpdate: z.boolean(),
	pruneAfterUpdating: z.boolean(),
	autoInjectEnv: z.boolean(),
	followProjectSymlinks: z.boolean(),
	composeHistoryLimit: wholeNumber(0, 100),
	defaultDeployPullPolicy: z.enum(['missing', 'always', 'never']),
	defaultShell: z.string().trim(),
	projectsDirectory: z.string().trim(),
	projectsDirectories: z
		.array(
			z.object({
				path: z
					.string()
					.trim()
					.min(1, { error: () => m.common_required() }),
				enabled: z.boolean()
			})
		)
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
	templatesDirectory: z.string().trim(),
	swarmStackSourcesDirectory: z.string().trim(),
	diskUsagePath: z.string().trim(),
	dashboardDiskWarningPercent: wholeNumber(0, 100),
	dashboardDiskCriticalPercent: wholeNumber(0, 100),
	maxImageUploadSize: wholeNumber(0),
	gitSyncMaxFiles: wholeNumber(0),
	gitSyncMaxTotalSizeMb: wholeNumber(0),
	gitSyncMaxBinarySizeMb: wholeNumber(0),
	unmanagedBackupRetentionDays: wholeNumber(0, 3650),
	baseServerUrl: z.string().trim(),
	scheduledPruneEnabled: z.boolean(),
	pruneContainerMode: z.enum(['none', 'stopped', 'olderThan']),
	pruneContainerUntil: z.string().trim(),
	pruneImageMode: z.enum(['none', 'dangling', 'all', 'olderThan']),
	pruneImageUntil: z.string().trim(),
	pruneInternalImages: z.boolean(),
	pruneVolumeMode: z.enum(['none', 'anonymous', 'all']),
	pruneNetworkMode: z.enum(['none', 'unused', 'olderThan']),
	pruneNetworkUntil: z.string().trim(),
	pruneBuildCacheMode: z.enum(['none', 'unused', 'all', 'olderThan']),
	pruneBuildCacheUntil: z.string().trim(),
	vulnerabilityScanEnabled: z.boolean(),
	vulnerabilityRiskAlertThreshold: wholeNumber(0, 100),
	toolsImageRegistry: z.enum(['ghcr.io', 'docker.io']),
	toolsImageVersion: z.string().trim(),
	toolsImageAlwaysPull: z.boolean(),
	rusticImageRegistry: z.enum(['ghcr.io', 'docker.io']),
	rusticImageVersion: z.string().trim(),
	rusticImageAlwaysPull: z.boolean(),
	updateCheckRegistry: z.enum(['auto', 'ghcr.io', 'docker.io', 'public.ecr.aws']),
	trivyDbRegistry: z.enum(['ghcr.io', 'docker.io']),
	trivyNetwork: z.string().trim(),
	trivySecurityOpts: z.string().trim(),
	trivyPrivileged: z.boolean(),
	trivyResourceLimitsEnabled: z.boolean(),
	trivyCpuLimit: z
		.number({ error: () => m.podman_pod_invalid_number() })
		.min(0, { error: () => m.podman_pod_invalid_number() }),
	trivyMemoryLimitMb: wholeNumber(0),
	trivyConcurrentScanContainers: z
		.int({ error: () => m.security_trivy_concurrent_scan_containers_min() })
		.min(1, { error: () => m.security_trivy_concurrent_scan_containers_min() }),
	trivyServerEnabled: z.boolean(),
	trivyServerUrl: z.string().trim(),
	trivyServerToken: z.string().trim(),
	trivyIgnoreUnfixed: z.boolean(),
	vulnerabilityThreatIntelEnabled: z.boolean(),
	trivyConfig: z.string(),
	trivyIgnore: z.string(),
	imagePatchSuffix: z.string().trim(),
	imagePatchTimeoutSec: wholeNumber(1),
	imagePatchAllPlatforms: z.boolean(),
	imageAutoPatchEnabled: z.boolean(),
	imageAutoPatchRefresh: z.boolean(),
	imageAutoPatchDeploy: z.boolean(),
	imageAutoPatchApproval: z.boolean(),
	imageAutoPatchProjects: z.string().trim(),
	imageAutoPatchSources: z.string().trim(),
	vulnerabilityUpdateGateEnabled: z.boolean(),
	vulnerabilityUpdateGateMaxCritical: wholeNumber(-1),
	vulnerabilityUpdateGateMaxHigh: wholeNumber(-1),
	vulnerabilityUpdateGateMaxMedium: wholeNumber(-1),
	vulnerabilityUpdateGateMaxLow: wholeNumber(-1),
	lifecycleEnabled: z.boolean(),
	lifecycleDefaultRunnerImage: z.string().trim(),
	lifecycleMaxTimeoutSec: wholeNumber(0),
	autoUpdateDelay: wholeNumber(0, 8760),
	autoUpdateMode: z.enum(['exclude', 'include']),
	autoUpdateExcludedContainers: z.string().trim(),
	githubToken: z.string().trim(),
	autoHealEnabled: z.boolean(),
	autoHealMode: z.enum(['exclude', 'include']),
	autoHealExcludedContainers: z.string().trim(),
	autoHealMaxRestarts: wholeNumber(1),
	autoHealRestartWindow: wholeNumber(1),
	dockerApiTimeout: wholeNumber(0),
	dockerImagePullTimeout: wholeNumber(0),
	deployWaitTimeout: wholeNumber(0),
	jobRunTimeout: wholeNumber(0),
	trivyScanTimeout: wholeNumber(0),
	gitOperationTimeout: wholeNumber(0),
	httpClientTimeout: wholeNumber(0),
	registryTimeout: wholeNumber(0),
	registryTagTimeout: wholeNumber(0),
	proxyRequestTimeout: wholeNumber(0),
	containerOperationTimeout: wholeNumber(0),
	imageOperationTimeout: wholeNumber(0),
	volumeOperationTimeout: wholeNumber(0),
	networkOperationTimeout: wholeNumber(0),
	swarmOperationTimeout: wholeNumber(0),
	projectOperationTimeout: wholeNumber(0),
	projectTransferTimeout: wholeNumber(0),
	gitSyncTimeout: wholeNumber(0),
	http2ReceiveWindowMb: wholeNumber(1, 256),
	agentTunnelStreamWindowMb: wholeNumber(1, 64),
	activityHistoryRetentionDays: wholeNumber(0),
	upgradeLogRetentionDays: wholeNumber(0, 3650),
	activityHistoryMaxEntries: wholeNumber(0),
	maxConcurrentActivities: wholeNumber(0),
	metricsEnabled: z.boolean(),
	metricsSampleInterval: wholeNumber(10, 3600),
	metricsRetentionDays: wholeNumber(1, 90),
	metricsAlertsEnabled: z.boolean(),
	metricsAlertCpuPercent: wholeNumber(0, 100),
	metricsAlertMemoryPercent: wholeNumber(0, 100),
	metricsAlertDiskPercent: wholeNumber(0, 100),
	metricsAlertCpuTemperature: wholeNumber(0, 150),
	metricsAlertDurationMinutes: wholeNumber(1, 1440),
	buildProvider: z.enum(['local', 'depot']),
	buildsDirectory: z.string().trim(),
	buildDefaultPlatforms: z.string().trim(),
	buildDefaultPull: z.boolean(),
	buildDefaultNoCache: z.boolean(),
	buildTimeout: wholeNumber(0),
	buildHistoryRetentionDays: wholeNumber(0),
	depotProjectId: z.string().trim(),
	depotToken: z.string().trim()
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
