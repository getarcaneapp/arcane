import type { FeatureDisabledError } from '@getarcaneapp/types';

export type FeatureState = { enabled: boolean; supported: boolean };

export type EnvironmentFeatures = {
	status: 'loading' | 'ready' | 'unavailable';
	features: Partial<Record<FeatureDisabledError['feature'], FeatureState>>;
};
