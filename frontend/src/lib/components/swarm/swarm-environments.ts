import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';
import type { SwarmRuntimeStatus } from '#lib/types/swarm.js';
import { hasPermission } from '#lib/utils/auth.js';
import {
	environmentScope,
	readableEnvironments,
	type EnvironmentFailure,
	type EnvironmentSum
} from '#lib/utils/environments.js';

export type SwarmEnvironments = {
	environments: EnvironmentRef[];
	managers: EnvironmentRef[];
	failedEnvironments: EnvironmentFailure[];
	scope: string;
};

export function swarmReadableEnvironments(permission: string): EnvironmentRef[] {
	return readableEnvironments(permission).filter((environment) => hasPermission('swarm:read', environment.id));
}

export function selectSwarmEnvironments(
	readable: EnvironmentRef[],
	status: EnvironmentSum<SwarmRuntimeStatus>
): SwarmEnvironments {
	const clusterIds = new Map(status.byEnvironment.map((entry) => [entry.environment.id, entry.data.clusterId]));
	const managers = readable.filter((environment) => clusterIds.get(environment.id));
	const clusters = new Set<string>();
	const environments = managers.filter((environment) => {
		const clusterId = clusterIds.get(environment.id) ?? '';
		if (clusters.has(clusterId)) return false;
		clusters.add(clusterId);
		return true;
	});
	return {
		environments,
		managers,
		failedEnvironments: status.failedEnvironments,
		scope: environmentScope(environments)
	};
}
