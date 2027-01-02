import type { GetHostMetricsRange, User } from '@getarcaneapp/types';

import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
import type { HelperImage } from '#lib/utils/registry.js';

function stableSerialize(value: unknown): string {
	if (value === null || value === undefined) return 'null';
	if (typeof value !== 'object') return JSON.stringify(value);
	if (Array.isArray(value)) return `[${value.map((entry) => stableSerialize(entry)).join(',')}]`;

	const entries = Object.entries(value as Record<string, unknown>)
		.filter(([, entry]) => entry !== undefined)
		.sort(([a], [b]) => a.localeCompare(b));

	return `{${entries.map(([key, entry]) => `${JSON.stringify(key)}:${stableSerialize(entry)}`).join(',')}}`;
}

export const queryKeys = {
	plugins: {
		store: () => ['plugins', 'store'] as const,
		list: (scope: string) => ['plugins', scope, 'list'] as const,
		page: (scope: string, id: string) => ['plugins', scope, 'page', id] as const
	},
	swarm: {
		info: (environmentId: string) => ['swarm', environmentId, 'info'] as const,
		status: (environmentId: string) => ['swarm', environmentId, 'status'] as const,
		joinTokens: (environmentId: string) => ['swarm', environmentId, 'join-tokens'] as const,
		unlockKey: (environmentId: string) => ['swarm', environmentId, 'unlock-key'] as const,
		joinCandidates: (environmentId: string | null, user: Pick<User, 'id' | 'permissionsByEnv'> | null) =>
			['swarm', environmentId, 'join-candidates', user?.id ?? null, stableSerialize(user?.permissionsByEnv)] as const,
		serviceTasks: (environmentId: string, serviceId: string) =>
			['swarm', environmentId, 'service-tasks', serviceId] as const,
		services: (scope: string, options: SearchPaginationSortRequest) =>
			['swarm', scope, 'services', stableSerialize(options)] as const,
		tasks: (scope: string, nodeId: string, options: SearchPaginationSortRequest) =>
			['swarm', scope, 'tasks', nodeId, stableSerialize(options)] as const,
		stacks: (scope: string, options: SearchPaginationSortRequest) =>
			['swarm', scope, 'stacks', stableSerialize(options)] as const,
		nodes: (scope: string, options: SearchPaginationSortRequest) =>
			['swarm', scope, 'nodes', stableSerialize(options)] as const,
		configs: (scope: string, options: SearchPaginationSortRequest) =>
			['swarm', scope, 'configs', stableSerialize(options)] as const,
		secrets: (scope: string, options: SearchPaginationSortRequest) =>
			['swarm', scope, 'secrets', stableSerialize(options)] as const,
		listPrefix: (scope: string, kind: 'services' | 'tasks' | 'stacks' | 'nodes' | 'configs' | 'secrets') =>
			['swarm', scope, kind] as const,
		service: (environmentId: string, serviceId: string) => ['swarm', environmentId, 'service', serviceId] as const,
		stack: (environmentId: string, name: string) => ['swarm', environmentId, 'stack', name] as const,
		stackSource: (environmentId: string, name: string) => ['swarm', environmentId, 'stack', name, 'source'] as const,
		stackServices: (environmentId: string, name: string, options: SearchPaginationSortRequest) =>
			['swarm', environmentId, 'stack', name, 'services', stableSerialize(options)] as const,
		stackTasks: (environmentId: string, name: string, options: SearchPaginationSortRequest) =>
			['swarm', environmentId, 'stack', name, 'tasks', stableSerialize(options)] as const
	},
	podman: {
		environment: (environmentId: string) => ['podman', environmentId] as const,
		status: (environmentId: string) => ['podman', environmentId, 'status'] as const,
		info: (environmentId: string) => ['podman', environmentId, 'info'] as const,
		podsAll: ['podman-pods'] as const,
		podsPrefix: (scope: string) => ['podman-pods', scope] as const,
		pods: (scope: string, options: SearchPaginationSortRequest) =>
			['podman-pods', scope, stableSerialize(options)] as const,
		quadletsAll: ['podman-quadlets'] as const,
		quadletsPrefix: (scope: string) => ['podman-quadlets', scope] as const,
		quadlets: (scope: string, options: SearchPaginationSortRequest) =>
			['podman-quadlets', scope, stableSerialize(options)] as const,
		secretsPrefix: (scope: string) => ['podman-secrets', scope] as const,
		secrets: (scope: string, options: SearchPaginationSortRequest) =>
			['podman-secrets', scope, stableSerialize(options)] as const,
		pod: (environmentId: string, podId: string) => ['podman', environmentId, 'pods', podId] as const,
		podTop: (environmentId: string, podId: string) => ['podman', environmentId, 'pods', podId, 'top'] as const,
		quadlet: (environmentId: string, name: string) => ['podman', environmentId, 'quadlets', name] as const,
		quadletFile: (environmentId: string, name: string) => ['podman', environmentId, 'quadlets', name, 'file'] as const,
		kubeNetworks: (environmentId: string) => ['podman', environmentId, 'kube', 'networks'] as const,
		kubeGenerateSources: (environmentId: string) => ['podman', environmentId, 'kube', 'generate-sources'] as const
	},
	jobs: {
		all: ['environment-jobs'] as const,
		list: (environmentId: string) => ['environment-jobs', environmentId] as const,
		schedules: (environmentId: string) => ['environment-jobs', environmentId, 'schedules'] as const,
		automations: (environmentId: string) => ['environment-jobs', environmentId, 'automations'] as const,
		runs: (environmentId: string, jobId: string, page: number) => ['job-runs', environmentId, jobId, page] as const,
		run: (environmentId: string, jobId: string, runId: string | undefined) =>
			['job-run', environmentId, jobId, runId] as const
	},
	backupActivities: {
		active: (environmentId: string, resourceKey: string, discoverFromHistory: boolean) =>
			['backup-activities', environmentId, resourceKey, discoverFromHistory] as const
	},
	volumeBackupPolicies: {
		list: (environmentId: string, volumeName: string) => ['volume-backup-policies', environmentId, volumeName] as const
	},
	auth: {
		all: ['auth'] as const,
		logout: () => ['auth', 'logout'] as const,
		sessionBootstrap: () => ['auth', 'session-bootstrap'] as const,
		autoLoginConfig: () => ['auth', 'auto-login-config'] as const,
		autoLoginAttempt: () => ['auth', 'auto-login-attempt'] as const,
		passkeys: () => ['auth', 'passkeys'] as const,
		passkeyCapabilities: () => ['auth', 'passkey-capabilities'] as const,
		mfaStatus: () => ['auth', 'mfa-status'] as const
	},
	search: {
		resources: (scope: string, query: string, types: string[]) =>
			['search', 'resources', scope, query, types.join(',')] as const
	},
	settings: {
		all: ['settings'] as const,
		byEnvironment: (environmentId: string) => ['settings', environmentId] as const,
		public: (environmentId: string) => ['settings', environmentId, 'public'] as const,
		publicAcross: ['settings-public-across'] as const,
		categories: () => ['settings-categories'] as const
	},
	roles: {
		root: ['roles'] as const,
		all: () => ['roles', 'all'] as const,
		list: (options: SearchPaginationSortRequest) => ['roles', 'list', stableSerialize(options)] as const,
		detail: (roleId: string) => ['roles', 'detail', roleId] as const,
		permissionsManifest: () => ['roles', 'permissions-manifest'] as const
	},
	groups: {
		root: ['groups'] as const,
		list: (options: SearchPaginationSortRequest) => ['groups', 'list', stableSerialize(options)] as const,
		detail: (groupId: string) => ['groups', 'detail', groupId] as const,
		members: (groupId: string) => ['groups', 'detail', groupId, 'members'] as const,
		roles: (groupId: string) => ['groups', 'detail', groupId, 'roles'] as const,
		idpMappings: (groupId?: string) => ['groups', 'idp-mappings', groupId ?? 'all'] as const
	},
	users: {
		all: ['users'] as const,
		list: (options: SearchPaginationSortRequest) => ['users', stableSerialize(options)] as const
	},
	apiKeys: {
		all: ['api-keys'] as const,
		mine: () => ['api-keys', 'mine'] as const,
		list: (options: SearchPaginationSortRequest) => ['api-keys', stableSerialize(options)] as const
	},
	federatedCredentials: {
		all: ['federated-credentials'] as const,
		list: (options: SearchPaginationSortRequest) => ['federated-credentials', stableSerialize(options)] as const
	},
	environments: {
		all: ['environments'] as const,
		list: (options: SearchPaginationSortRequest) => ['environments', stableSerialize(options)] as const,
		detail: (environmentId: string) => ['environment', environmentId] as const,
		settingsAll: ['environment-settings'] as const,
		settings: (environmentId: string) => ['environment-settings', environmentId] as const,
		settingsAcross: (scope: string) => ['environment-settings', scope, 'across'] as const,
		enrollmentTokens: ['enrollment-tokens'] as const
	},
	gitRepositories: {
		all: ['git-repositories'] as const,
		list: (options: SearchPaginationSortRequest) => ['git-repositories', stableSerialize(options)] as const,
		branches: (repositoryId: string) => ['git-repositories', 'branches', repositoryId] as const,
		credentials: ['git-repositories', 'credentials'] as const,
		files: (repositoryId: string, branch: string, path: string) =>
			['git-repository-files', repositoryId, branch, path] as const
	},
	containerRegistries: {
		all: ['container-registries'] as const,
		list: (options: SearchPaginationSortRequest) => ['container-registries', stableSerialize(options)] as const,
		pullUsage: () => ['container-registries', 'pull-usage'] as const,
		helperImageVersions: (environmentId: string, image: HelperImage, registry: string) =>
			['container-registries', 'helper-image-versions', environmentId, image, registry] as const,
		detail: (registryId: string) => ['container-registries', 'detail', registryId] as const,
		repositoriesPrefix: (registryId: string) => ['container-registries', 'repositories', registryId] as const,
		repositories: (registryId: string, options: SearchPaginationSortRequest) =>
			['container-registries', 'repositories', registryId, stableSerialize(options)] as const,
		tagsPrefix: (registryId: string, repository: string) =>
			['container-registries', 'tags', registryId, repository] as const,
		tags: (registryId: string, repository: string, options: SearchPaginationSortRequest) =>
			['container-registries', 'tags', registryId, repository, stableSerialize(options)] as const
	},
	templates: {
		all: ['templates'] as const,
		allTemplates: () => ['templates', 'all'] as const,
		defaults: () => ['templates', 'defaults'] as const,
		list: (options: SearchPaginationSortRequest) => ['templates', stableSerialize(options)] as const,
		content: (templateId: string) => ['template-content', templateId] as const,
		registries: () => ['template-registries'] as const
	},
	oidcMappings: {
		all: ['oidc-mappings'] as const,
		list: () => ['oidc-mappings', 'list'] as const
	},
	scim: {
		config: () => ['scim', 'config'] as const
	},
	systemBackups: {
		historyPrefix: () => ['system-backups', 'history'] as const,
		history: (scope: string, options: SearchPaginationSortRequest) =>
			['system-backups', 'history', scope, stableSerialize(options)] as const,
		policies: () => ['system-backups', 'policies'] as const,
		storageStats: (scope: string) => ['system-backups', 'storage-stats', scope] as const,
		systemOptions: () => ['system-backups', 'system-options'] as const,
		systemVolumeConfig: () => ['system-backups', 'system-volume-config'] as const,
		systemVolumeOptions: () => ['system-backups', 'system-volume-options'] as const,
		projectConfig: () => ['system-backups', 'project-config'] as const,
		projectOptions: () => ['system-backups', 'project-options'] as const
	},
	remoteDestinations: {
		all: ['remote-destinations'] as const,
		list: (options: SearchPaginationSortRequest) => ['remote-destinations', stableSerialize(options)] as const,
		listAll: () => ['remote-destinations', 'all'] as const
	},
	variables: {
		all: ['variables'] as const,
		list: () => ['variables', 'list'] as const
	},
	providers: {
		all: ['providers'] as const,
		list: () => ['providers', 'list'] as const,
		presets: () => ['providers', 'presets'] as const
	},
	notifications: {
		settings: () => ['notification-settings'] as const,
		apnsStatus: () => ['notification-settings', 'apns-status'] as const
	},
	events: {
		all: ['events'] as const,
		global: ['events', 'global'] as const,
		listGlobal: (options: SearchPaginationSortRequest, environmentIds: string[]) =>
			['events', 'global', stableSerialize(options), environmentIds.join(',')] as const,
		statsGlobal: (environmentIds: string[]) => ['events', 'global', 'stats', environmentIds.join(',')] as const
	},
	system: {
		appVersion: () => ['system', 'app-version'] as const,
		latestRelease: () => ['github', 'getarcaneapp', 'arcane', 'latest-release'] as const,
		releaseNotes: (environmentId: string, releaseUrl: string) =>
			['system', environmentId, 'release-notes', releaseUrl] as const,
		upgradeAvailable: () => ['system', 'upgrade-available'] as const,
		environmentUpgradeAvailable: (environmentId: string) => ['system', environmentId, 'upgrade-available'] as const,
		versionInfo: (environmentId: string) => ['system', environmentId, 'version-info'] as const,
		environmentVersions: (scope: string) => ['environment-versions', scope] as const,
		dockerInfo: (environmentId: string) => ['system', environmentId, 'docker-info'] as const,
		hostMetrics: (environmentId: string, range: GetHostMetricsRange) =>
			['system', environmentId, 'host-metrics', range] as const,
		projectMetricsBreakdown: (environmentId: string, range: GetHostMetricsRange) =>
			['system', environmentId, 'project-metrics-breakdown', range] as const
	},
	containers: {
		all: ['containers'] as const,
		listPrefix: (scope: string) => ['containers', scope] as const,
		list: (environmentId: string, options: SearchPaginationSortRequest) =>
			['containers', environmentId, stableSerialize(options)] as const,
		inventory: (environmentId: string) => ['containers', environmentId, 'inventory'] as const,
		create: (environmentId: string) => ['containers', environmentId, 'create'] as const,
		statusCounts: (environmentId: string) => ['containers', environmentId, 'status-counts'] as const,
		environment: (environmentId: string) => ['container', environmentId] as const,
		detail: (environmentId: string, containerId: string) => ['container', environmentId, containerId] as const,
		editConfig: (environmentId: string, containerId: string) =>
			['container', environmentId, containerId, 'edit-config'] as const,
		processes: (environmentId: string, containerId: string) =>
			['container', environmentId, containerId, 'processes'] as const,
		metrics: (environmentId: string, containerId: string, range: GetHostMetricsRange) =>
			['container', environmentId, containerId, 'metrics', range] as const
	},
	images: {
		all: ['images'] as const,
		listPrefix: (scope: string) => ['images', scope] as const,
		list: (environmentId: string, options: SearchPaginationSortRequest) =>
			['images', environmentId, stableSerialize(options)] as const,
		usageCounts: (environmentId: string) => ['images', environmentId, 'usage-counts'] as const,
		uploadLimit: (environmentId: string) => ['images', environmentId, 'upload-limit'] as const,
		updaterOverview: (environmentId: string, days: number) =>
			['images', environmentId, 'updater-overview', days] as const,
		environment: (environmentId: string) => ['image', environmentId] as const,
		history: (environmentId: string, imageId: string) => ['image', environmentId, imageId, 'history'] as const,
		detail: (environmentId: string, imageId: string) => ['image', environmentId, imageId] as const,
		updateCheck: (environmentId: string, imageId: string) => ['image-update', environmentId, imageId] as const,
		releaseNotes: (environmentId: string, imageRef: string, version: string, digest: string, currentDigest: string) =>
			['image-release-notes', environmentId, imageRef, version, digest, currentDigest] as const,
		builds: (environmentId: string) => ['images', environmentId, 'builds'] as const,
		buildsList: (environmentId: string, options: SearchPaginationSortRequest) =>
			['images', environmentId, 'builds', stableSerialize(options)] as const,
		buildRecord: (environmentId: string, buildId: string) => ['images', environmentId, 'builds', buildId] as const,
		buildRun: (environmentId: string) => ['images', environmentId, 'build-run'] as const,
		patchDeployments: (environmentId: string) => ['images', environmentId, 'patch-deployments'] as const,
		patchTargetsPrefix: (scope: string) => ['images', scope, 'patch-targets'] as const,
		patchTargets: (scope: string, options: SearchPaginationSortRequest) =>
			['images', scope, 'patch-targets', stableSerialize(options)] as const
	},
	projects: {
		all: ['projects'] as const,
		environment: (environmentId: string) => ['project', environmentId] as const,
		listPrefix: (scope: string) => ['projects', scope] as const,
		list: (environmentId: string, options: SearchPaginationSortRequest) =>
			['projects', environmentId, stableSerialize(options)] as const,
		checkUpdates: (environmentId: string) => ['projects', environmentId, 'check-updates'] as const,
		detailCheckUpdates: (environmentId: string, projectId: string) =>
			['project', environmentId, projectId, 'check-updates'] as const,
		statusCounts: (environmentId: string) => ['projects', environmentId, 'status-counts'] as const,
		tags: (environmentId: string) => ['projects', environmentId, 'tags'] as const,
		directories: (environmentId: string, view: 'projects' | 'settings') =>
			['projects', environmentId, 'directories', view] as const,
		detail: (environmentId: string, projectId: string) => ['project', environmentId, projectId] as const,
		metrics: (environmentId: string, projectId: string, range: GetHostMetricsRange) =>
			['project', environmentId, projectId, 'metrics', range] as const,
		exportOptions: (environmentId: string, projectId: string) =>
			['project', environmentId, projectId, 'export-options'] as const,
		backupOptions: (environmentId: string, projectId: string) =>
			['project', environmentId, projectId, 'backup-options'] as const,
		workspace: (environmentId: string, projectId: string) =>
			['project', environmentId, projectId, 'workspace'] as const,
		workspaceFolder: (environmentId: string, projectId: string, path: string) =>
			['project', environmentId, projectId, 'workspace', path] as const,
		workspaceFile: (environmentId: string, projectId: string, relativePath: string) =>
			['project', environmentId, projectId, 'workspace-file', relativePath] as const,
		revisions: (environmentId: string, projectId: string) =>
			['project', environmentId, projectId, 'revisions'] as const,
		backupListPrefix: (environmentId: string, projectId: string) =>
			['project', environmentId, projectId, 'backups'] as const,
		backupList: (environmentId: string, projectId: string, options: SearchPaginationSortRequest) =>
			['project', environmentId, projectId, 'backups', stableSerialize(options)] as const,
		backupPolicies: (environmentId: string, projectId: string) =>
			['project', environmentId, projectId, 'backup-policies'] as const
	},
	networks: {
		all: ['networks'] as const,
		listPrefix: (scope: string) => ['networks', scope] as const,
		list: (environmentId: string, options: SearchPaginationSortRequest) =>
			['networks', environmentId, stableSerialize(options)] as const,
		detail: (environmentId: string, networkId: string) => ['network', environmentId, networkId] as const,
		topology: (environmentId: string) => ['networks', environmentId, 'topology'] as const
	},
	ports: {
		all: ['ports'] as const,
		list: (environmentId: string, options: SearchPaginationSortRequest) =>
			['ports', environmentId, stableSerialize(options)] as const
	},
	webhooks: {
		all: ['webhooks'] as const,
		list: (scope: string, options: SearchPaginationSortRequest) =>
			['webhooks', scope, stableSerialize(options)] as const
	},
	gitOpsSyncs: {
		all: ['gitops-syncs'] as const,
		listPrefix: (scope: string) => ['gitops-syncs', scope] as const,
		list: (environmentId: string, options: SearchPaginationSortRequest) =>
			['gitops-syncs', environmentId, stableSerialize(options)] as const,
		detail: (environmentId: string, syncId: string) => ['gitops-syncs', environmentId, syncId] as const,
		projectBackup: (environmentId: string, projectId: string) =>
			['gitops-syncs', environmentId, 'project-backup', projectId] as const,
		backupPreview: (environmentId: string, syncId: string) =>
			['gitops-syncs', environmentId, syncId, 'backup-preview'] as const,
		backupHistory: (environmentId: string, syncId: string, limit?: number) =>
			['gitops-syncs', environmentId, syncId, 'backup-history', limit ?? 'all'] as const,
		backupRevision: (environmentId: string, syncId: string, commit: string) =>
			['gitops-syncs', environmentId, syncId, 'backup-revision', commit] as const
	},
	volumes: {
		sizes: (environmentId: string) => ['volume-sizes', environmentId] as const,
		backupVolumeNames: (scope: string) => ['volume-backup-names', scope] as const,
		listPrefix: (scope: string) => ['volumes', scope] as const,
		table: (environmentId: string, options: SearchPaginationSortRequest) =>
			['volumes', environmentId, stableSerialize(options)] as const,
		detail: (environmentId: string, volumeName: string) => ['volume', environmentId, volumeName] as const,
		workspace: (environmentId: string, volumeName: string) =>
			['volume', environmentId, volumeName, 'workspace'] as const,
		workspaceFolder: (environmentId: string, volumeName: string, path: string) =>
			['volume', environmentId, volumeName, 'workspace', path] as const,
		workspaceFile: (environmentId: string, volumeName: string, relativePath: string) =>
			['volume', environmentId, volumeName, 'workspace-file', relativePath] as const,
		backups: (volumeName: string) => ['volume-backups', volumeName] as const,
		backupListPrefix: (environmentId: string, volumeName: string) =>
			['volume-backups', environmentId, volumeName] as const,
		backupList: (environmentId: string, volumeName: string, options: SearchPaginationSortRequest) =>
			['volume-backups', environmentId, volumeName, stableSerialize(options)] as const,
		backupHasPath: (environmentId: string, volumeName: string, backupId: string, path: string) =>
			['volume-backups', environmentId, volumeName, backupId, 'has-path', path] as const
	},
	vulnerabilities: {
		overviewByEnvironment: (environmentId: string) => ['vulnerabilities', environmentId, 'overview'] as const,
		scanResult: (environmentId: string, imageId: string) =>
			['vulnerabilities', environmentId, 'scan-result', imageId] as const,
		allPrefix: (scope: string) => ['vulnerabilities', scope, 'all'] as const,
		allByEnvironment: (environmentId: string, request: SearchPaginationSortRequest) =>
			['vulnerabilities', environmentId, 'all', stableSerialize(request)] as const,
		imageRows: (environmentId: string, imageId: string, scanTime: string, request: SearchPaginationSortRequest) =>
			['vulnerabilities', environmentId, 'image', imageId, scanTime, stableSerialize(request)] as const
	},
	diagnostics: {
		goroutines: (environmentId: string) => ['diagnostics', environmentId, 'goroutines'] as const
	},
	dashboard: {
		summary: (domain: string, scope: string, name: string) => [domain, scope, 'dashboard', name] as const,
		resourceQuery: (kind: string | undefined, scope: string, request: unknown) =>
			[kind, scope, 'dashboard', 'resource-query', request] as const,
		resourcePicker: (kind: string | undefined, environmentId: string | undefined, term: string) =>
			[kind, environmentId, 'dashboard', 'resource-picker', term] as const
	},
	buildWorkspace: {
		workspace: (environmentId: string) => ['build-workspace', environmentId, 'workspace'] as const
	}
} as const;
