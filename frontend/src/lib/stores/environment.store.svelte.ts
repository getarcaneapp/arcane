import { PersistedState } from 'runed';
import { untrack } from 'svelte';

import { queryClient } from '#lib/query/client.js';
import { queryKeys } from '#lib/query/query-keys.js';
import type { Paginated } from '#lib/types/base.js';
import type { Environment } from '#lib/types/environment.js';
import { isEnvironmentOnline } from '#lib/utils/docker.js';

export const LOCAL_DOCKER_ENVIRONMENT_ID = '0';
export const ALL_ENVIRONMENTS_REQUEST = { pagination: { page: 1, limit: -1 } };

export type EnvironmentRef = Pick<Environment, 'id' | 'name'>;

export function isLocalDockerDisabled(env: Environment | null | undefined): boolean {
	return env?.id === LOCAL_DOCKER_ENVIRONMENT_ID && env.localDockerEnabled === false;
}

function createEnvironmentManagementStore() {
	const _listKey = queryKeys.environments.list(ALL_ENVIRONMENTS_REQUEST);
	let _loadedEnvironments = $state.raw<Environment[]>([]);
	const _availableEnvironments = $derived(
		[..._loadedEnvironments].sort(
			(a, b) => Number(b.id === LOCAL_DOCKER_ENVIRONMENT_ID) - Number(a.id === LOCAL_DOCKER_ENVIRONMENT_ID)
		)
	);
	// Per browser and per tab on purpose: a phone and a desktop, or two tabs, can focus on different environments.
	const _filter = new PersistedState<string[]>('arcane-environment-filter', [], { syncTabs: false });
	// oxvelte-disable-next-line svelte/prefer-svelte-reactivity -- Listener registration is not UI state.
	const _availableListeners = new Set<(environments: Environment[]) => void>();

	function _setLoaded(environments: Environment[]) {
		_loadedEnvironments = environments;
		untrack(() => {
			for (const listener of _availableListeners) listener(_availableEnvironments);
		});
	}

	function setAvailable(environments: Environment[]) {
		queryClient.setQueryData<Paginated<Environment>>(_listKey, {
			data: environments,
			pagination: {
				totalPages: 1,
				totalItems: environments.length,
				currentPage: 1,
				itemsPerPage: environments.length
			}
		});
	}

	queryClient.setQueryDefaults(_listKey, { gcTime: Infinity });
	queryClient.getQueryCache().subscribe(({ type, query: { queryKey } }) => {
		if (type !== 'updated' || queryKey[0] !== _listKey[0] || queryKey[1] !== _listKey[1]) return;
		const loaded = queryClient.getQueryData<Paginated<Environment>>(_listKey)?.data;
		if (loaded && loaded !== _loadedEnvironments) _setLoaded(loaded);
	});

	const _enabledEnvironments = $derived(
		_availableEnvironments
			.filter((env) => env.enabled)
			.sort((a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id))
	);
	const _filterableEnvironments = $derived(_enabledEnvironments.filter((env) => !isLocalDockerDisabled(env)));
	const _pickedIds = $derived.by(() => {
		const ids = _filter.current;
		return new Set(Array.isArray(ids) ? ids : []);
	});

	// Picks that no longer exist are ignored, and picking nothing or everything means no filter.
	const _shownEnvironments = $derived.by(() => {
		if (_pickedIds.size === 0) return _filterableEnvironments;
		const picked = _filterableEnvironments.filter((env) => _pickedIds.has(env.id));
		return picked.length === 0 ? _filterableEnvironments : picked;
	});
	const _shownIds = $derived(_shownEnvironments.map((env) => env.id));
	const _filteredIds = $derived(_shownEnvironments.length === _filterableEnvironments.length ? [] : _shownIds);
	const _shownKey = $derived(_shownIds.join(','));

	return {
		get available(): Environment[] {
			return _availableEnvironments;
		},
		/** Enabled environments, including a local environment whose Docker is turned off; use for permissions and settings. */
		get enabled(): EnvironmentRef[] {
			return _enabledEnvironments;
		},
		/** Environments whose Docker resources the UI can show; the global filter picks from these. */
		get filterable(): Environment[] {
			return _filterableEnvironments;
		},
		/** IDs the global filter narrows `shown` to; empty when every environment is shown. */
		get filter(): string[] {
			return _filteredIds;
		},
		setFilter(environmentIds: string[]) {
			const picked = new Set(environmentIds);
			// Everything picked is stored as no filter, so an environment added later is shown too.
			_filter.current = _filterableEnvironments.every((env) => picked.has(env.id)) ? [] : environmentIds;
		},
		/** Environments whose Docker resources the UI shows: the filterable ones, narrowed by the global filter. */
		get shown(): EnvironmentRef[] {
			return _shownEnvironments;
		},
		get shownKey(): string {
			return _shownKey;
		},
		setAvailable,
		clear: () => _setLoaded([]),
		applyLiveEnvironments: (environments: Environment[]): string[] => {
			const wasOffline = new Set(
				_availableEnvironments.filter((env) => !isEnvironmentOnline(env)).map((env) => env.id)
			);
			setAvailable(environments);
			return _availableEnvironments
				.filter((env) => wasOffline.has(env.id) && isEnvironmentOnline(env))
				.map((env) => env.id);
		},
		subscribeAvailable(listener: (environments: Environment[]) => void): () => void {
			_availableListeners.add(listener);
			return () => {
				_availableListeners.delete(listener);
			};
		},
		getLocalEnvironment: () => _availableEnvironments.find((env) => env.id === LOCAL_DOCKER_ENVIRONMENT_ID) || null
	};
}

export const environmentStore = createEnvironmentManagementStore();
