import type { EnvironmentFailure, EnvironmentRef, SwarmRuntimeStatus } from '@getarcaneapp/types';

import { hasPermission } from '#lib/utils/auth.js';
import { environmentScope, readableEnvironments, type EnvironmentSum } from '#lib/utils/environments.js';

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
	if (managers.length === 0 && status.failedEnvironments.length > 0) {
		const unanswered = status.failedEnvironments.map(({ environment }) => environment);
		return {
			environments: unanswered,
			managers: unanswered,
			failedEnvironments: status.failedEnvironments,
			scope: environmentScope(unanswered)
		};
	}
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
