import type { EnvironmentSyncStatus } from '#lib/types/env.js';

export interface ProviderFieldOption {
	value: string;
	label: string;
}

export interface ProviderField {
	key: string;
	label: string;
	description?: string;
	placeholder?: string;
	default?: string;
	options?: ProviderFieldOption[];
	when?: Record<string, string>;
	required?: boolean;
	multiline?: boolean;
}

export interface ProviderHTTPStep {
	query?: Record<string, string>;
	headers?: Record<string, string>;
	json?: Record<string, unknown>;
	form?: Record<string, string>;
	capture?: Record<string, string>;
	when?: Record<string, string>;
	method: string;
	path: string;
}

export interface ProviderListMapping {
	key: string;
	value: string;
}

export interface ProviderExtract {
	list?: ProviderListMapping;
	from: string;
	object?: boolean;
}

export type ProviderKind = 'http' | 'container';

export interface ProviderDefinition {
	version: number;
	id: string;
	name: string;
	description?: string;
	icon?: string;
	iconLight?: string;
	iconDark?: string;
	kind: ProviderKind;
	pathRequired?: boolean;
	inputs: ProviderField[];
	credentials: ProviderField[];
	login?: ProviderHTTPStep;
	fetch?: ProviderHTTPStep;
	image?: string;
	env?: Record<string, string>;
	args?: string[];
	format?: string;
	extract?: ProviderExtract[];
}

export interface ProviderPreset {
	source: string;
	definition: ProviderDefinition;
}

export interface Provider {
	id: string;
	name: string;
	kind: ProviderKind;
	presetId?: string;
	definition: ProviderDefinition;
	inputs: Record<string, string>;
	credentialKeys: string[];
	path?: string;
	keyPrefix?: string;
	environmentIds: string[];
	allEnvironments: boolean;
	injectIntoContainers: boolean;
	enabled: boolean;
	lastError?: string;
	lastKeys: string[];
	lastKeyCount: number;
	lastSkippedKeyCount: number;
	lastFetchedAt?: string;
	createdAt: string;
	updatedAt?: string;
}

export interface ProviderInput {
	name: string;
	presetId: string;
	definition: string;
	inputs: Record<string, string>;
	credentials: Record<string, string>;
	path: string;
	keyPrefix: string;
	environmentIds: string[];
	allEnvironments: boolean;
	injectIntoContainers: boolean;
	enabled: boolean;
}

export type ProviderUpdate = Partial<ProviderInput>;

export type ProviderTestInput = Partial<ProviderInput> & { id?: string };

export interface ProviderTestResult {
	success: boolean;
	keys: string[];
	keyCount: number;
	skippedKeyCount: number;
	error?: string;
}

export interface ProviderMutationResponse {
	provider?: Provider;
	syncResults?: EnvironmentSyncStatus[];
}
