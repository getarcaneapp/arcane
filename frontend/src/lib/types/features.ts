export type FeatureID = 'vulnerabilityManagement' | 'swarm' | 'metricsHistory';

export type FeatureDefinition = {
	id: FeatureID;
	settingKey: 'featureVulnerabilityManagementEnabled' | 'featureSwarmEnabled' | 'metricsEnabled';
	defaultEnabled: boolean;
};
