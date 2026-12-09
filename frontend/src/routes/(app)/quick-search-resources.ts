import { resolve } from '$app/paths';

import {
	ApiKeyIcon,
	BackupIcon,
	ContainersIcon,
	EnvironmentsIcon,
	FileTextIcon,
	GitBranchIcon,
	GlobeIcon,
	HammerIcon,
	ImagesIcon,
	LayersIcon,
	LockIcon,
	NetworksIcon,
	ProjectsIcon,
	RegistryIcon,
	ShieldAlertIcon,
	TemplateIcon,
	UsersIcon,
	VariableIcon,
	VolumesIcon,
	type IconType
} from '#lib/icons/index.js';
import { m } from '#lib/paraglide/messages.js';
import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';
import type { BackupStatus } from '#lib/types/backup.js';
import type { ImageBuildStatus } from '#lib/types/image.js';
import type { PermissionsManifest } from '#lib/types/role.js';
import type { ResourceSearchResult } from '#lib/types/search.js';
import type { User } from '#lib/types/user.js';
import { canReachShownAccessSurface, hasPermission } from '#lib/utils/auth.js';
import { backupStatusLabel } from '#lib/utils/backups.js';
import { limitEnvironments } from '#lib/utils/environments.js';
import { formatDateTimeShort } from '#lib/utils/formatting.js';

import { getContainerStatusLabel } from './containers/container-table.helpers';
import { buildHistoryStatusLabel } from './images/builds/image-build-history';

type ResourceAccess = {
	user: User | null | undefined;
	accessManifest: PermissionsManifest | null | undefined;
};

type ResourceType = {
	heading: () => string;
	icon: IconType;
	href: (result: ResourceSearchResult, access: ResourceAccess) => string | null;
	/** Text shown beside the name; the raw detail when omitted. */
	detail?: (result: ResourceSearchResult) => string;
	/** Access surfaces that must be reachable (any one) to open results of this type. */
	accessSurfaces: string[];
	/** Environment-scoped list permission used to compute per-resource excluded environments. */
	permission?: string;
	runtime?: 'swarm' | 'podman' | 'podmanQuadlets';
};

const env = (result: ResourceSearchResult) => encodeURIComponent(result.environmentId ?? '');

const statusMessages: Record<string, () => string> = {
	running: () => m.common_running(),
	stopped: () => m.common_stopped(),
	'partially running': () => m.projects_status_partial(),
	deploying: () => m.deploying(),
	stopping: () => m.stopping(),
	restarting: () => m.containers_status_restarting(),
	paused: () => m.paused(),
	exited: () => m.containers_status_exited(),
	created: () => m.common_created(),
	dead: () => m.containers_status_dead(),
	online: () => m.common_online(),
	offline: () => m.common_offline(),
	pending: () => m.common_pending(),
	error: () => m.common_error(),
	active: () => m.common_active(),
	inactive: () => m.inactive(),
	failed: () => m.common_failed(),
	unknown: () => m.common_unknown(),
	manager: () => m.manager(),
	worker: () => m.worker()
};

function statusLabel(result: ResourceSearchResult): string {
	const raw = result.detail ?? '';
	const translate = statusMessages[raw.toLowerCase()];
	return translate ? translate() : raw;
}

function canReach(surfaceId: string, access: ResourceAccess): boolean {
	if (!access.accessManifest?.accessSurfaces?.length) return true;
	return !!access.user && canReachShownAccessSurface(access.accessManifest, surfaceId, access.user);
}

function canReachDetail(surfaceId: string, access: ResourceAccess): boolean {
	return !!access.user && canReachShownAccessSurface(access.accessManifest, surfaceId, access.user);
}

function backupHref(result: ResourceSearchResult, access: ResourceAccess): string | null {
	if (result.targetId && result.targetType === 'project' && canReach('route.projects.detail', access)) {
		return resolve(`/(app)/projects/[projectId]?tab=backups&env=${env(result)}`, {
			projectId: encodeURIComponent(result.targetId)
		});
	}
	if (result.targetId && result.targetType === 'volume' && canReach('route.volumes.detail', access)) {
		return resolve(`/(app)/volumes/[volumeName]?tab=backups&env=${env(result)}`, {
			volumeName: encodeURIComponent(result.targetId)
		});
	}
	if (canReach('settings.category.systembackups', access)) {
		return resolve('/(app)/system/backups');
	}
	return null;
}

/** Keyed by the resource types of `GET /search`; the order is the order groups are shown in. */
export const resourceTypes: Record<string, ResourceType> = {
	container: {
		heading: () => m.containers(),
		icon: ContainersIcon,
		href: (result) => resolve(`/(app)/containers/[containerId]?env=${env(result)}`, { containerId: result.id }),
		detail: (result) => getContainerStatusLabel(result.detail ?? ''),
		accessSurfaces: ['route.containers.detail'],
		permission: 'containers:list'
	},
	project: {
		heading: () => m.projects_title(),
		icon: ProjectsIcon,
		href: (result) => resolve(`/(app)/projects/[projectId]?env=${env(result)}`, { projectId: result.id }),
		detail: statusLabel,
		accessSurfaces: ['route.projects.detail'],
		permission: 'projects:list'
	},
	image: {
		heading: () => m.images(),
		icon: ImagesIcon,
		href: (result) => resolve(`/(app)/images/[imageId]?env=${env(result)}`, { imageId: result.id }),
		accessSurfaces: ['route.images.detail'],
		permission: 'images:list'
	},
	'image-build': {
		heading: () => m.builds(),
		icon: HammerIcon,
		href: (result) => resolve(`/(app)/images/builds?tab=history&build=${encodeURIComponent(result.id)}&env=${env(result)}`),
		detail: (result) => buildHistoryStatusLabel(result.detail as ImageBuildStatus),
		accessSurfaces: ['route.images.builds'],
		permission: 'images:list'
	},
	volume: {
		heading: () => m.resource_volumes_cap(),
		icon: VolumesIcon,
		href: (result) => resolve(`/(app)/volumes/[volumeName]?env=${env(result)}`, { volumeName: result.id }),
		accessSurfaces: ['route.volumes.detail'],
		permission: 'volumes:list'
	},
	network: {
		heading: () => m.resource_networks_cap(),
		icon: NetworksIcon,
		href: (result) => resolve(`/(app)/networks/[networkId]?env=${env(result)}`, { networkId: result.id }),
		accessSurfaces: ['route.networks.detail'],
		permission: 'networks:list'
	},
	backup: {
		heading: () => m.backups(),
		icon: BackupIcon,
		href: backupHref,
		detail: (result) =>
			[backupStatusLabel(result.detail as BackupStatus), result.createdAt && formatDateTimeShort(result.createdAt)]
				.filter(Boolean)
				.join(' · '),
		accessSurfaces: ['route.volumes.detail', 'route.projects.detail', 'settings.category.systembackups'],
		permission: 'volumes:read'
	},
	'gitops-sync': {
		heading: () => m.gitops(),
		icon: GitBranchIcon,
		href: (result) => resolve(`/(app)/gitops?env=${env(result)}`),
		accessSurfaces: ['route.gitops'],
		permission: 'gitops:list'
	},
	webhook: {
		heading: () => m.webhook_page_title(),
		icon: GlobeIcon,
		href: () => resolve('/(app)/system/webhooks'),
		accessSurfaces: ['settings.category.webhooks'],
		permission: 'webhooks:list'
	},
	'swarm-service': {
		heading: () => `${m.swarm()} · ${m.services()}`,
		icon: ContainersIcon,
		href: (result) => resolve(`/(app)/swarm/services/[serviceId]?env=${env(result)}`, { serviceId: result.id }),
		accessSurfaces: ['route.swarm.services.detail'],
		permission: 'swarm-services:list',
		runtime: 'swarm'
	},
	'swarm-stack': {
		heading: () => `${m.swarm()} · ${m.swarm_stacks_title()}`,
		icon: LayersIcon,
		href: (result) => resolve(`/(app)/swarm/stacks/[name]?env=${env(result)}`, { name: encodeURIComponent(result.name) }),
		accessSurfaces: ['route.swarm.stacks.detail'],
		permission: 'swarm-stacks:list',
		runtime: 'swarm'
	},
	'swarm-node': {
		heading: () => `${m.swarm()} · ${m.nodes()}`,
		icon: UsersIcon,
		href: () => resolve('/(app)/swarm/nodes'),
		detail: statusLabel,
		accessSurfaces: ['route.swarm.nodes'],
		permission: 'swarm-nodes:list',
		runtime: 'swarm'
	},
	'swarm-config': {
		heading: () => `${m.swarm()} · ${m.swarm_configs_title()}`,
		icon: TemplateIcon,
		href: () => resolve('/(app)/swarm/configs'),
		accessSurfaces: ['route.swarm.configs'],
		permission: 'swarm-configs:list',
		runtime: 'swarm'
	},
	'swarm-secret': {
		heading: () => `${m.swarm()} · ${m.swarm_secrets_title()}`,
		icon: LockIcon,
		href: () => resolve('/(app)/swarm/secrets'),
		accessSurfaces: ['route.swarm.secrets'],
		permission: 'swarm-secrets:list',
		runtime: 'swarm'
	},
	'podman-pod': {
		heading: () => `${m.podman()} · ${m.podman_pods_title()}`,
		icon: ContainersIcon,
		href: (result) => resolve(`/(app)/podman/pods/[id]?env=${env(result)}`, { id: encodeURIComponent(result.id) }),
		detail: statusLabel,
		accessSurfaces: ['route.podman.pods.detail'],
		permission: 'podman-pods:list',
		runtime: 'podman'
	},
	'podman-quadlet': {
		heading: () => `${m.podman()} · ${m.podman_quadlets_title()}`,
		icon: FileTextIcon,
		href: (result) => resolve(`/(app)/podman/quadlets/[name]?env=${env(result)}`, { name: encodeURIComponent(result.name) }),
		detail: statusLabel,
		accessSurfaces: ['route.podman.quadlets.detail'],
		permission: 'podman-quadlets:list',
		runtime: 'podmanQuadlets'
	},
	'podman-secret': {
		heading: () => `${m.podman()} · ${m.podman_secrets_title()}`,
		icon: LockIcon,
		href: () => resolve('/(app)/podman/secrets'),
		accessSurfaces: ['route.podman.secrets'],
		permission: 'podman-secrets:list',
		runtime: 'podman'
	},
	template: {
		heading: () => m.templates_title(),
		icon: TemplateIcon,
		href: (result) => resolve('/(app)/projects/templates/[id]', { id: result.id }),
		accessSurfaces: ['route.projects.templates.detail']
	},
	registry: {
		heading: () => m.registries_title(),
		icon: RegistryIcon,
		href: (result, access) =>
			canReachDetail('route.images.registries.browse', access)
				? resolve('/(app)/images/registries/[id]', { id: result.id })
				: resolve('/(app)/images/registries'),
		accessSurfaces: ['route.images.registries']
	},
	'git-repository': {
		heading: () => m.git_repositories_title(),
		icon: GitBranchIcon,
		href: () => resolve('/(app)/gitops/repositories'),
		accessSurfaces: ['route.gitops.repositories']
	},
	variable: {
		heading: () => m.variables_title(),
		icon: VariableIcon,
		href: () => resolve('/(app)/projects/variables'),
		accessSurfaces: ['route.projects.variables']
	},
	agent: {
		heading: () => m.environments_title(),
		icon: EnvironmentsIcon,
		href: (result) => resolve('/(app)/agents/[id]', { id: result.id }),
		detail: statusLabel,
		accessSurfaces: ['route.environments.detail']
	},
	's3-destination': {
		heading: () => m.s3_destinations_title(),
		icon: BackupIcon,
		href: () => resolve('/(app)/system/backups/s3'),
		accessSurfaces: ['settings.category.s3destinations']
	},
	user: {
		heading: () => m.users_title(),
		icon: UsersIcon,
		href: () => resolve('/(app)/system/users'),
		accessSurfaces: ['settings.category.users']
	},
	group: {
		heading: () => m.groups(),
		icon: UsersIcon,
		href: (result, access) =>
			canReachDetail('route.settings.groups.detail', access)
				? resolve('/(app)/system/groups/[id]', { id: result.id })
				: resolve('/(app)/system/groups'),
		accessSurfaces: ['settings.category.groups']
	},
	role: {
		heading: () => m.roles_title(),
		icon: ShieldAlertIcon,
		href: (result, access) =>
			canReachDetail('route.settings.roles.detail', access)
				? resolve('/(app)/system/roles/[id]', { id: result.id })
				: resolve('/(app)/system/roles'),
		accessSurfaces: ['settings.category.roles']
	},
	'api-key': {
		heading: () => m.api_key_page_title(),
		icon: ApiKeyIcon,
		href: () => resolve('/(app)/system/api-keys'),
		accessSurfaces: ['settings.category.apikeys']
	}
};

/** Only ask for resource types whose runtime exists and whose destination page the caller can open. */
export function searchableResourceTypes(
	options: ResourceAccess & { swarm: boolean; podman: boolean; podmanQuadlets: boolean }
): string[] {
	return Object.entries(resourceTypes)
		.filter(([, type]) => {
			if (type.runtime && !options[type.runtime]) return false;
			return type.accessSurfaces.some((surfaceId) => canReach(surfaceId, options));
		})
		.map(([name]) => name);
}

/** Environments excluded by `allEnvironmentsLimit` for at least one searchable type, after per-type permission filtering. */
export function excludedSearchEnvironments(environments: EnvironmentRef[], types: string[]): EnvironmentRef[] {
	const excluded = new Map<string, EnvironmentRef>();
	for (const name of types) {
		const permission = resourceTypes[name]?.permission;
		if (!permission) continue;
		const readable = environments.filter((environment) => hasPermission(permission, environment.id));
		for (const environment of limitEnvironments(readable).excluded) {
			excluded.set(environment.id, environment);
		}
	}
	return [...excluded.values()];
}
