<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { mode } from 'mode-watcher';
	import { onMount, tick } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { parse as parseYaml } from 'yaml';

	import type { ActionButton } from '#lib/components/action-button-group/types.js';
	import ActionButtons from '#lib/components/action-buttons.svelte';
	import ImageReleaseNotesDialog from '#lib/components/dialogs/image-release-notes-dialog.svelte';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import IconImage from '#lib/components/icon-image.svelte';
	import { LabelsList } from '#lib/components/labels/index.js';
	import MetricsHistoryPanel from '#lib/components/metrics/metrics-history-panel.svelte';
	import { runPluginAction } from '#lib/components/plugins/actions.js';
	import PluginFrame from '#lib/components/plugins/plugin-frame.svelte';
	import ResourceNotFound from '#lib/components/resource-not-found.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import { usePluginHooks } from '#lib/hooks/use-plugins.svelte.js';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import {
		AlertIcon,
		VolumesIcon,
		FileTextIcon,
		SettingsIcon,
		NetworksIcon,
		TerminalIcon,
		ContainersIcon,
		StatsIcon,
		CodeIcon,
		InspectIcon,
		HealthIcon,
		LayoutListIcon,
		TagIcon
	} from '#lib/icons/index.js';
	import { EditIcon, ProjectsIcon } from '#lib/icons/index.js';
	import TabbedPageLayout from '#lib/layouts/tabbed-page-layout.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { containerDetailQuery } from '#lib/query/containers.js';
	import { refetchEnvironmentSettings } from '#lib/query/environments.js';
	import { projectDetailQuery } from '#lib/query/projects.js';
	import { projectListForEnvironmentQuery } from '#lib/query/projects.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { APIError } from '#lib/services/api-service.js';
	import { containerService } from '#lib/services/container-service.js';
	import { projectWorkspaceService } from '#lib/services/project-workspace-service.js';
	import { activityStore } from '#lib/stores/activity.store.svelte.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import type {
		ContainerDetails,
		ContainerNetworkSettings,
		ContainerStats as ContainerStatsType
	} from '#lib/types/container.js';
	import type { ProjectIncludeFile } from '#lib/types/project.js';
	import type { DashboardWidgetConfig } from '#lib/types/user.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission, scopedStreamNeedsAgentUpgrade } from '#lib/utils/auth.js';
	import { runContainerLifecycleAction, confirmAndUpdateContainer } from '#lib/utils/container-actions.js';
	import { autoUpdateLabelControl } from '#lib/utils/container-auto-update.js';
	import { createContainerUpdateActivityTracker } from '#lib/utils/container-update-activities.js';
	import { createDashboardWidget, pinDashboardAction } from '#lib/utils/dashboard-layout.js';
	import { calculateMemoryUsage, getCustomHostname, getThemedIconUrl } from '#lib/utils/docker.js';
	import { environmentHref, listScopes } from '#lib/utils/environments.js';
	import { bytes } from '#lib/utils/formatting.js';
	import { blockedUpdateTitle } from '#lib/utils/image-updates.js';
	import { quadletUnitHref } from '#lib/utils/podman.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import ContainerCommitDialog from '../components/container-commit-dialog.svelte';
	import ContainerComposePanel from '../components/container-compose-panel.svelte';
	import ContainerConfiguration from '../components/container-configuration.svelte';
	import ContainerDetailStatsSync from '../components/container-detail-stats-sync.svelte';
	import ContainerHealthcheck from '../components/container-healthcheck.svelte';
	import ContainerInspect from '../components/container-inspect.svelte';
	import ContainerLogsPanel from '../components/container-logs-panel.svelte';
	import ContainerNetwork from '../components/container-network.svelte';
	import ContainerOverview from '../components/container-overview.svelte';
	import ContainerProcesses from '../components/container-processes.svelte';
	import ContainerStats from '../components/container-stats.svelte';
	import ContainerStorage from '../components/container-storage.svelte';
	import KillContainerDialog from '../components/kill-container-dialog.svelte';
	import { getContainerStatusLabel, getStateBadgeVariant } from '../container-table.helpers';
	let { data } = $props();
	const queryClient = useQueryClient();
	const containerQuery = createQuery(() => ({
		...containerDetailQuery(data.envId, data.container.id),
		initialData: data.container,
		refetchOnMount: (query) => query.state.isInvalidated
	}));
	const container = $derived(
		containerQuery.error instanceof APIError && containerQuery.error.status === 404 ? undefined : containerQuery.data
	);
	let stats = $state.raw<ContainerStatsType | null>(null);

	let autoScrollLogs = $state(true);
	let hasInitialStatsLoaded = $state(false);
	let statsError = $state(false);

	// Auto-update: the Docker label controls the state when it decides (not toggleable via UI).
	// The status itself comes from the container response; older agents omit it.
	const autoUpdateLabelControlled = $derived(container ? autoUpdateLabelControl(container) : undefined);
	const autoUpdateStatusAvailable = $derived(typeof container?.autoUpdateEnabled === 'boolean');
	const autoUpdateEnabled = $derived(container?.autoUpdateEnabled === true);

	// The toggle edits the environment's container lists, so its cached settings must reload too.
	async function refreshAfterAutoUpdateChange() {
		await refetchEnvironmentSettings(queryClient, currentEnvId);
		await refreshContainerDetails();
	}

	async function refreshContainerDetails() {
		const [, result] = await Promise.all([
			queryClient.invalidateQueries({ queryKey: queryKeys.containers.all }),
			containerQuery.refetch()
		]);
		if (result.error) {
			toast.error(m.common_refresh_failed({ resource: m.containers() }), {
				description: extractApiErrorMessage(result.error)
			});
		}
	}

	const containerDisplayName = $derived(container?.name || m.common_not_found_title({ resource: m.containers() }));
	const containerIconUrl = $derived(getThemedIconUrl(container, mode.current));

	const calculateCPUPercent = (statsData: ContainerStatsType | null): number => {
		if (!statsData || !statsData.cpu_stats || !statsData.precpu_stats) {
			return 0;
		}

		const cpuDelta = statsData.cpu_stats.cpu_usage.total_usage - (statsData.precpu_stats.cpu_usage?.total_usage || 0);
		const systemDelta = statsData.cpu_stats.system_cpu_usage - (statsData.precpu_stats.system_cpu_usage || 0);

		if (systemDelta > 0 && cpuDelta > 0) {
			const cpuPercent = (cpuDelta / systemDelta) * 100.0;
			return Math.min(Math.max(cpuPercent, 0), 100);
		}
		return 0;
	};

	const cpuUsagePercent = $derived(calculateCPUPercent(stats));

	const cpuLimit = $derived.by(() => {
		if (container?.hostConfig?.nanoCpus) {
			return container.hostConfig.nanoCpus / 1e9;
		}
		return stats?.cpu_stats?.online_cpus || 0;
	});
	const memoryUsageBytes = $derived(calculateMemoryUsage(stats));
	const memoryLimitBytes = $derived(stats?.memory_stats?.limit || 0);
	const memoryUsageFormatted = $derived(bytes.format(memoryUsageBytes || 0) || '0 B');
	const memoryLimitFormatted = $derived(bytes.format(memoryLimitBytes || 0) || '0 B');
	const memoryUsagePercent = $derived(memoryLimitBytes > 0 ? (memoryUsageBytes / memoryLimitBytes) * 100 : 0);

	const getPrimaryIpAddress = (networkSettings: ContainerNetworkSettings | undefined | null): string => {
		if (!networkSettings?.networks) return 'N/A';

		for (const networkName in networkSettings.networks) {
			const net = networkSettings.networks[networkName];
			if (net?.ipAddress) return net.ipAddress;
		}
		return 'N/A';
	};

	const primaryIpAddress = $derived(getPrimaryIpAddress(container?.networkSettings));

	const hasEnvVars = $derived(!!(container?.config?.env && container.config.env.length > 0));
	const hasPorts = $derived(!!(container?.ports && container.ports.length > 0));
	const hasLabels = $derived(!!(container?.labels && Object.keys(container.labels).length > 0));

	const hasNetworks = $derived(
		!!(container?.networkSettings?.networks && Object.keys(container.networkSettings.networks).length > 0)
	);
	// A container with a hostname but no networks or ports still has something to show here.
	const hasCustomHostname = $derived(!!(container && getCustomHostname(container)));
	const showNetworkTab = $derived(hasNetworks || hasPorts || hasCustomHostname);
	const hasMounts = $derived(!!(container?.mounts && container.mounts.length > 0));
	const currentEnvId = $derived(data.envId);
	const canViewLogs = $derived(hasPermission('containers:logs', currentEnvId));
	const canExecShell = $derived(hasPermission('containers:exec', currentEnvId));
	const canPauseContainer = $derived(hasPermission('containers:pause', currentEnvId));
	const canUpdateContainer = $derived(hasPermission('image-updates:apply', currentEnvId));
	const canEditContainer = $derived(
		hasPermission('containers:update', currentEnvId) && !container?.composeInfo && !container?.redeployDisabled
	);
	const canKillContainer = $derived(hasPermission('containers:kill', currentEnvId));
	const canCommitImage = $derived(hasPermission('images:commit', currentEnvId));
	const canConvertToCompose = $derived(
		hasPermission('projects:create', currentEnvId) &&
			!container?.composeInfo &&
			settingsStore.current?.experimentalFeaturesEnabled === true
	);
	const containerStatus = $derived(container?.state?.status ?? '');
	const isContainerRunning = $derived(containerStatus === 'running' || !!container?.state?.running);
	const isContainerPaused = $derived(containerStatus === 'paused');

	let killDialogOpen = $state(false);
	let commitDialogOpen = $state(false);
	let releaseNotesOpen = $state(false);
	let lifecycleStatus = $state<'pausing' | 'unpausing' | ''>('');
	const isLifecycleActionPending = $derived(lifecycleStatus !== '');

	// The details response carries the stored check for this container's current
	// policy; an older agent that omits it reports no status rather than "up to date".
	const updateInfo = $derived(
		hasPermission('image-updates:read', currentEnvId) ? (container?.updateInfo ?? null) : null
	);
	const blockedTitle = $derived(blockedUpdateTitle(updateInfo));
	const canReadReleaseNotes = $derived(
		hasPermission('image-updates:read', currentEnvId) && !!container?.image && !container.image.startsWith('sha256:')
	);
	let updateLoading = $state(false);
	let updateViewMounted = false;
	const updateActivities = createContainerUpdateActivityTracker(
		() => [currentEnvId],
		() => {
			void refreshAfterUpdate();
		},
		() => container?.id ?? ''
	);

	onMount(() => {
		updateViewMounted = true;
		const unsubscribe = activityStore.subscribeActivities(updateActivities.observe);
		return () => {
			updateViewMounted = false;
			unsubscribe();
		};
	});

	async function refreshAfterUpdate() {
		const environmentId = currentEnvId;
		const containerId = data.container.id;
		const result = await tryCatch(containerService.getContainerForEnvironment(environmentId, containerId));
		if (!updateViewMounted || environmentId !== currentEnvId || containerId !== data.container.id) return;
		if (result.error instanceof APIError && result.error.status === 404) {
			await Promise.all(
				listScopes([environmentId]).map((scope) =>
					queryClient.invalidateQueries({ queryKey: queryKeys.containers.listPrefix(scope) })
				)
			);
			if (!updateViewMounted || environmentId !== currentEnvId || containerId !== data.container.id) return;
			await goto(resolve('/(app)/containers'));
			return;
		}
		if (result.error !== null) {
			toast.error(m.common_refresh_failed({ resource: m.containers() }), {
				description: extractApiErrorMessage(result.error)
			});
			return;
		}
		await Promise.all([
			...listScopes([environmentId]).flatMap((scope) => [
				queryClient.invalidateQueries({ queryKey: queryKeys.containers.listPrefix(scope) }),
				queryClient.invalidateQueries({ queryKey: queryKeys.projects.listPrefix(scope) })
			]),
			queryClient.invalidateQueries({ queryKey: queryKeys.containers.detail(environmentId, containerId) }),
			queryClient.invalidateQueries({ queryKey: queryKeys.projects.environment(environmentId) })
		]);
	}

	function handleUpdateContainer() {
		if (!container) return;
		confirmAndUpdateContainer({
			containerId: container.id,
			containerName: containerDisplayName,
			environmentId: currentEnvId,
			setLoading: (loading) => {
				updateLoading = loading;
			},
			onRefresh: refreshAfterUpdate,
			onAccepted: (activity) => {
				if (updateViewMounted) updateActivities.accept(activity);
			}
		});
	}

	async function handlePauseContainer() {
		if (!container || isLifecycleActionPending) return;
		await runContainerLifecycleAction({
			action: 'pause',
			containerId: container.id,
			environmentId: currentEnvId,
			setStatus: (status) => {
				lifecycleStatus = status === 'pausing' ? status : '';
			},
			onRefresh: refreshContainerDetails
		});
	}

	async function handleUnpauseContainer() {
		if (!container || isLifecycleActionPending) return;
		await runContainerLifecycleAction({
			action: 'unpause',
			containerId: container.id,
			environmentId: currentEnvId,
			setStatus: (status) => {
				lifecycleStatus = status === 'unpausing' ? status : '';
			},
			onRefresh: refreshContainerDetails
		});
	}
	const showStats = $derived(!!container?.state?.running);
	const statsUpgradeRequired = $derived(scopedStreamNeedsAgentUpgrade(currentEnvId, 'containers:read'));
	const showShell = $derived(containerStatus === 'running' && canExecShell);
	const hasHealthcheck = $derived(
		!!(container?.config?.healthcheck?.test && container.config.healthcheck.test.length > 0) ||
			!!container?.state?.health
	);

	const composeInfo = $derived(container?.composeInfo ?? null);
	const composeProjectName = $derived(composeInfo?.projectName ?? '');
	const projectNameRequest = $derived({ filters: { name: composeProjectName }, pagination: { page: 1, limit: 1 } });
	const projectSearchRequest = $derived({ search: composeProjectName, pagination: { page: 1, limit: 100 } });
	const projectNameQuery = createQuery(() => ({
		...projectListForEnvironmentQuery(currentEnvId, projectNameRequest),
		enabled: !!composeProjectName
	}));
	const projectSearchQuery = createQuery(() => ({
		...projectListForEnvironmentQuery(currentEnvId, projectSearchRequest),
		enabled: projectNameQuery.isSuccess && !projectNameQuery.data.data.some((p) => p.name === composeProjectName)
	}));
	const matchedProjectId = $derived(
		[...(projectNameQuery.data?.data ?? []), ...(projectSearchQuery.data?.data ?? [])].find(
			(p) => p.name === composeProjectName
		)?.id ?? ''
	);
	const projectQuery = createQuery(() => ({
		...projectDetailQuery(currentEnvId, matchedProjectId),
		enabled: !!matchedProjectId
	}));
	const project = $derived(projectQuery.data ?? null);
	const projectPending = $derived(
		!!composeProjectName &&
			(projectNameQuery.isPending ||
				(projectSearchQuery.isEnabled && projectSearchQuery.isPending) ||
				(!!matchedProjectId && projectQuery.isPending))
	);
	const projectError = $derived(
		project ? null : (projectNameQuery.error ?? projectSearchQuery.error ?? projectQuery.error)
	);
	const quadletHref = $derived(quadletUnitHref(container?.labels, currentEnvId));
	const composeServiceName = $derived(composeInfo?.serviceName ?? '');
	const rootComposeFilename = $derived.by(() => {
		const cf = composeInfo?.configFiles;
		if (!cf) return 'compose.yml';
		const first = cf.split(',')[0]?.trim() ?? '';
		return first.split('/').pop() || 'compose.yml';
	});

	// Include file content is lazy-loaded, so fetch it from Project Workspace on
	// demand and stop as soon as the service is found.
	const hasServiceInContent = (content: string, serviceName: string): boolean => {
		try {
			const parsed = parseYaml(content) as Record<string, unknown> | null;
			return !!(parsed?.['services'] && (parsed['services'] as Record<string, unknown>)[serviceName]);
		} catch {
			return false;
		}
	};

	async function resolveServiceComposeSource(
		projectId: string,
		composeContent: string | undefined,
		includeFiles: ProjectIncludeFile[] | undefined,
		svcName: string,
		info: typeof composeInfo
	): Promise<{ includeFile: ProjectIncludeFile | null } | null> {
		if (!projectId || !svcName || !info) return null;

		if (composeContent && hasServiceInContent(composeContent, svcName)) {
			return { includeFile: null };
		}

		const includes = includeFiles ?? [];
		if (includes.length === 0) return null;

		const envId = currentEnvId;

		for (const f of includes) {
			if (f.content && hasServiceInContent(f.content, svcName)) {
				return { includeFile: f };
			}
			const loaded = await tryCatch(projectWorkspaceService.getWorkspaceFile(projectId, f.relativePath, envId));
			if (loaded.data?.content && hasServiceInContent(loaded.data.content, svcName)) {
				return { includeFile: { ...f, content: loaded.data.content } };
			}
		}
		return null;
	}

	const projectId = $derived(project?.id ?? '');
	const projectComposeContent = $derived(project?.composeContent);
	const projectIncludeFiles = $derived(project?.includeFiles);
	const serviceComposeSourcePromise = $derived(
		resolveServiceComposeSource(projectId, projectComposeContent, projectIncludeFiles, composeServiceName, composeInfo)
	);

	const showComposeTab = $derived(!!composeInfo && (!!project || !!projectError));

	const hooks = usePluginHooks(() => currentEnvId);
	const pluginTabs = $derived(hooks.at('container.tab'));
	const urlTab = useUrlTab({
		ready: () => !projectPending && !hooks.pending,
		tabs: () => [
			{ value: 'overview', label: m.common_overview(), icon: ContainersIcon },
			{ value: 'stats', label: m.containers_nav_metrics(), icon: StatsIcon },
			{ value: 'processes', label: m.containers_processes_title(), icon: LayoutListIcon },
			{ value: 'logs', label: m.common_logs(), icon: FileTextIcon, visible: canViewLogs },
			{ value: 'shell', label: m.common_shell(), icon: TerminalIcon, visible: showShell },
			{ value: 'healthcheck', label: m.containers_nav_healthcheck(), icon: HealthIcon, visible: hasHealthcheck },
			{ value: 'environment', label: m.environment(), icon: SettingsIcon, visible: hasEnvVars },
			{ value: 'labels', label: m.common_labels(), icon: TagIcon, visible: hasLabels },
			{ value: 'network', label: m.resource_networks_cap(), icon: NetworksIcon, visible: showNetworkTab },
			{ value: 'storage', label: m.storage(), icon: VolumesIcon, visible: hasMounts },
			{ value: 'compose', label: m.compose(), icon: CodeIcon, visible: showComposeTab },
			{ value: 'inspect', label: m.common_inspect(), icon: InspectIcon },
			...pluginTabs.map(({ plugin, title }) => ({ value: `plugin-${plugin.id}`, label: title, icon: CodeIcon }))
		],
		defaultTab: () => 'overview'
	});
	const activeTab = $derived(urlTab.value);

	// Once opened, the shell stays mounted (hidden by Tabs.Content) so the session survives tab switches.
	// Resets when the container changes or its shell becomes unavailable, so a stopped session never restarts hidden.
	// Derived id so a refetch that replaces `container` with the same id does not reset it.
	const shellContainerId = $derived(container?.id);
	let shellOpened = $derived.by(() => {
		void [currentEnvId, shellContainerId, showShell];
		return false;
	});
	// Same for logs, so the search term and buffer survive tab switches.
	let logsOpened = $derived.by(() => {
		void [currentEnvId, shellContainerId];
		return false;
	});

	function onTabChange(value: string) {
		// Leaving also counts, which covers direct links to the Shell or Logs tab.
		if (value === 'shell' || activeTab === 'shell') shellOpened = true;
		if (value === 'logs' || activeTab === 'logs') logsOpened = true;
		urlTab.select(value);
	}

	async function navigateToNetworkPortMappings() {
		if (!showNetworkTab) return;

		urlTab.select('network');
		await tick();

		requestAnimationFrame(() => {
			document.getElementById('container-port-mappings')?.scrollIntoView({ behavior: 'smooth', block: 'start' });
		});
	}

	const backUrl = $derived.by(() => {
		const from = page.url.searchParams.get('from');
		const projectId = page.url.searchParams.get('projectId');

		if (from === 'project' && projectId) {
			return environmentHref(`/projects/${projectId}`, currentEnvId);
		}

		return resolve('/(app)/containers');
	});

	const containerExtraActions = $derived.by((): ActionButton[] => {
		if (!container) return [];
		const list: ActionButton[] = [];
		const containerId = container.id;
		for (const { title, action, plugin } of hooks.at('container.actions')) {
			const id = `plugin-${plugin.id}-${action ?? 'page'}`;
			if (!action) {
				list.push({
					id,
					action: 'base',
					group: 'manage',
					label: title,
					icon: CodeIcon,
					href: resolve(
						`/(app)/plugins/[id]?env=${encodeURIComponent(currentEnvId)}&container=${encodeURIComponent(containerId)}`,
						{ id: plugin.id }
					)
				});
				continue;
			}

			list.push({
				id,
				action: 'base',
				group: 'manage',
				label: title,
				icon: CodeIcon,
				onclick: () =>
					runPluginAction(
						{ title, envId: currentEnvId, pluginId: plugin.id, action, resource: 'container', id: containerId },
						refreshContainerDetails
					)
			});
		}
		if (canEditContainer) {
			list.push({
				id: 'edit',
				action: 'edit',
				label: m.common_edit(),
				icon: EditIcon,
				group: 'manage',
				href: resolve(`/(app)/containers/[containerId]/edit?env=${encodeURIComponent(currentEnvId)}`, {
					containerId: container.id
				})
			});
		}
		if (canConvertToCompose) {
			list.push({
				id: 'convert',
				action: 'base',
				label: m.compose_convert_action(),
				icon: ProjectsIcon,
				group: 'manage',
				href: resolve(`/(app)/projects/new?fromContainers=${container.id}&fromEnv=${encodeURIComponent(currentEnvId)}`)
			});
		}
		if (canUpdateContainer && updateInfo?.hasUpdate) {
			list.push({
				id: 'update',
				action: 'update',
				label: m.update_container(),
				group: 'manage',
				loading: updateLoading,
				onclick: handleUpdateContainer
			});
		}
		if (canPauseContainer && (isContainerPaused || isContainerRunning)) {
			list.push({
				id: 'pause',
				action: isContainerPaused ? 'unpause' : 'pause',
				label: isContainerPaused ? m.common_unpause() : m.common_pause(),
				group: 'lifecycle',
				loading: lifecycleStatus !== '',
				disabled: isLifecycleActionPending,
				onclick: isContainerPaused ? handleUnpauseContainer : handlePauseContainer
			});
		}
		if (canReadReleaseNotes) {
			list.push({
				id: 'release-notes',
				action: 'base',
				label: m.image_update_release_notes_button(),
				icon: FileTextIcon,
				group: 'manage',
				onclick: () => (releaseNotesOpen = true)
			});
		}
		if (canCommitImage) {
			list.push({
				id: 'commit',
				action: 'commit',
				label: m.commit(),
				group: 'manage',
				onclick: () => (commitDialogOpen = true)
			});
		}
		const target: DashboardWidgetConfig = {
			resourceKind: 'containers',
			environmentIds: [currentEnvId],
			resourceId: container.id
		};
		list.push(
			pinDashboardAction('pin-dashboard', m.pin_to_dashboard(), () => createDashboardWidget('resource', target))
		);
		if (showStats) {
			list.push(
				pinDashboardAction('pin-stats', m.pin_stats_to_dashboard(), () =>
					createDashboardWidget('containerStats', target)
				)
			);
		}
		if (canViewLogs) {
			list.push(
				pinDashboardAction('pin-logs', m.pin_logs_to_dashboard(), () => createDashboardWidget('containerLogs', target))
			);
		}
		if (canKillContainer && (isContainerRunning || isContainerPaused)) {
			list.push({
				id: 'kill',
				action: 'kill',
				label: m.common_kill(),
				group: 'danger',
				destructive: true,
				disabled: isLifecycleActionPending,
				onclick: () => (killDialogOpen = true)
			});
		}
		return list;
	});
</script>

{#snippet containerHeader(container: ContainerDetails)}
	<div class="flex flex-wrap items-center gap-x-2 gap-y-1">
		<IconImage
			src={containerIconUrl}
			alt={containerDisplayName}
			fallback={ContainersIcon}
			class="size-5"
			containerClass="size-9"
		/>
		<div class="flex min-w-0 items-center @max-xl:contents">
			<EnvironmentDestinationSelect value={currentEnvId} variant="prefix" readonly />
			<h1
				class="min-w-0 truncate text-sm font-semibold sm:max-w-56 md:max-w-72 lg:max-w-88"
				title={containerDisplayName}
			>
				{containerDisplayName}
			</h1>
		</div>
		{#if container?.state}
			<Badge variant={getStateBadgeVariant(container.state.status)} minWidth="20">
				{getContainerStatusLabel(container.state.status)}
			</Badge>
		{/if}
		{#if blockedTitle}
			<Badge variant="amber" minWidth="20" title={blockedTitle}>{m.blocked()}</Badge>
		{:else if updateInfo?.hasUpdate}
			<Badge variant="amber" minWidth="20">{m.sidebar_update_available()}</Badge>
		{/if}
		{#if quadletHref}
			<Badge variant="purple" size="sm" href={quadletHref} title={m.podman_quadlet_update_disabled()}>
				{m.podman_managed_by_quadlet()}
			</Badge>
		{/if}
		{#if project && composeInfo}
			<Badge
				variant="gray"
				size="sm"
				href={environmentHref(`/projects/${project.id}`, currentEnvId)}
				title={m.projects_title()}
				class="max-w-40"
			>
				<span class="block min-w-0 truncate">
					{composeInfo.projectName}
				</span>
			</Badge>
		{/if}
	</div>
{/snippet}

{#snippet containerComposeTab()}
	{#if projectError}
		<Tabs.Content value="compose" class="h-full">
			<EmptyState
				icon={AlertIcon}
				title={m.common_load_failed({ resource: m.resource_project() })}
				description={extractApiErrorMessage(projectError)}
			/>
		</Tabs.Content>
	{/if}
	{#await serviceComposeSourcePromise then serviceComposeSource}
		{#if project && serviceComposeSource}
			<Tabs.Content value="compose" class="h-full min-h-0">
				{#key `${currentEnvId}:${project?.id}-${serviceComposeSource?.includeFile?.relativePath ?? 'root'}`}
					<ContainerComposePanel
						{project}
						environmentId={currentEnvId}
						serviceName={composeServiceName}
						includeFile={serviceComposeSource.includeFile}
						rootFilename={rootComposeFilename}
					/>
				{/key}
			</Tabs.Content>
		{/if}
	{/await}
{/snippet}

{#snippet containerTabs(container: ContainerDetails, activeTab: string)}
	<Tabs.Content value="overview" class="h-full">
		<ContainerOverview
			{container}
			environmentId={currentEnvId}
			{primaryIpAddress}
			{autoUpdateEnabled}
			{autoUpdateLabelControlled}
			{autoUpdateStatusAvailable}
			onAutoUpdateChange={refreshAfterAutoUpdateChange}
			onViewPortMappings={showNetworkTab ? navigateToNetworkPortMappings : undefined}
			onViewStorage={hasMounts ? () => onTabChange('storage') : undefined}
			onViewNetworks={showNetworkTab ? () => onTabChange('network') : undefined}
		/>
	</Tabs.Content>

	<!-- History outlives the container's run, so the tab stays available while it is stopped. -->
	<Tabs.Content value="stats" class="h-full">
		{#if activeTab === 'stats'}
			<div class="space-y-8">
				{#if showStats}
					<ContainerStats
						{container}
						{stats}
						{cpuUsagePercent}
						{cpuLimit}
						{memoryUsageFormatted}
						{memoryLimitFormatted}
						{memoryUsagePercent}
						loading={!hasInitialStatsLoaded}
						streamError={statsError || statsUpgradeRequired}
						upgradeRequired={statsUpgradeRequired}
					/>
				{/if}
				<MetricsHistoryPanel environmentId={currentEnvId} target={{ kind: 'container', containerId: container.id }} />
			</div>
		{/if}
	</Tabs.Content>

	<Tabs.Content value="processes" class="h-full">
		{#if activeTab === 'processes'}
			<ContainerProcesses containerId={container.id} environmentId={currentEnvId} status={containerStatus} />
		{/if}
	</Tabs.Content>

	<Tabs.Content value="logs" class="h-full">
		{#if activeTab === 'logs' || logsOpened}
			{#key `${currentEnvId}:${container?.id}`}
				<ContainerLogsPanel
					containerId={container?.id}
					environmentId={currentEnvId}
					{stats}
					{hasInitialStatsLoaded}
					isRunning={!!container.state?.running}
					{cpuLimit}
					bind:autoScroll={autoScrollLogs}
				/>
			{/key}
		{/if}
	</Tabs.Content>

	{#if showShell}
		<Tabs.Content value="shell" class="h-full">
			{#if activeTab === 'shell' || shellOpened}
				{#await import('../components/container-shell.svelte') then { default: ContainerShell }}
					{#key `${currentEnvId}:${container.id}`}
						<ContainerShell
							containerId={container.id}
							environmentId={currentEnvId}
							config={container.config}
							labels={container.labels}
							name={container.name}
						/>
					{/key}
				{/await}
			{/if}
		</Tabs.Content>
	{/if}

	{#if hasHealthcheck}
		<Tabs.Content value="healthcheck" class="h-full">
			<ContainerHealthcheck {container} />
		</Tabs.Content>
	{/if}

	{#if hasEnvVars}
		<Tabs.Content value="environment" class="h-full">
			<ContainerConfiguration {container} />
		</Tabs.Content>
	{/if}

	{#if hasLabels}
		<Tabs.Content value="labels" class="h-full">
			<LabelsList labels={container.labels} />
		</Tabs.Content>
	{/if}

	{#if showNetworkTab}
		<Tabs.Content value="network" class="h-full">
			<ContainerNetwork {container} environmentId={currentEnvId} />
		</Tabs.Content>
	{/if}

	{#if hasMounts}
		<Tabs.Content value="storage" class="h-full">
			<ContainerStorage {container} />
		</Tabs.Content>
	{/if}

	{@render containerComposeTab()}

	{#each pluginTabs as { plugin, target, environments } (plugin.id)}
		<Tabs.Content value={`plugin-${plugin.id}`} class="h-full">
			{#if activeTab === `plugin-${plugin.id}`}
				<PluginFrame {plugin} {target} {environments} containerId={container.id} />
			{/if}
		</Tabs.Content>
	{/each}
	<Tabs.Content value="inspect" class="h-full">
		<ContainerInspect {container} />
	</Tabs.Content>
{/snippet}

{#if container}
	{#key `${currentEnvId}:${container.id}`}
		<ContainerDetailStatsSync
			containerId={container.id}
			environmentId={currentEnvId}
			enabled={(activeTab === 'stats' || activeTab === 'logs') && !!container.state?.running}
			bind:stats
			bind:hasInitialStatsLoaded
			bind:statsError
		/>
	{/key}

	<TabbedPageLayout {backUrl} backLabel={m.common_back()} tabItems={urlTab.items} selectedTab={activeTab} {onTabChange}>
		{#snippet headerInfo()}
			{@render containerHeader(container)}
		{/snippet}

		{#snippet headerActions()}
			<ActionButtons
				id={container.id}
				environmentId={currentEnvId}
				name={containerDisplayName}
				type="container"
				itemState={container.state?.running ? 'running' : 'stopped'}
				disableRedeploy={!!container.redeployDisabled}
				extraActions={containerExtraActions}
				onActionComplete={refreshContainerDetails}
			/>
		{/snippet}

		{#snippet tabContent(activeTab)}
			{@render containerTabs(container, activeTab)}
		{/snippet}
	</TabbedPageLayout>

	{#if killDialogOpen && canKillContainer && (isContainerRunning || isContainerPaused)}
		<KillContainerDialog
			containerId={container.id}
			containerName={containerDisplayName}
			environmentId={currentEnvId}
			onClose={() => (killDialogOpen = false)}
			onComplete={() => {
				killDialogOpen = false;
				return refreshContainerDetails();
			}}
		/>
	{/if}
	{#if releaseNotesOpen && canReadReleaseNotes}
		<ImageReleaseNotesDialog bind:open={releaseNotesOpen} environmentId={currentEnvId} imageRef={container.image} />
	{/if}
	{#if commitDialogOpen && canCommitImage}
		<ContainerCommitDialog
			bind:open={commitDialogOpen}
			containerId={container.id}
			containerName={containerDisplayName}
			environmentId={currentEnvId}
			onCommitted={refreshContainerDetails}
		/>
	{/if}
{:else}
	<ResourceNotFound
		resource={m.container()}
		resourceListTitle={m.containers()}
		backHref="/containers"
		onRetry={refreshContainerDetails}
	/>
{/if}
