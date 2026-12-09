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
import type { BackupStatus } from '#lib/types/backup.js';
import type { ResourceSearchResult } from '#lib/types/search.js';
import { backupStatusLabel } from '#lib/utils/backups.js';
import { capitalizeFirstLetter, formatDateTimeShort } from '#lib/utils/formatting.js';

import { getContainerStatusLabel } from './containers/container-table.helpers';

type ResourceType = {
	heading: () => string;
	icon: IconType;
	href: (result: ResourceSearchResult) => string;
	/** Text shown beside the name; the raw detail when omitted. */
	detail?: (result: ResourceSearchResult) => string;
	runtime?: 'swarm' | 'podman';
};

const env = (result: ResourceSearchResult) => encodeURIComponent(result.environmentId ?? '');
const status = (result: ResourceSearchResult) => capitalizeFirstLetter(result.detail ?? '');

function backupHref(result: ResourceSearchResult): string {
	if (result.targetId && result.targetType === 'project') {
		return resolve(`/(app)/projects/[projectId]?tab=backups&env=${env(result)}`, {
			projectId: encodeURIComponent(result.targetId)
		});
	}
	if (result.targetId && result.targetType === 'volume') {
		return resolve(`/(app)/volumes/[volumeName]?tab=backups&env=${env(result)}`, {
			volumeName: encodeURIComponent(result.targetId)
		});
	}
	return resolve('/(app)/system/backups');
}

/** Keyed by the resource types of `GET /search`; the order is the order groups are shown in. */
export const resourceTypes: Record<string, ResourceType> = {
	container: {
		heading: () => m.containers(),
		icon: ContainersIcon,
		href: (result) => resolve(`/(app)/containers/[containerId]?env=${env(result)}`, { containerId: result.id }),
		detail: (result) => getContainerStatusLabel(result.detail ?? '')
	},
	project: {
		heading: () => m.projects_title(),
		icon: ProjectsIcon,
		href: (result) => resolve(`/(app)/projects/[projectId]?env=${env(result)}`, { projectId: result.id }),
		detail: status
	},
	image: {
		heading: () => m.images(),
		icon: ImagesIcon,
		href: (result) => resolve(`/(app)/images/[imageId]?env=${env(result)}`, { imageId: result.id })
	},
	'image-build': {
		heading: () => m.builds(),
		icon: HammerIcon,
		href: () => resolve('/(app)/images/builds'),
		detail: status
	},
	volume: {
		heading: () => m.resource_volumes_cap(),
		icon: VolumesIcon,
		href: (result) => resolve(`/(app)/volumes/[volumeName]?env=${env(result)}`, { volumeName: result.id })
	},
	network: {
		heading: () => m.resource_networks_cap(),
		icon: NetworksIcon,
		href: (result) => resolve(`/(app)/networks/[networkId]?env=${env(result)}`, { networkId: result.id })
	},
	backup: {
		heading: () => m.backups(),
		icon: BackupIcon,
		href: backupHref,
		detail: (result) =>
			[backupStatusLabel(result.detail as BackupStatus), result.createdAt && formatDateTimeShort(result.createdAt)]
				.filter(Boolean)
				.join(' · ')
	},
	'gitops-sync': {
		heading: () => m.gitops(),
		icon: GitBranchIcon,
		href: (result) => resolve(`/(app)/gitops?env=${env(result)}`)
	},
	webhook: {
		heading: () => m.webhook_page_title(),
		icon: GlobeIcon,
		href: () => resolve('/(app)/system/webhooks')
	},
	'swarm-service': {
		heading: () => `${m.swarm()} · ${m.services()}`,
		icon: ContainersIcon,
		href: (result) => resolve(`/(app)/swarm/services/[serviceId]?env=${env(result)}`, { serviceId: result.id }),
		runtime: 'swarm'
	},
	'swarm-stack': {
		heading: () => `${m.swarm()} · ${m.swarm_stacks_title()}`,
		icon: LayersIcon,
		href: (result) => resolve(`/(app)/swarm/stacks/[name]?env=${env(result)}`, { name: encodeURIComponent(result.name) }),
		runtime: 'swarm'
	},
	'swarm-node': {
		heading: () => `${m.swarm()} · ${m.nodes()}`,
		icon: UsersIcon,
		href: () => resolve('/(app)/swarm/nodes'),
		detail: status,
		runtime: 'swarm'
	},
	'swarm-config': {
		heading: () => `${m.swarm()} · ${m.swarm_configs_title()}`,
		icon: TemplateIcon,
		href: () => resolve('/(app)/swarm/configs'),
		runtime: 'swarm'
	},
	'swarm-secret': {
		heading: () => `${m.swarm()} · ${m.swarm_secrets_title()}`,
		icon: LockIcon,
		href: () => resolve('/(app)/swarm/secrets'),
		runtime: 'swarm'
	},
	'podman-pod': {
		heading: () => `${m.podman()} · ${m.podman_pods_title()}`,
		icon: ContainersIcon,
		href: (result) => resolve(`/(app)/podman/pods/[id]?env=${env(result)}`, { id: encodeURIComponent(result.id) }),
		detail: status,
		runtime: 'podman'
	},
	'podman-quadlet': {
		heading: () => `${m.podman()} · ${m.podman_quadlets_title()}`,
		icon: FileTextIcon,
		href: (result) => resolve(`/(app)/podman/quadlets/[name]?env=${env(result)}`, { name: encodeURIComponent(result.name) }),
		detail: status,
		runtime: 'podman'
	},
	'podman-secret': {
		heading: () => `${m.podman()} · ${m.podman_secrets_title()}`,
		icon: LockIcon,
		href: () => resolve('/(app)/podman/secrets'),
		runtime: 'podman'
	},
	template: {
		heading: () => m.templates_title(),
		icon: TemplateIcon,
		href: (result) => resolve('/(app)/projects/templates/[id]', { id: result.id })
	},
	registry: {
		heading: () => m.registries_title(),
		icon: RegistryIcon,
		href: (result) => resolve('/(app)/images/registries/[id]', { id: result.id })
	},
	'git-repository': {
		heading: () => m.git_repositories_title(),
		icon: GitBranchIcon,
		href: () => resolve('/(app)/gitops/repositories')
	},
	variable: {
		heading: () => m.variables_title(),
		icon: VariableIcon,
		href: () => resolve('/(app)/projects/variables')
	},
	agent: {
		heading: () => m.environments_title(),
		icon: EnvironmentsIcon,
		href: (result) => resolve('/(app)/agents/[id]', { id: result.id }),
		detail: status
	},
	's3-destination': {
		heading: () => m.s3_destinations_title(),
		icon: BackupIcon,
		href: () => resolve('/(app)/system/backups/s3')
	},
	user: {
		heading: () => m.users_title(),
		icon: UsersIcon,
		href: () => resolve('/(app)/system/users')
	},
	group: {
		heading: () => m.groups(),
		icon: UsersIcon,
		href: (result) => resolve('/(app)/system/groups/[id]', { id: result.id })
	},
	role: {
		heading: () => m.roles_title(),
		icon: ShieldAlertIcon,
		href: (result) => resolve('/(app)/system/roles/[id]', { id: result.id })
	},
	'api-key': {
		heading: () => m.api_key_page_title(),
		icon: ApiKeyIcon,
		href: () => resolve('/(app)/system/api-keys')
	}
};

/** Swarm and Podman types are only asked for where that runtime exists. */
export function searchableResourceTypes(runtimes: { swarm: boolean; podman: boolean }): string[] {
	return Object.entries(resourceTypes)
		.filter(([, type]) => !type.runtime || runtimes[type.runtime])
		.map(([name]) => name);
}
