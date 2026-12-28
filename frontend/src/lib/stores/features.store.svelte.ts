import type { EnvironmentRef, FeatureDisabledError } from '@getarcaneapp/types';
import { QueryObserver } from '@tanstack/svelte-query';

import { m } from '#lib/paraglide/messages.js';
import { queryClient } from '#lib/query/client.js';
import { queryKeys } from '#lib/query/query-keys.js';
import { publicSettingsQuery } from '#lib/query/settings.js';
import { emptySettings, settingsService } from '#lib/services/settings-service.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import type { EnvironmentFeatures } from '#lib/types/ui/features.js';
import type { ResolvedSettings } from '#lib/types/ui/settings.js';
import { isEnvironmentOnline } from '#lib/utils/docker.js';
import {
	environmentName,
	limitEnvironments,
	sumAcrossEnvironments,
	type EnvironmentSum
} from '#lib/utils/environments.js';
import { isFeatureEnabled, isSwarmFeatureEnabled, isVulnerabilityQuery, resolveFeatures } from '#lib/utils/features.js';

let environments = $state.raw<Record<string, EnvironmentFeatures>>({});
/* oxvelte-disable svelte/prefer-svelte-reactivity -- Track subscriptions without invalidating their owning effects. */
const unsubscribers = new Map<string, () => void>();
const appliedAt = new Map<string, number>();
const availableIds = new Set<string>();
const queued = new Set<string>();
/* oxvelte-enable svelte/prefer-svelte-reactivity */
let unsubscribeRefresh: (() => void) | undefined;

function reconcile(available: EnvironmentRef[]) {
	availableIds.clear();
	for (const env of available) availableIds.add(env.id);

	const removed = Object.keys(environments).filter((id) => !availableIds.has(id));
	if (removed.length > 0) {
		const next = { ...environments };
		for (const id of removed) {
			unsubscribers.get(id)?.();
			unsubscribers.delete(id);
			appliedAt.delete(id);
			queued.delete(id);
			delete next[id];
		}
		environments = next;
	}
	apply([...availableIds]);
}

function clearVulnerabilityQueries(environmentIds: string[]) {
	const ids = new Set(environmentIds);
	const filters = { predicate: (query: { queryKey: readonly unknown[] }) => isVulnerabilityQuery(query.queryKey, ids) };
	void queryClient.cancelQueries(filters);
	queryClient.removeQueries(filters);
}

async function markUnavailable(environmentIds: string[]): Promise<void> {
	if (environmentIds.length === 0) return;
	const queries = environmentIds.map((id) => queryClient.defaultQueryOptions(publicSettingsQuery(id)));
	const hashes = new Set(queries.map(({ queryHash }) => queryHash));
	await queryClient.cancelQueries({ predicate: ({ queryHash }) => hashes.has(queryHash) });
	const failure = new Error(m.features_unavailable());
	await Promise.all(
		queries.map((query) =>
			queryClient
				.query({ ...query, queryFn: () => Promise.reject(failure), staleTime: 0 })
				.catch(() => queryClient.getQueryCache().build(queryClient, query).setOptions(query))
		)
	);
}

function apply(environmentIds: string[]) {
	let next: Record<string, EnvironmentFeatures> | undefined;
	const disabled: string[] = [];
	for (const id of environmentIds) {
		if (!availableIds.has(id)) continue;
		const state = queryClient.getQueryState<ResolvedSettings>(queryKeys.settings.public(id));
		const updatedAt = Math.max(state?.dataUpdatedAt ?? 0, state?.errorUpdatedAt ?? 0);
		if (!state || updatedAt === 0 || appliedAt.get(id) === updatedAt) continue;
		appliedAt.set(id, updatedAt);
		next ??= { ...environments };
		next[id] =
			state.status === 'error' || !state.data
				? { status: 'unavailable', features: {} }
				: resolveFeatures(state.data.values);
		if (!isFeatureEnabled(next[id], 'vulnerabilityManagement')) disabled.push(id);
		if (environmentStore.available.some((env) => env.id === id && env.enabled && isEnvironmentOnline(env))) observe(id);
	}
	if (next) environments = next;
	if (disabled.length > 0) clearVulnerabilityQueries(disabled);
}

function observe(environmentId: string) {
	if (unsubscribers.has(environmentId)) return;
	const observer = new QueryObserver(queryClient, {
		...publicSettingsQuery(environmentId),
		refetchOnWindowFocus: false,
		refetchOnReconnect: false
	});
	unsubscribers.set(
		environmentId,
		observer.subscribe(() => undefined)
	);
	unsubscribeRefresh ??= new QueryObserver(queryClient, {
		queryKey: queryKeys.settings.publicAcross,
		queryFn: async () => {
			await fetchFeatures([...unsubscribers.keys()], true);
			return null;
		},
		initialData: null,
		retry: false
	}).subscribe(() => undefined);
}

async function pick(
	aggregate: Promise<EnvironmentSum<ResolvedSettings>>,
	environmentId: string
): Promise<ResolvedSettings> {
	const { byEnvironment, failedEnvironments } = await aggregate;
	const entry = byEnvironment.find(({ environment }) => environment.id === environmentId);
	if (entry) return entry.data;
	throw new Error(
		failedEnvironments.find(({ environment }) => environment.id === environmentId)?.message ?? environmentId
	);
}

async function fetchFeatures(environmentIds: string[], force: boolean): Promise<void> {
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
			queryClient
				.query({ ...publicSettingsQuery(id), queryFn: () => pick(shared(), id), ...(force ? { staleTime: 0 } : {}) })
				.catch(() => undefined)
		),
		fetchFeatures(
			excluded.map(({ id }) => id),
			force
		)
	]);
}

async function load(environmentIds: string[], force = false): Promise<void> {
	const pending = environmentIds.filter((id) => {
		if (!availableIds.has(id)) return false;
		const status = environments[id]?.status;
		return force || (status !== 'ready' && status !== 'unavailable');
	});
	if (pending.length === 0) return;
	await fetchFeatures(pending, force);
}

environmentStore.subscribeAvailable(reconcile);
queryClient.getQueryCache().subscribe(({ type, query: { queryKey } }) => {
	const [domain, id, view] = queryKey;
	if (type !== 'updated' || domain !== queryKeys.settings.all[0] || view !== 'public') return;
	if (typeof id !== 'string' || !availableIds.has(id)) return;
	if (queued.size === 0) {
		queueMicrotask(() => {
			const ids = [...queued];
			queued.clear();
			apply(ids);
		});
	}
	queued.add(id);
});

export const featureStore = {
	load,
	markUnavailable,
	refresh: (environmentIds: string[]) => load(environmentIds, true),
	status: (environmentId: string) => environments[environmentId]?.status ?? 'loading',
	isEnabled: (id: FeatureDisabledError['feature'], environmentId: string) =>
		isFeatureEnabled(environments[environmentId], id),
	isSwarmEnabled: (environmentId: string, swarmActive: boolean) =>
		isSwarmFeatureEnabled(environments[environmentId], swarmActive),
	isSupported: (id: FeatureDisabledError['feature'], environmentId: string) =>
		environments[environmentId]?.status === 'ready' && environments[environmentId]?.features[id]?.supported === true,
	clear() {
		reconcile([]);
		unsubscribeRefresh?.();
		unsubscribeRefresh = undefined;
		queryClient.removeQueries({ queryKey: queryKeys.settings.publicAcross, exact: true });
	}
};
