import { hashKey, QueryObserver, type QueryClient } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { publicSettingsQuery } from '#lib/query/settings.js';
import { emptySettings, settingsService } from '#lib/services/settings-service.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import type { Environment } from '#lib/types/environment.js';
import type { FeatureID } from '#lib/types/features.js';
import type { EnvironmentFeatures } from '#lib/types/ui/features.js';
import type { ResolvedSettings } from '#lib/types/ui/settings.js';
import { isEnvironmentOnline } from '#lib/utils/docker.js';
import { environmentName, limitEnvironments, sumAcrossEnvironments, type EnvironmentSum } from '#lib/utils/environments.js';
import { isFeatureEnabled, isSwarmFeatureEnabled, isVulnerabilityQuery, resolveFeatures } from '#lib/utils/features.js';

let environments = $state.raw<Record<string, EnvironmentFeatures>>({});
/* oxvelte-disable svelte/prefer-svelte-reactivity -- Track subscriptions without invalidating their owning effects. */
const unsubscribers = new Map<string, () => void>();
const appliedAt = new Map<string, number>();
const availableIds = new Set<string>();
const deferredLoads = new Set<string>();
/* oxvelte-enable svelte/prefer-svelte-reactivity */
let unsubscribeAvailable: (() => void) | undefined;
let unsubscribeRefresh: (() => void) | undefined;
let queryClient: QueryClient | undefined;

function reconcile(available: Environment[]) {
	availableIds.clear();
	const retry: string[] = [];
	for (const env of available) {
		availableIds.add(env.id);
		if (deferredLoads.delete(env.id) && env.enabled && isEnvironmentOnline(env)) retry.push(env.id);
	}
	if (retry.length > 0) void load(retry, true);

	const removed = Object.keys(environments).filter((id) => !availableIds.has(id));
	if (removed.length === 0) return;
	const next = { ...environments };
	for (const id of removed) {
		unsubscribers.get(id)?.();
		unsubscribers.delete(id);
		appliedAt.delete(id);
		delete next[id];
	}
	environments = next;
}

async function clearVulnerabilityQueries(environmentIds: string[]): Promise<void> {
	const client = queryClient;
	if (!client) return;
	const ids = new Set(environmentIds);
	const filters = { predicate: (query: { queryKey: readonly unknown[] }) => isVulnerabilityQuery(query.queryKey, ids) };
	await client.cancelQueries(filters);
	client.removeQueries(filters);
}

async function setUnavailable(environmentIds: string[]): Promise<void> {
	const next = { ...environments };
	for (const id of environmentIds) next[id] = { status: 'unavailable', features: {} };
	environments = next;
	await clearVulnerabilityQueries(environmentIds);
}

async function markUnavailable(environmentIds: string[]): Promise<void> {
	if (environmentIds.length === 0) return;
	const publicSettings = new Set(environmentIds.map((id) => hashKey(queryKeys.settings.public(id))));
	await queryClient?.cancelQueries({ predicate: ({ queryHash }) => publicSettings.has(queryHash) });
	const remaining = environmentIds.filter((id) => availableIds.has(id));
	if (remaining.length > 0) await setUnavailable(remaining);
}

async function apply(environmentId: string): Promise<void> {
	const state = queryClient?.getQueryState<ResolvedSettings>(queryKeys.settings.public(environmentId));
	const updatedAt = Math.max(state?.dataUpdatedAt ?? 0, state?.errorUpdatedAt ?? 0);
	if (!state || updatedAt === 0 || appliedAt.get(environmentId) === updatedAt) return;
	appliedAt.set(environmentId, updatedAt);
	if (state.status === 'error' || !state.data) {
		await setUnavailable([environmentId]);
		return;
	}
	const features = resolveFeatures(state.data.values);
	environments = { ...environments, [environmentId]: features };
	if (!isFeatureEnabled(features, 'vulnerabilityManagement')) await clearVulnerabilityQueries([environmentId]);
}

function observe(client: QueryClient, environmentId: string) {
	if (unsubscribers.has(environmentId)) return;
	const observer = new QueryObserver(client, {
		...publicSettingsQuery(environmentId),
		refetchOnWindowFocus: false,
		refetchOnReconnect: false
	});
	unsubscribers.set(
		environmentId,
		observer.subscribe(() => void apply(environmentId))
	);
}

function watch(client: QueryClient) {
	unsubscribeRefresh ??= new QueryObserver(client, {
		queryKey: queryKeys.settings.publicAcross,
		queryFn: async () => {
			await fetchFeatures(client, [...unsubscribers.keys()], true);
			return null;
		},
		initialData: null,
		retry: false
	}).subscribe(() => undefined);
}

async function pick(aggregate: Promise<EnvironmentSum<ResolvedSettings>>, environmentId: string): Promise<ResolvedSettings> {
	const { byEnvironment, failedEnvironments } = await aggregate;
	const entry = byEnvironment.find(({ environment }) => environment.id === environmentId);
	if (entry) return entry.data;
	throw new Error(failedEnvironments.find(({ environment }) => environment.id === environmentId)?.message ?? environmentId);
}

async function fetchFeatures(client: QueryClient, environmentIds: string[], force: boolean): Promise<void> {
	if (environmentIds.length === 0) return;
	const { included, excluded } = limitEnvironments(environmentIds.map((id) => ({ id, name: environmentName(id) })));
	let aggregate: Promise<EnvironmentSum<ResolvedSettings>> | undefined;
	const shared = () =>
		(aggregate ??= sumAcrossEnvironments(
			included,
			(scope, config) => settingsService.getPublicSettingsForEnvironment(scope, config),
			emptySettings
		).finally(() => {
			aggregate = undefined;
		}));
	await Promise.all([
		...included.map(({ id }) =>
			client
				.query({ ...publicSettingsQuery(id), queryFn: () => pick(shared(), id), ...(force ? { staleTime: 0 } : {}) })
				.catch(() => undefined)
		),
		fetchFeatures(
			client,
			excluded.map(({ id }) => id),
			force
		)
	]);
}

async function load(environmentIds: string[], force = false): Promise<void> {
	const client = queryClient;
	if (!client) return;
	const pending = environmentIds.filter((id) => {
		// An agent detail request can see a new agent before the environment snapshot does.
		if (!availableIds.has(id)) {
			deferredLoads.add(id);
			return false;
		}
		const status = environments[id]?.status;
		return force || (status !== 'ready' && status !== 'unavailable');
	});
	if (pending.length === 0) return;
	const unknown = pending.filter((id) => !environments[id]?.status);
	if (unknown.length > 0) {
		environments = {
			...environments,
			...Object.fromEntries(unknown.map((id): [string, EnvironmentFeatures] => [id, { status: 'loading', features: {} }]))
		};
	}
	await fetchFeatures(client, pending, force);
	const remaining = pending.filter((id) => availableIds.has(id));
	if (remaining.length === 0) return;
	for (const id of remaining) observe(client, id);
	watch(client);
	await Promise.all(remaining.map(apply));
}

export const featureStore = {
	load,
	markUnavailable,
	refresh: (environmentIds: string[]) => load(environmentIds, true),
	status: (environmentId: string) => environments[environmentId]?.status ?? 'loading',
	isEnabled: (id: FeatureID, environmentId: string) => isFeatureEnabled(environments[environmentId], id),
	isSwarmEnabled: (environmentId: string, swarmActive: boolean) =>
		isSwarmFeatureEnabled(environments[environmentId], swarmActive),
	isSupported: (id: FeatureID, environmentId: string) =>
		environments[environmentId]?.status === 'ready' && environments[environmentId]?.features[id]?.supported === true,
	connect(client: QueryClient) {
		queryClient = client;
		if (unsubscribeAvailable) return;
		reconcile(environmentStore.available);
		unsubscribeAvailable = environmentStore.subscribeAvailable(reconcile);
	},
	clear() {
		unsubscribeAvailable?.();
		unsubscribeAvailable = undefined;
		deferredLoads.clear();
		reconcile([]);
		unsubscribeRefresh?.();
		unsubscribeRefresh = undefined;
		queryClient?.removeQueries({ queryKey: queryKeys.settings.publicAcross, exact: true });
		queryClient = undefined;
	}
};
