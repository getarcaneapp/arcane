import type { DeployOptionsPreferences } from '@getarcaneapp/types';

import { saveUserPreferences } from '#lib/utils/user-preferences.js';

import settingsStore from './config-store.svelte.js';
import userStore from './user-store.svelte.js';

export type DeployOptionsState = {
	pullPolicy: NonNullable<DeployOptionsPreferences['pullPolicy']>;
	forceRecreate: boolean;
	removeOrphans: boolean;
	recreateVolumes: boolean;
};

const defaultDeployOptions: DeployOptionsState = {
	pullPolicy: 'missing',
	forceRecreate: false,
	removeOrphans: false,
	recreateVolumes: false
};

function isDeployPullPolicy(value: unknown): value is DeployOptionsState['pullPolicy'] {
	return value === 'missing' || value === 'always' || value === 'never';
}

// recreateVolumes destroys volume data, so it is deliberately left out of the
// persisted options: it must be opted into again after every reload rather than
// silently carrying over to later deployments.
let recreateVolumes = $state(false);

const persisted = $derived<DeployOptionsPreferences>(userStore.current?.preferences?.deployOptions ?? {});
const storedPullPolicy = $derived<DeployOptionsState['pullPolicy']>(
	isDeployPullPolicy(persisted.pullPolicy) ? persisted.pullPolicy : defaultDeployOptions.pullPolicy
);
const forceRecreate = $derived(persisted.forceRecreate === true);
const removeOrphans = $derived(persisted.removeOrphans === true);
const userOverrodePullPolicy = $derived(persisted.userOverrodePullPolicy === true);

const pullPolicy = $derived.by((): DeployOptionsState['pullPolicy'] => {
	const settingsDefault = settingsStore.current?.defaultDeployPullPolicy;
	if (userOverrodePullPolicy || !isDeployPullPolicy(settingsDefault)) {
		return storedPullPolicy;
	}
	return settingsDefault;
});

function persistOptions(patch: Partial<DeployOptionsPreferences>) {
	void saveUserPreferences({
		deployOptions: {
			pullPolicy: storedPullPolicy,
			forceRecreate,
			removeOrphans,
			userOverrodePullPolicy,
			...patch
		}
	});
}

export const deployOptionsStore = {
	get current(): DeployOptionsState {
		return {
			pullPolicy,
			forceRecreate,
			removeOrphans,
			recreateVolumes
		};
	},
	get pullPolicy(): DeployOptionsState['pullPolicy'] {
		return pullPolicy;
	},
	get forceRecreate(): boolean {
		return forceRecreate;
	},
	get removeOrphans(): boolean {
		return removeOrphans;
	},
	get recreateVolumes(): boolean {
		return recreateVolumes;
	},
	setPullPolicy(value: DeployOptionsState['pullPolicy']) {
		if (!isDeployPullPolicy(value)) {
			return;
		}
		persistOptions({ pullPolicy: value, userOverrodePullPolicy: true });
	},
	setForceRecreate(value: boolean) {
		persistOptions({ forceRecreate: value });
	},
	setRemoveOrphans(value: boolean) {
		persistOptions({ removeOrphans: value });
	},
	setRecreateVolumes(value: boolean) {
		recreateVolumes = value;
	},
	toggleForceRecreate() {
		persistOptions({ forceRecreate: !forceRecreate });
	},
	// Consuming read: each deployment spends the recreateVolumes opt-in, so a
	// later deployment cannot silently reuse the destructive consent. Callers
	// deploying a batch must take one snapshot for the whole batch.
	takeRequestOptions(): DeployOptionsState {
		const options = {
			pullPolicy,
			forceRecreate,
			removeOrphans,
			recreateVolumes
		};
		recreateVolumes = false;
		return options;
	}
};
