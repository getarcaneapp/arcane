import type { FeatureDisabledError, Settings } from '#lib/types/api.js';

export const featureDefinitions = [
	{
		id: 'vulnerabilityManagement',
		settingKey: 'featureVulnerabilityManagementEnabled',
		defaultEnabled: true
	},
	{
		id: 'swarm',
		settingKey: 'featureSwarmEnabled',
		defaultEnabled: false
	},
	{
		id: 'dockerDiskUsage',
		settingKey: 'dockerDiskUsageEnabled',
		defaultEnabled: true
	},
	{
		id: 'containerStats',
		settingKey: 'containerStatsEnabled',
		defaultEnabled: true
	},
	{
		id: 'metricsHistory',
		settingKey: 'metricsEnabled',
		defaultEnabled: true
	}
] as const satisfies readonly {
	id: FeatureDisabledError['feature'];
	settingKey: keyof Settings;
	defaultEnabled: boolean;
}[];
