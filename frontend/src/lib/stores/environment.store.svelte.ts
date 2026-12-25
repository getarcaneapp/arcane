import { PersistedState } from 'runed';
import { untrack } from 'svelte';

import type { Environment } from '#lib/types/environment.js';
import { isEnvironmentOnline } from '#lib/utils/docker.js';

export const LOCAL_DOCKER_ENVIRONMENT_ID = '0';

export type EnvironmentRef = Pick<Environment, 'id' | 'name'>;

export function isLocalDockerDisabled(env: Environment | null | undefined): boolean {
	return env?.id === LOCAL_DOCKER_ENVIRONMENT_ID && env.localDockerEnabled === false;
}

function createEnvironmentManagementStore() {
	let _availableEnvironments = $state.raw<Environment[]>([]);
	let _initialized = false;
	// Per browser and per tab on purpose: a phone and a desktop, or two tabs, can focus on different environments.
	const _filter = new PersistedState<string[]>('arcane-environment-filter', [], { syncTabs: false });
	// oxvelte-disable-next-line svelte/prefer-svelte-reactivity -- Listener registration is not UI state.
	const _availableListeners = new Set<(environments: Environment[]) => void>();

	let _resolveReadyPromiseFunction: () => void;
	const _readyPromise = new Promise<void>((resolve) => {
		_resolveReadyPromiseFunction = resolve;
	});

	function _updateAvailable(environments: Environment[]): Environment[] {
		const sorted = [...environments].sort((a, b) => {
			if (a.id === LOCAL_DOCKER_ENVIRONMENT_ID) return -1;
			if (b.id === LOCAL_DOCKER_ENVIRONMENT_ID) return 1;
			return 0;
		});
		_availableEnvironments = sorted;
		untrack(() => {
			for (const listener of _availableListeners) listener(sorted);
		});
		return sorted;
	}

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
		initialize: async (environmentsData: Environment[]) => {
			_updateAvailable(environmentsData);
			if (_initialized) return;
			_initialized = true;
			_resolveReadyPromiseFunction();
		},
		applyLiveEnvironments: (environments: Environment[]): string[] => {
			const wasOffline = new Set(
				_availableEnvironments.filter((env) => !isEnvironmentOnline(env)).map((env) => env.id)
			);
			return _updateAvailable(environments)
				.filter((env) => wasOffline.has(env.id) && isEnvironmentOnline(env))
				.map((env) => env.id);
		},
		subscribeAvailable(listener: (environments: Environment[]) => void): () => void {
			_availableListeners.add(listener);
			return () => {
				_availableListeners.delete(listener);
			};
		},
		getLocalEnvironment: () => _availableEnvironments.find((env) => env.id === LOCAL_DOCKER_ENVIRONMENT_ID) || null,
		ready: _readyPromise,
		getShownEnvironments: async (): Promise<EnvironmentRef[]> => {
			await _readyPromise;
			return environmentStore.shown;
		}
	};
}

export const environmentStore = createEnvironmentManagementStore();
