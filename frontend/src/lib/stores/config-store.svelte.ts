import type { Settings } from '@getarcaneapp/types';

import { DEFAULT_CACHE_MINUTES, queryClient } from '#lib/query/client.js';
import { queryKeys } from '#lib/query/query-keys.js';
import { emptySettings, settingsService } from '#lib/services/settings-service.js';
import { LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
import type { ResolvedSettings } from '#lib/types/ui/settings.js';

let resolved = $state.raw<ResolvedSettings>();

const mergedKey = queryKeys.settings.byEnvironment(LOCAL_DOCKER_ENVIRONMENT_ID);
const publicKey = queryKeys.settings.public(LOCAL_DOCKER_ENVIRONMENT_ID);
queryClient.setQueryDefaults(mergedKey, { gcTime: Infinity });
queryClient.getQueryCache().subscribe(({ type, query: { queryKey } }) => {
	const [domain, environmentId] = queryKey;
	if (type !== 'updated' || domain !== mergedKey[0] || environmentId !== LOCAL_DOCKER_ENVIRONMENT_ID) return;
	const loaded =
		queryClient.getQueryData<ResolvedSettings>(mergedKey) ?? queryClient.getQueryData<ResolvedSettings>(publicKey);
	if (!loaded || loaded === resolved) return;
	resolved = loaded;
	queryClient.setDefaultOptions({
		queries: {
			...queryClient.getDefaultOptions().queries,
			gcTime: (Number(loaded.values.frontendCacheMinutes) || DEFAULT_CACHE_MINUTES) * 60_000
		}
	});
});

const save = async (changes: Partial<Settings>) => {
	const base = resolved ?? (await settingsService.getSettingsForEnvironmentMerged(LOCAL_DOCKER_ENVIRONMENT_ID));
	const updated = await settingsService.updateSettingsForEnvironment(LOCAL_DOCKER_ENVIRONMENT_ID, base, changes);
	queryClient.setQueryData(mergedKey, updated);
	return updated;
};

const lock = (key: keyof Settings) => {
	const meta = resolved?.meta[key];
	return meta?.locked ? meta : undefined;
};

export default {
	get current() {
		return resolved?.values;
	},
	get resolved() {
		return resolved;
	},
	get runtime() {
		return (resolved ?? emptySettings).runtime;
	},
	get readOnly() {
		return resolved?.readOnly ?? false;
	},
	lock,
	isLocked(key: keyof Settings) {
		return lock(key) !== undefined;
	},
	save
};
