import type { KubeGenerateRequest, QuadletDetail } from '@getarcaneapp/types';

export const PODMAN_STATUS_DEPENDENCY = 'app:podman-status';

export const PODMAN_SYSTEMD_UNIT_LABEL = 'PODMAN_SYSTEMD_UNIT';

export const PODMAN_QUADLET_TYPES: QuadletDetail['type'][] = [
	'container',
	'pod',
	'kube',
	'network',
	'volume',
	'image',
	'build',
	'artifact'
];

export const PODMAN_KUBE_GENERATE_TYPES: NonNullable<KubeGenerateRequest['type']>[] = [
	'pod',
	'deployment',
	'daemonset',
	'job'
];
