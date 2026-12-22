export type FeatureID = 'vulnerabilityManagement' | 'swarm' | 'metricsHistory' | 'dockerDiskUsage' | 'containerStats';

export type FeatureDefinition = {
	id: FeatureID;
	settingKey:
		| 'featureVulnerabilityManagementEnabled'
		| 'featureSwarmEnabled'
		| 'metricsEnabled'
		| 'dockerDiskUsageEnabled'
		| 'containerStatsEnabled';
	defaultEnabled: boolean;
};
