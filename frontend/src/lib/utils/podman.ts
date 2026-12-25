import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';
import { PODMAN_SYSTEMD_UNIT_LABEL, type PodmanStatus } from '#lib/types/podman.js';
import { environmentHref, readableEnvironments } from '#lib/utils/environments.js';

export type PodmanStateVariant = 'green' | 'red' | 'amber' | 'gray';

export function podmanStateVariant(state: string | undefined): PodmanStateVariant {
	const normalized = state?.split('/', 1)[0]?.toLowerCase();
	if (normalized === 'running' || normalized === 'active') return 'green';
	if (!normalized || normalized.startsWith('not loaded')) return 'gray';
	if (['dead', 'failed', 'error'].includes(normalized)) return 'red';
	if (['exited', 'stopped', 'created', 'paused', 'inactive', 'unknown'].includes(normalized)) return 'gray';
	return 'amber';
}

export function quadletUnitHref(
	labels: Record<string, string> | null | undefined,
	environmentId: string
): string | undefined {
	const unit = labels?.[PODMAN_SYSTEMD_UNIT_LABEL];
	if (!unit || unit.startsWith('podman-compose@')) return undefined;
	return environmentHref(`/podman/quadlets?unit=${encodeURIComponent(unit)}`, environmentId);
}

export function shownPodmanEnvironments(
	statuses: Record<string, PodmanStatus>,
	permission: string,
	supports: (status: PodmanStatus) => boolean = () => true
): EnvironmentRef[] {
	return readableEnvironments(permission).filter((env) => {
		const status = statuses[env.id];
		return status !== undefined && supports(status);
	});
}
