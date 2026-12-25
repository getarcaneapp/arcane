import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';

export interface PluginStore {
	plugins: PluginInfo[];
	registries: PluginRegistry[];
}
export interface PluginRegistry {
	name: string;
	url: string;
	description: string;
	enabled: boolean;
	lastFetchError?: string;
}

export interface PluginForm {
	method: string;
	submit: string;
	fields?: { key: string; label: string; type: 'number' | 'text'; min?: number }[];
	results?: Record<string, string>;
}

export interface PluginInfo {
	unsupportedPlatform?: string;
	activities?: Record<string, string>;
	hooks?: Record<string, string>;
	hookOptions?: Record<string, { timeoutSeconds?: number; body?: boolean }>;
	form?: PluginForm;
	id: string;
	distributed: boolean;
	registryUrl?: string;
	sha256?: string;
	roleNames: string[];
	publicRoutes: string[];
	approvedRoutes: string[];
	backgroundChoices: string[];
	backgroundPermissions?: string[];
	name: string;
	version?: string;
	author?: string;
	description?: string;
	title?: string;
	icon?: string;
	permissions: string[];
	enabled: boolean;
	available: boolean;
	frontend: boolean;
	worker?: boolean;
	http?: boolean;
}

export type PluginEnvironment = EnvironmentRef & { form: PluginForm | undefined };
