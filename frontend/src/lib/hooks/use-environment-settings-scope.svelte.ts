import { refreshAll } from '$app/navigation';
import { page } from '$app/state';
import type { EnvironmentFailure, Settings } from '@getarcaneapp/types';
import { createQuery, hashKey, useQueryClient } from '@tanstack/svelte-query';
import { SvelteSet } from 'svelte/reactivity';

import { m } from '#lib/paraglide/messages.js';
import { environmentSettingsAcrossQuery } from '#lib/query/environments.js';
import { queryKeys } from '#lib/query/query-keys.js';
import { settingsService } from '#lib/services/settings-service.js';
import { environmentStore, isLocalDockerDisabled } from '#lib/stores/environment.store.svelte.js';
import { featureStore } from '#lib/stores/features.store.svelte.js';
import type { ResolvedSettings } from '#lib/types/ui/settings.js';
import { extractApiErrorMessage } from '#lib/utils/api.js';
import { hasPermission } from '#lib/utils/auth.js';
import { isEnvironmentOnline, resolveEnvironmentStatus } from '#lib/utils/docker.js';
import { settleAcrossEnvironments } from '#lib/utils/environments.js';

export function useEnvironmentSettingsScope(permissions: () => string[]) {
	const queryClient = useQueryClient();
	let revision = $state(0);
	const selectedId = $derived(page.url.searchParams.get('env') ?? '');
	const readable = $derived(
		environmentStore.enabled.filter((env) =>
			['environment-settings:read', ...permissions()].every((permission) => hasPermission(permission, env.id))
		)
	);
	const permitted = $derived(environmentStore.available.filter((env) => readable.some((ref) => ref.id === env.id)));
	const candidates = $derived(permitted.filter((env) => !selectedId || env.id === selectedId));
	// Settings remain available on a manager without local Docker.
	const offlineIds = $derived(
		new SvelteSet(
			permitted.filter((env) => !isEnvironmentOnline(env) && !isLocalDockerDisabled(env)).map((env) => env.id)
		)
	);
	const online = $derived(candidates.filter((env) => !offlineIds.has(env.id)));
	const onlineScope = $derived(online.map((env) => env.id).join(','));
	const results = createQuery(() => {
		const environments = online;
		return {
			...environmentSettingsAcrossQuery(queryClient, environments),
			enabled: environments.length > 0,
			refetchOnWindowFocus: false,
			refetchOnReconnect: false
		};
	});
	const pending = $derived(online.length > 0 && results.isPending);
	const entries = $derived(
		online.flatMap((environment) => {
			const settings = results.data?.byEnvironment.find((entry) => entry.environment.id === environment.id)?.data;
			return settings ? [{ environment, settings }] : [];
		})
	);
	const environments = $derived.by(() => {
		const unavailable = new SvelteSet(offlineIds);
		if (!pending) {
			for (const env of online) {
				if (!entries.some((entry) => entry.environment.id === env.id)) unavailable.add(env.id);
			}
		}
		return readable.map((env) => ({ ...env, offline: unavailable.has(env.id) }));
	});
	const failedEnvironments = $derived(
		candidates.flatMap((environment): EnvironmentFailure[] => {
			if (offlineIds.has(environment.id)) {
				const status = resolveEnvironmentStatus(environment);
				return [{ environment, message: status === 'pending' ? m.common_pending() : m.common_offline() }];
			}
			if (pending || entries.some((entry) => entry.environment.id === environment.id)) return [];
			const failure = results.data?.failedEnvironments.find((entry) => entry.environment.id === environment.id);
			return [{ environment, message: failure?.message ?? extractApiErrorMessage(results.error) }];
		})
	);
	const first = $derived(entries[0]?.settings);

	function environmentScoped(settings: ResolvedSettings, changes: Partial<Settings>): Partial<Settings> {
		return Object.fromEntries(
			Object.entries(changes).filter(([key]) => settings.meta[key as keyof Settings]?.scope === 'environment')
		) as Partial<Settings>;
	}

	async function save(changes: Partial<Settings>) {
		const managerEnvironmentId = entries[0]?.environment.id;
		await settleAcrossEnvironments(
			entries.map(({ environment }) => environment),
			(environmentId) => {
				const settings = entries.find(({ environment }) => environment.id === environmentId)!.settings;
				return settingsService.updateSettingsForEnvironment(
					environmentId,
					settings,
					environmentId === managerEnvironmentId ? changes : environmentScoped(settings, changes)
				);
			}
		);
		const environmentIds = entries.map(({ environment }) => environment.id);
		const settingsKeys = new SvelteSet<string>();
		for (const id of environmentIds) {
			settingsKeys.add(hashKey(queryKeys.environments.settings(id)));
			if (id !== onlineScope) settingsKeys.add(hashKey(queryKeys.environments.settingsAcross(id)));
		}
		await queryClient.invalidateQueries({ predicate: ({ queryHash }) => settingsKeys.has(queryHash) });
		await queryClient.invalidateQueries({ queryKey: queryKeys.jobs.all });
		await queryClient.invalidateQueries({ queryKey: queryKeys.environments.settingsAcross(onlineScope) });
		await queryClient.invalidateQueries({ queryKey: queryKeys.environments.all });
		// Public settings also carry values other pages read, such as the dashboard disk thresholds.
		await featureStore.refresh(environmentIds);
		await refreshAll();
		revision++;
	}

	return {
		get selectedId() {
			return selectedId;
		},
		get environments() {
			return environments;
		},
		get entries() {
			return entries;
		},
		get isLoading() {
			return pending;
		},
		get failedEnvironments() {
			return failedEnvironments;
		},
		get primaryId() {
			return entries[0]?.environment.id ?? selectedId;
		},
		get version() {
			return `${selectedId}:${revision}`;
		},
		get settings() {
			return first;
		},
		get values() {
			return first?.values;
		},
		lock: (key: keyof Settings) => entries.find(({ settings }) => settings.meta[key]?.locked)?.settings.meta[key],
		get retry() {
			return failedEnvironments.some(({ environment }) => !offlineIds.has(environment.id))
				? results.refetch
				: undefined;
		},
		save
	};
}
