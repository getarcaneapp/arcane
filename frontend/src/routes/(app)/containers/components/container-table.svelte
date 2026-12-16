<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { mode } from 'mode-watcher';
	import { onDestroy, onMount } from 'svelte';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import type { GroupedData, SortState, TableViewMode } from '#lib/components/arcane-table/arcane-table.types.svelte';
	import { iconBgClass, iconTextClass } from '#lib/components/arcane-table/cards/icon-variants.js';
	import ActionMenuItem from '#lib/components/arcane-table/cells/action-menu-item.svelte';
	import { containerStatusFilters } from '#lib/components/arcane-table/data.js';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import type { ColumnSpec, BulkAction } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import { PortBadge } from '#lib/components/badges/index.js';
	import IconImage from '#lib/components/icon-image.svelte';
	import IfPermitted from '#lib/components/if-permitted.svelte';
	import ImageUpdateItem from '#lib/components/image-update-item.svelte';
	import { getUsageTone } from '#lib/components/metric-ring.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { Progress } from '#lib/components/ui/progress/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import {
		PlayIcon,
		StopIcon,
		RefreshIcon,
		TrashIcon,
		ContainersIcon,
		ClockIcon,
		EditIcon,
		ImagesIcon,
		NetworksIcon,
		ProjectsIcon,
		EnvironmentsIcon,
		InspectIcon,
		UpdateIcon,
		RedeployIcon,
		PauseIcon,
		ZapIcon,
		AlertIcon,
		InfoIcon,
		HealthIcon,
		LayersIcon
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { activityStore } from '#lib/stores/activity.store.svelte.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import type { ContainerPaginatedResponse, ContainerSummary } from '#lib/types/container.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { hasAnyLoadingState } from '#lib/utils/bulk-actions.js';
	import { createContainerUpdateActivityTracker } from '#lib/utils/container-update-activities.js';
	import {
		COMPOSE_PROJECT_LABEL,
		SWARM_TASK_LABEL,
		getContainerIpAddresses,
		getThemedIconUrl,
		parseImageRef
	} from '#lib/utils/docker.js';
	import {
		type EnvironmentPage,
		type EnvironmentRow,
		environmentName,
		hasShownPermission,
		listScopes,
		rowKey
	} from '#lib/utils/environments.js';
	import { bytes, formatDateTimeShort } from '#lib/utils/formatting.js';
	import { quadletUnitHref } from '#lib/utils/podman.js';
	import { userPreferenceState } from '#lib/utils/user-preferences.js';

	import { ContainerHostnames } from '../container-hostnames.svelte';
	import { createContainerActions } from '../container-table.actions';
	import {
		containerSortValue,
		formatUsagePercent,
		getActionStatusMessage,
		getContainerDisplayName,
		getProjectName,
		getStateBadgeVariant,
		getContainerStatusLabel,
		type ActionStatus
	} from '../container-table.helpers';
	import { ContainerResourcePoller } from './container-resource-poller.svelte';
	import ContainerStatsCell from './container-stats-cell.svelte';
	import { ContainerStatsManager } from './container-stats-manager.svelte';
	import ContainerStatsSync from './container-stats-sync.svelte';
	import ContainerTableName from './container-table-name.svelte';
	import KillContainerDialog from './kill-container-dialog.svelte';

	type FieldVisibility = Record<string, boolean>;
	type ContainerRow = EnvironmentRow<ContainerSummary>;
	type ContainerPage = EnvironmentPage<ContainerPaginatedResponse>;

	let {
		scope,
		containers,
		selectedIds = $bindable(),
		requestOptions = $bindable(),
		groupByProject = $bindable(false),
		withoutFilters = false,
		loading = false,
		onRetry,
		refreshError
	}: {
		/** Shown-environments scope the rows were loaded for. */
		scope: string;
		containers: ContainerPage;
		selectedIds: string[];
		requestOptions: SearchPaginationSortRequest;
		groupByProject?: boolean;
		withoutFilters?: boolean;
		loading?: boolean;
		onRetry: () => Promise<unknown>;
		refreshError?: unknown;
	} = $props();

	const actionStatus = $state<Record<string, ActionStatus>>({});

	const isBulkLoading = $state({
		start: false,
		stop: false,
		restart: false,
		remove: false,
		update: false
	});

	const statsManager = new ContainerStatsManager();
	const queryClient = useQueryClient();
	let updateTableMounted = false;
	const updateActivities = createContainerUpdateActivityTracker(
		() => environmentStore.shown.map((env) => env.id),
		() => {
			if (!updateTableMounted || scope !== environmentStore.shownKey) return;
			for (const listScope of listScopes(environmentStore.shown.map((env) => env.id))) {
				void queryClient.invalidateQueries({ queryKey: queryKeys.containers.listPrefix(listScope) });
				void queryClient.invalidateQueries({ queryKey: queryKeys.projects.listPrefix(listScope) });
			}
			for (const env of environmentStore.shown) {
				void queryClient.invalidateQueries({ queryKey: queryKeys.containers.environment(env.id) });
				void queryClient.invalidateQueries({ queryKey: queryKeys.projects.environment(env.id) });
			}
		}
	);

	const resourceSortSupported = $derived(containers.resourceSortSupported === true);
	const resourceSortActive = $derived.by(() => {
		if (groupByProject || !resourceSortSupported) return false;
		return isResourceSort(requestOptions?.sort);
	});

	const resourceRefreshIntervalMs = 5000;
	const resourcePoller = new ContainerResourcePoller(resourceRefreshIntervalMs);
	const ENVIRONMENT_GROUP_PREFIX = 'environment:';
	const defaultSort: SortState = { column: 'created', direction: 'desc' };

	function isResourceSort(sort: SearchPaginationSortRequest['sort']): boolean {
		return sort?.column === 'cpuUsage' || sort?.column === 'memoryUsage';
	}

	function invalidateContainers() {
		return queryClient.invalidateQueries({ queryKey: queryKeys.containers.listPrefix(scope) });
	}

	const tableRequestOptions = $derived.by(() => {
		if (containers.resourceSortSupported !== true && isResourceSort(requestOptions?.sort)) {
			return { ...requestOptions, sort: defaultSort };
		}
		return requestOptions;
	});

	function withSupportedSort(next: SearchPaginationSortRequest): SearchPaginationSortRequest {
		if (containers.resourceSortSupported === true || !isResourceSort(next?.sort)) return next;
		tablePreferences?.persistSort(defaultSort);
		return {
			...next,
			sort: defaultSort,
			pagination: { page: 1, limit: next?.pagination?.limit ?? getCurrentLimit() }
		};
	}

	function getCurrentLimit() {
		return requestOptions?.pagination?.limit ?? containers?.pagination?.itemsPerPage ?? 20;
	}

	function setIncludeFlag(
		settingsKey: 'showInternalContainers' | 'showHiddenContainers',
		requestKey: 'includeInternal' | 'includeHidden',
		value: boolean
	) {
		const currentSetting = (customSettings[settingsKey] as boolean) ?? false;
		const currentRequest = requestOptions?.[requestKey] ?? false;
		if (value === currentSetting && value === currentRequest) return;

		customSettings = { ...customSettings, [settingsKey]: value };
		tablePreferences?.persistCustomSettings(customSettings);
		requestOptions = {
			...requestOptions,
			[requestKey]: value,
			pagination: { page: 1, limit: getCurrentLimit() }
		};
	}

	const {
		performContainerAction,
		handleRemoveContainer,
		handleUpdateContainer,
		handleRedeployContainer,
		handleBulkStart,
		handleBulkStop,
		handleBulkRestart,
		handleBulkRemove,
		handleBulkUpdate
	} = createContainerActions({
		setSelectedIds: (next) => {
			selectedIds = next;
		},
		refreshContainers: invalidateContainers,
		actionStatus,
		isBulkLoading,
		scope: () => scope,
		onUpdateAccepted: (activity) => {
			if (updateTableMounted) updateActivities.accept(activity);
		},
		canRefreshUpdates: () => updateTableMounted && scope === environmentStore.shownKey
	});

	const isAnyLoading = $derived(hasAnyLoadingState(actionStatus, isBulkLoading));
	const isBulkActionRunning = $derived(Object.values(isBulkLoading).some(Boolean));

	let mobileFieldVisibility = $state<Record<string, boolean>>({});
	let tablePreferences = $state<{
		persistCustomSettings(settings: Record<string, unknown>): void;
		persistSort(sort: SortState | undefined): void;
	}>();
	let customSettings = $state<Record<string, unknown>>({});
	let showInternal = $derived.by(() => {
		return (customSettings['showInternalContainers'] as boolean) ?? false;
	});
	let showHidden = $derived((customSettings['showHiddenContainers'] as boolean) ?? false);
	const showSwarmTaskHostnames = $derived(customSettings['showSwarmTaskHostnames'] === true);
	const groupByEnvironment = $derived(customSettings['groupByEnvironment'] === true);
	let hideExposedPorts = $derived.by(() => {
		return (customSettings['hideExposedPorts'] as boolean) ?? false;
	});
	const collapsedGroupsState = userPreferenceState('containerGroupsCollapsed', {});
	let collapsedGroups = $derived(collapsedGroupsState.current);
	let columnVisibility = $state<Record<string, boolean>>({});
	let viewMode = $state<TableViewMode>('list');
	const backendGroupedRows = $derived(
		containers.groups?.map((group) => ({
			groupName: group.groupName,
			items: group.items
		})) ?? null
	);
	const tableGroupedRows = $derived.by((): GroupedData<ContainerRow>[] | null => {
		if (groupByProject) return backendGroupedRows;
		if (!groupByEnvironment) return null;
		// Keyed by id: environment names are not unique.
		return Array.from(
			Map.groupBy(containers.data ?? [], (row) => row.environmentId),
			([environmentId, items]) => ({
				groupName: `${ENVIRONMENT_GROUP_PREFIX}${environmentId}`,
				label: environmentName(environmentId),
				items
			})
		);
	});

	const shouldConnect = $derived.by(() => {
		if (!resourcesCurrent || resourceSortActive) {
			return new Set<string>();
		}
		const cpuVisible = columnVisibility['cpuUsage'] !== false;
		const memoryVisible = columnVisibility['memoryUsage'] !== false;
		// The network columns and card fields are hidden by default.
		const networkVisible = ['networkRx', 'networkTx'].some((id) => columnVisibility[id] === true || mobileFieldVisibility[id]);
		const statsVisible = cpuVisible || memoryVisible || networkVisible || viewMode === 'grid';

		if (!statsVisible) {
			return new Set<string>();
		}

		const runningContainers = containers.data?.filter((c) => c.state === 'running') ?? [];
		return new Set(runningContainers.map((c) => rowKey(c)));
	});

	const resourcesCurrent = $derived(scope === environmentStore.shownKey);
	const hostnameHintId = $props.id();
	const hostnames = new ContainerHostnames();
	onDestroy(() => hostnames.destroy());

	function watchHostname(item: ContainerRow) {
		if (
			showSwarmTaskHostnames &&
			resourcesCurrent &&
			!loading &&
			item.labels?.[SWARM_TASK_LABEL] &&
			hasPermission('containers:read', item.environmentId)
		) {
			return hostnames.watch(item);
		}
		return undefined;
	}

	export async function retryHostnames() {
		if (showSwarmTaskHostnames && resourcesCurrent) {
			await hostnames.retryFailures();
		}
	}

	function displayedContainerName(item: ContainerRow) {
		if (showSwarmTaskHostnames && hasPermission('containers:read', item.environmentId)) {
			return hostnames.get(item) || getContainerDisplayName(item);
		}
		return getContainerDisplayName(item);
	}

	const activeUpdateKeys = $derived(activityStore.activeUpdateKeys);

	function networkRateLabel(item: ContainerSummary, field: 'networkRxBytesPerSecond' | 'networkTxBytesPerSecond'): string {
		if (item.state !== 'running') return m.common_na();
		const rate = (resourceSortActive ? item.resourceSample : statsManager.getSample(rowKey(item)))?.[field];
		if (rate !== undefined) return m.bytes_per_second({ value: bytes.format(rate) ?? '' });
		if (resourceSortActive ? !item.resourceSample : statsManager.hasError(rowKey(item))) return m.common_unavailable();
		return '—';
	}

	function getRowActionStatus(item: ContainerRow): ActionStatus {
		return actionStatus[rowKey(item)] || (activeUpdateKeys.has(`${item.environmentId}:${item.id}`) ? 'updating' : '');
	}

	$effect(() => {
		if (!resourceSortActive || !resourcesCurrent) return;
		resourcePoller.start(() =>
			queryClient.invalidateQueries({ queryKey: queryKeys.containers.listPrefix(scope) }, { throwOnError: true })
		);
		return () => resourcePoller.stop();
	});
	const canUpdateContainers = $derived(hasShownPermission('image-updates:apply'));
	const canStartContainers = $derived(hasShownPermission('containers:start'));
	const canStopContainers = $derived(hasShownPermission('containers:stop'));
	const canRestartContainers = $derived(hasShownPermission('containers:restart'));
	const canDeleteContainers = $derived(hasShownPermission('containers:delete'));
	const canConvertToCompose = $derived(
		hasShownPermission('projects:create') && settingsStore.current?.experimentalFeaturesEnabled === true
	);
	const selectedEnvironmentIds = $derived(
		new Set(containers.data?.filter((c) => selectedIds?.includes(rowKey(c))).map((c) => c.environmentId))
	);

	function handleBulkConvert(ids: string[]) {
		const convertible = (containers.data ?? []).filter((c) => ids.includes(rowKey(c)) && !c.labels?.[COMPOSE_PROJECT_LABEL]);
		if (convertible.length === 0) return;
		const fromEnv = encodeURIComponent(convertible[0]!.environmentId);
		goto(resolve(`/(app)/projects/new?fromContainers=${convertible.map((c) => c.id).join(',')}&fromEnv=${fromEnv}`));
	}

	function filterUpdatableContainerIds() {
		return selectedIds?.filter((id) => {
			const container = containers.data?.find((c) => rowKey(c) === id);
			return container?.updateInfo?.hasUpdate;
		});
	}

	function handleSelectedBulkUpdate(ids: string[]) {
		const validUpdateIds = filterUpdatableContainerIds();

		if (!validUpdateIds?.length) {
			return;
		}

		handleBulkUpdate(validUpdateIds, ids);
	}

	// Mounted only while a row is targeted, so each open gets fresh state.
	let killTarget = $state<ContainerRow | null>(null);

	function openKillDialog(container: ContainerRow) {
		killTarget = container;
	}

	let tablePreferencesReady = $state(false);

	function setTablePreferencesReady(ready: boolean) {
		const wasReady = tablePreferencesReady;
		tablePreferencesReady = ready;
		if (!ready || wasReady) return;

		const persistedInternal = (customSettings['showInternalContainers'] as boolean) ?? false;
		const persistedHidden = (customSettings['showHiddenContainers'] as boolean) ?? false;
		const includeFlagsChanged =
			persistedInternal !== (requestOptions?.includeInternal ?? false) ||
			persistedHidden !== (requestOptions?.includeHidden ?? false);
		const persistedGroupByProject = (customSettings['groupByProject'] as boolean) ?? false;
		groupByProject = persistedGroupByProject;

		if (includeFlagsChanged || persistedGroupByProject) {
			requestOptions = {
				...requestOptions,
				includeInternal: persistedInternal,
				includeHidden: persistedHidden,
				pagination: { page: 1, limit: getCurrentLimit() }
			};
		}
		requestOptions = withSupportedSort(requestOptions);
	}

	onMount(() => {
		updateTableMounted = true;
		const unsubscribeActivities = activityStore.subscribeActivities(updateActivities.observe);
		if (!resourceSortSupported) tablePreferences?.persistSort(requestOptions?.sort);

		return () => {
			updateTableMounted = false;
			unsubscribeActivities();
			statsManager.destroy();
		};
	});

	function setGroupByProject(value: boolean) {
		// The two groupings are mutually exclusive.
		customSettings = { ...customSettings, groupByProject: value, ...(value && { groupByEnvironment: false }) };
		tablePreferences?.persistCustomSettings(customSettings);
		groupByProject = value;
		requestOptions = {
			...requestOptions,
			pagination: { page: 1, limit: getCurrentLimit() }
		};
	}

	function setGroupByEnvironment(value: boolean) {
		if (value && groupByProject) setGroupByProject(false);
		customSettings = { ...customSettings, groupByEnvironment: value };
		tablePreferences?.persistCustomSettings(customSettings);
	}

	function toggleGroup(groupName: string) {
		collapsedGroupsState.current = {
			...collapsedGroupsState.current,
			// Groups with no recorded state render collapsed, so toggle from that default
			[groupName]: !(collapsedGroupsState.current[groupName] ?? true)
		};
	}

	const columns = $derived([
		...environmentColumns<ContainerRow>(),
		{ accessorKey: 'id', title: m.common_id(), cell: IdCell, hidden: true },
		{
			accessorKey: 'names',
			id: 'name',
			title: m.common_name(),
			sortable: !groupByProject,
			cell: NameCell
		},
		{
			accessorKey: 'state',
			title: m.common_state(),
			sortable: !groupByProject,
			cell: StateCell
		},
		{
			id: 'updates',
			accessorFn: (row) => {
				if (row.updateInfo?.hasUpdate) return 'has_update';
				if (row.updateInfo?.error) return 'error';
				if (row.updateInfo) return 'up_to_date';
				return 'unknown';
			},
			title: m.updates(),
			clientSort: !groupByProject,
			cell: UpdatesCell
		},
		{
			id: 'cpuUsage',
			// TanStack only sorts accessor columns; ordering still happens on the server.
			accessorFn: (row) => containerSortValue(row, 'cpuUsage'),
			title: m.cpu_usage(),
			sortable: !groupByProject && resourceSortSupported,
			align: 'center',
			card: 'meter',
			cell: CPUCell
		},
		{
			id: 'memoryUsage',
			accessorFn: (row) => containerSortValue(row, 'memoryUsage'),
			title: m.memory_usage(),
			sortable: !groupByProject && resourceSortSupported,
			align: 'center',
			card: 'meter',
			cell: MemoryCell
		},
		{
			id: 'networkRx',
			accessorFn: (row) => row.resourceSample?.networkRxBytesPerSecond,
			title: m.network_received(),
			sortable: false,
			align: 'center',
			card: 'field',
			cell: NetworkRxCell,
			hidden: true
		},
		{
			id: 'networkTx',
			accessorFn: (row) => row.resourceSample?.networkTxBytesPerSecond,
			title: m.network_sent(),
			sortable: false,
			align: 'center',
			card: 'field',
			cell: NetworkTxCell,
			hidden: true
		},
		{
			accessorKey: 'status',
			title: m.common_status(),
			card: 'footerEnd',
			cell: StatusCell,
			filterOptions: containerStatusFilters
		},
		{
			accessorKey: 'networkSettings',
			id: 'ipAddress',
			title: m.containers_ip_address(),
			sortable: false,
			card: 'footer',
			cardIcon: NetworksIcon,
			cell: IPAddressCell,
			hidden: true
		},
		{
			accessorKey: 'ports',
			title: m.common_ports(),
			sortable: !groupByProject,
			card: 'footer',
			cardLabel: false,
			cell: PortsCell
		},
		{
			accessorKey: 'created',
			title: m.common_created(),
			sortable: !groupByProject,
			card: 'hidden',
			cell: CreatedCell,
			hidden: true
		},
		{
			id: 'label',
			accessorFn: (row) => Object.keys(row.labels ?? {}).length,
			title: m.common_labels(),
			hidden: true
		}
	] satisfies ColumnSpec<ContainerRow>[]);

	const HEALTH_SUFFIX = /\s*\((healthy|unhealthy|health: starting)\)$/;
	const healthStatus = {
		healthy: { class: 'text-success', label: m.health_status_healthy },
		unhealthy: { class: 'text-destructive', label: m.health_status_unhealthy },
		'health: starting': { class: 'text-warning', label: m.health_status_starting }
	};

	const mobileFields = [
		{ id: 'id', label: m.common_id(), defaultVisible: false },
		{ id: 'state', label: m.common_state(), defaultVisible: true },
		{ id: 'updates', label: m.updates(), defaultVisible: true },
		{ id: 'cpuUsage', label: m.cpu_usage(), defaultVisible: false },
		{ id: 'memoryUsage', label: m.memory_usage(), defaultVisible: false },
		{ id: 'networkRx', label: m.network_received(), defaultVisible: false },
		{ id: 'networkTx', label: m.network_sent(), defaultVisible: false },
		{ id: 'status', label: m.common_status(), defaultVisible: true },
		{ id: 'image', label: m.common_image(), defaultVisible: true },
		{
			id: 'ipAddress',
			label: m.containers_ip_address(),
			defaultVisible: false
		},
		{ id: 'ports', label: m.common_ports(), defaultVisible: true },
		{ id: 'created', label: m.common_created(), defaultVisible: false }
	];

	const bulkActions = $derived.by<BulkAction[]>(() => {
		const actions: BulkAction[] = [];
		if (canStartContainers) {
			actions.push({
				id: 'start',
				label: m.containers_bulk_start({
					count: selectedIds?.length ?? 0
				}),
				action: 'start',
				onclick: handleBulkStart,
				loading: isBulkLoading.start,
				disabled: !resourcesCurrent || isAnyLoading,
				icon: PlayIcon
			});
		}
		if (canUpdateContainers && filterUpdatableContainerIds()?.length > 0) {
			actions.push({
				id: 'update',
				label: m.containers_bulk_update({
					count: filterUpdatableContainerIds()?.length ?? 0
				}),
				action: 'update',
				onclick: handleSelectedBulkUpdate,
				loading: isBulkLoading.update,
				disabled: !resourcesCurrent || isAnyLoading,
				icon: UpdateIcon
			});
		}
		if (canStopContainers) {
			actions.push({
				id: 'stop',
				label: m.containers_bulk_stop({
					count: selectedIds?.length ?? 0
				}),
				action: 'stop',
				onclick: handleBulkStop,
				loading: isBulkLoading.stop,
				disabled: !resourcesCurrent || isAnyLoading,
				icon: StopIcon
			});
		}
		if (canRestartContainers) {
			actions.push({
				id: 'restart',
				label: m.containers_bulk_restart({
					count: selectedIds?.length ?? 0
				}),
				action: 'restart',
				onclick: handleBulkRestart,
				loading: isBulkLoading.restart,
				disabled: !resourcesCurrent || isAnyLoading,
				icon: RefreshIcon
			});
		}
		if (canDeleteContainers) {
			actions.push({
				id: 'remove',
				label: m.containers_bulk_remove({
					count: selectedIds?.length ?? 0
				}),
				action: 'remove',
				onclick: handleBulkRemove,
				loading: isBulkLoading.remove,
				disabled: !resourcesCurrent || isAnyLoading,
				icon: TrashIcon
			});
		}
		if (canConvertToCompose) {
			actions.push({
				id: 'convert',
				label: m.containers_bulk_convert({
					count: selectedIds?.length ?? 0
				}),
				action: 'base',
				onclick: handleBulkConvert,
				disabled: !resourcesCurrent || isAnyLoading || selectedEnvironmentIds.size > 1,
				icon: ProjectsIcon
			});
		}
		return actions;
	});

	function getGroupIcon(groupName: string) {
		return groupName.startsWith(ENVIRONMENT_GROUP_PREFIX) ? EnvironmentsIcon : ProjectsIcon;
	}

	function getGroupName(item: ContainerRow): string {
		return getProjectName(item);
	}

	function getContainerIconVariant(state: string): 'emerald' | 'red' | 'amber' | 'gray' {
		if (state === 'running') return 'emerald';
		if (state === 'dead') return 'red';
		if (state === 'exited') return 'gray';
		return 'amber';
	}
</script>

{#if resourcesCurrent}
	<ContainerStatsSync {statsManager} targetIds={shouldConnect} />
{/if}

{#snippet IPAddressCell({ item, view }: { item: ContainerSummary; view: TableViewMode })}
	{@const ipAddresses = getContainerIpAddresses(item)}
	{#if view === 'grid'}
		<span class="font-mono">{ipAddresses.length > 0 ? ipAddresses.join(', ') : m.common_na()}</span>
	{:else if ipAddresses.length > 0}
		<div class="space-y-0.5">
			{#each ipAddresses as ipAddress (ipAddress)}
				<div class="font-mono text-sm leading-tight">{ipAddress}</div>
			{/each}
		</div>
	{:else}
		<span class="font-mono text-sm">{m.common_na()}</span>
	{/if}
{/snippet}

{#snippet IPAddressesField(ipAddresses: string[])}
	{#if ipAddresses.length > 0}
		<span class="flex flex-col gap-0.5">
			{#each ipAddresses as ipAddress (ipAddress)}
				<span class="font-mono text-xs leading-tight">{ipAddress}</span>
			{/each}
		</span>
	{:else}
		<span class="font-mono text-xs">{m.common_na()}</span>
	{/if}
{/snippet}

{#snippet ImageReferenceField(reference: string)}
	<code class="font-mono text-xs-plus leading-5 break-all whitespace-normal">{reference}</code>
{/snippet}

{#snippet PortsField(item: ContainerRow)}
	<PortBadge ports={item.ports ?? []} environmentId={item.environmentId} hideExposed={hideExposedPorts} />
{/snippet}

{#snippet UsageTile({
	item,
	title,
	percent,
	unavailable
}: {
	item: ContainerSummary;
	title: string;
	percent: number | undefined;
	unavailable: boolean;
})}
	{@const stopped = item.state !== 'running'}
	{@const meterValue = stopped ? 0 : Math.min(100, percent ?? 0)}
	<div class="flex min-w-0 flex-col gap-2">
		<div class="flex items-baseline justify-between gap-2 text-xs">
			<span class="truncate text-muted-foreground">{title}</span>
			<span class="font-medium text-foreground tabular-nums">
				{!stopped && unavailable && percent === undefined ? m.common_unavailable() : formatUsagePercent(percent, stopped)}
			</span>
		</div>
		<Progress value={meterValue} max={100} class="h-1.5" tone={getUsageTone(meterValue)} />
	</div>
{/snippet}

{#snippet CPUCell({ item, view }: { item: ContainerSummary; view: TableViewMode })}
	{#if view === 'grid'}
		{@render UsageTile({
			item,
			title: m.cpu_usage(),
			percent: resourceSortActive ? item.resourceSample?.cpuPercent : statsManager.getCPUPercent(rowKey(item)),
			unavailable: resourceSortActive ? !item.resourceSample : statsManager.hasError(rowKey(item))
		})}
	{:else if resourceSortActive}
		<ContainerStatsCell
			value={item.resourceSample?.cpuPercent}
			unavailable={!item.resourceSample}
			stopped={item.state !== 'running'}
			type="cpu"
		/>
	{:else}
		<ContainerStatsCell
			value={statsManager.getCPUPercent(rowKey(item))}
			loading={statsManager.isLoading(rowKey(item)) ?? false}
			unavailable={statsManager.hasError(rowKey(item))}
			stopped={item.state !== 'running'}
			type="cpu"
		/>
	{/if}
{/snippet}

{#snippet MemoryCell({ item, view }: { item: ContainerSummary; view: TableViewMode })}
	{#if view === 'grid'}
		{@const memoryData = resourceSortActive
			? { usage: item.resourceSample?.memoryUsageBytes, limit: item.resourceSample?.memoryLimitBytes }
			: statsManager.getMemoryUsage(rowKey(item))}
		{@render UsageTile({
			item,
			title: m.memory_usage(),
			percent: memoryData?.usage !== undefined && memoryData.limit ? (memoryData.usage / memoryData.limit) * 100 : undefined,
			unavailable: resourceSortActive ? !item.resourceSample : statsManager.hasError(rowKey(item))
		})}
	{:else if resourceSortActive}
		<ContainerStatsCell
			value={item.resourceSample?.memoryUsageBytes}
			limit={item.resourceSample?.memoryLimitBytes}
			unavailable={!item.resourceSample}
			stopped={item.state !== 'running'}
			type="memory"
		/>
	{:else}
		{@const memoryData = statsManager.getMemoryUsage(rowKey(item))}
		<ContainerStatsCell
			value={memoryData?.usage}
			limit={memoryData?.limit}
			unavailable={statsManager.hasError(rowKey(item))}
			stopped={item.state !== 'running'}
			type="memory"
		/>
	{/if}
{/snippet}

{#snippet NetworkRxCell({ item }: { item: ContainerSummary })}
	<span class="text-sm whitespace-nowrap tabular-nums">{networkRateLabel(item, 'networkRxBytesPerSecond')}</span>
{/snippet}

{#snippet NetworkTxCell({ item }: { item: ContainerSummary })}
	<span class="text-sm whitespace-nowrap tabular-nums">{networkRateLabel(item, 'networkTxBytesPerSecond')}</span>
{/snippet}

{#snippet PortsCell({ item, view }: { item: ContainerRow; view: TableViewMode })}
	{#if view === 'list' || (item.ports?.length ?? 0) > 0}
		<PortBadge
			ports={item.ports ?? []}
			environmentId={item.environmentId}
			hideExposed={hideExposedPorts}
			wrap={view === 'grid'}
		/>
	{/if}
{/snippet}

{#snippet StatusCell({ item, view }: { item: ContainerRow; view: TableViewMode })}
	{@const healthMatch = item.status?.match(HEALTH_SUFFIX)}
	{@const health = healthMatch ? healthStatus[healthMatch[1] as keyof typeof healthStatus] : undefined}
	<span class="inline-flex min-w-0 items-center gap-1.5">
		{#if view === 'grid'}
			<ClockIcon class="size-3.5 shrink-0" />
		{:else if health}
			<HealthIcon class="size-4 shrink-0 {health.class}" aria-hidden={false} aria-label={health.label()} />
		{/if}
		<span class="truncate">{item.status?.replace(HEALTH_SUFFIX, '')}</span>
	</span>
{/snippet}

{#snippet HealthIndicator(item: ContainerRow)}
	{@const healthMatch = item.status?.match(HEALTH_SUFFIX)}
	{@const health = healthMatch ? healthStatus[healthMatch[1] as keyof typeof healthStatus] : undefined}
	{#if health}
		<span class="inline-flex items-center gap-1 text-xs font-medium {health.class}">
			<HealthIcon class="size-4 shrink-0" />
			{health.label()}
		</span>
	{/if}
{/snippet}

{#snippet NameBadges(item: ContainerRow)}
	{@const quadletHref = quadletUnitHref(item.labels, item.environmentId)}
	{#if item.hidden}
		<Badge variant="gray" size="sm">{m.hidden()}</Badge>
	{/if}
	{#if quadletHref}
		<Badge variant="purple" size="sm" href={quadletHref}>
			{m.podman_managed_by_quadlet()}
		</Badge>
	{/if}
{/snippet}

{#snippet NameCell({ item, view }: { item: ContainerRow; view: TableViewMode })}
	{@const dockerName = getContainerDisplayName(item)}
	{@const name = displayedContainerName(item)}
	{@const iconUrl = getThemedIconUrl(item, mode.current)}
	{@const projectLabel = groupByProject ? undefined : item.labels?.[COMPOSE_PROJECT_LABEL]}
	{@const iconVariant = getContainerIconVariant(item.state)}
	{@const href = resolve(`/(app)/containers/[containerId]?env=${encodeURIComponent(item.environmentId)}`, {
		containerId: item.id
	})}
	{#if view === 'grid'}
		<div class="flex min-w-0 items-center gap-3">
			<IconImage
				src={iconUrl}
				alt=""
				fallback={ContainersIcon}
				class="size-6 {iconTextClass[iconVariant]}"
				containerClass="size-10 shrink-0 rounded-xl {iconBgClass[iconVariant]}"
			/>
			<div class="flex min-w-0 flex-col">
				<div class="flex min-w-0 items-center gap-2">
					<ContainerTableName {name} {dockerName} {href} watchHostname={() => watchHostname(item)} />
					{@render NameBadges(item)}
				</div>
				{#if projectLabel}
					<span class="truncate text-xs font-normal text-muted-foreground" title={projectLabel}>
						{projectLabel}
					</span>
				{/if}
			</div>
		</div>
	{:else}
		<div class="flex w-full min-w-0 items-center gap-2">
			<IconImage
				src={iconUrl}
				alt=""
				fallback={ContainersIcon}
				class="size-6 {iconTextClass[iconVariant]}"
				containerClass="size-8 shrink-0 {iconBgClass[iconVariant]}"
			/>
			<div class="flex min-w-0 flex-1 flex-col">
				<div class="flex min-w-0 items-center gap-2">
					<ContainerTableName {name} {dockerName} {href} class="font-medium" watchHostname={() => watchHostname(item)} />
					{@render NameBadges(item)}
					{#if projectLabel}
						<Badge variant="gray" size="sm" class="max-w-40" title={projectLabel}>
							<span class="block min-w-0 truncate">
								{projectLabel}
							</span>
						</Badge>
					{/if}
				</div>
				<a
					class="block w-0 min-w-full truncate font-mono text-xs text-muted-foreground hover:text-foreground hover:underline"
					title={item.image}
					href={resolve(`/(app)/images/[imageId]?env=${encodeURIComponent(item.environmentId)}`, { imageId: item.imageId })}
				>
					{item.image}
				</a>
			</div>
		</div>
	{/if}
{/snippet}

{#snippet IdCell({ item }: { item: ContainerSummary })}
	<span class="font-mono text-sm">{String(item.id)}</span>
{/snippet}

{#snippet StateCell({ item, view }: { item: ContainerRow; view: TableViewMode })}
	{@const status = getRowActionStatus(item)}
	<div class="flex items-center gap-2">
		{#if status === 'updating'}
			<Badge variant="primary" minWidth="20" beam>{getActionStatusMessage(status)}</Badge>
		{:else if status}
			<div class="flex items-center gap-1.5">
				<Spinner class="size-3.5" />
				<span class="text-xs font-medium text-muted-foreground">
					{getActionStatusMessage(status)}
				</span>
			</div>
		{:else}
			<Badge variant={getStateBadgeVariant(item.state)} minWidth="20">{getContainerStatusLabel(item.state)}</Badge>
		{/if}
		{#if view === 'list'}
			<div class="flex items-center gap-1">
				{@render StateActions(item, status)}
			</div>
		{:else}
			{@render HealthIndicator(item)}
		{/if}
	</div>
{/snippet}

{#snippet StateActions(item: ContainerRow, status: ActionStatus)}
	{#if canStartContainers || canStopContainers}
		<span class="flex size-7 shrink-0 items-center justify-center">
			{#if !status && item.state !== 'running' && hasPermission('containers:start', item.environmentId)}
				<ArcaneButton
					action="base"
					tone="ghost"
					size="icon"
					class="size-7 text-success! hover:bg-success/10"
					onclick={() => performContainerAction('start', item.id, item.environmentId)}
					disabled={!resourcesCurrent || isBulkActionRunning}
					icon={PlayIcon}
					title={m.common_start()}
				/>
			{:else if !status && item.state === 'running' && hasPermission('containers:stop', item.environmentId)}
				<ArcaneButton
					action="base"
					tone="ghost"
					size="icon"
					class="size-7 text-muted-foreground! hover:bg-destructive/10 hover:text-destructive!"
					onclick={() => performContainerAction('stop', item.id, item.environmentId)}
					disabled={!resourcesCurrent || isBulkActionRunning}
					title={m.common_stop()}
					icon={StopIcon}
				/>
			{/if}
		</span>
	{/if}
	{#if canUpdateContainers}
		<span class="flex size-7 shrink-0 items-center justify-center">
			{#if !status && item.updateInfo?.hasUpdate && hasPermission('image-updates:apply', item.environmentId)}
				<ArcaneButton
					action="base"
					tone="ghost"
					size="icon"
					class="size-7"
					onclick={() => handleUpdateContainer(item)}
					disabled={!resourcesCurrent || isBulkActionRunning}
					title={m.update_container()}
					icon={UpdateIcon}
				/>
			{/if}
		</span>
	{/if}
{/snippet}

{#snippet ContainerUpdateItem(item: ContainerRow)}
	{@const imageRef = parseImageRef(item.image)}
	<ImageUpdateItem
		updateInfo={item.updateInfo}
		imageId={item.imageId}
		imageRef={item.image}
		containerId={item.id}
		environmentId={item.environmentId}
		tagUpdates={item.updateStrategy
			? item.updateStrategy !== 'digest'
			: item.labels?.['com.getarcaneapp.arcane.updater.strategy']?.trim() === 'tag'}
		repo={imageRef.repo}
		tag={imageRef.tag}
		debugHasUpdate={false}
	/>
{/snippet}

{#snippet UpdatesCell({ item }: { item: ContainerRow })}
	{@render ContainerUpdateItem(item)}
{/snippet}

{#snippet CreatedCell({ item }: { item: ContainerSummary })}
	<span class="text-sm">
		{item.created ? formatDateTimeShort(Temporal.Instant.fromEpochMilliseconds(item.created * 1000)) : m.common_na()}
	</span>
{/snippet}

{#snippet ContainerMobileName(item: ContainerRow)}
	<ContainerTableName
		name={displayedContainerName(item)}
		dockerName={getContainerDisplayName(item)}
		maxWidth="full"
		watchHostname={() => watchHostname(item)}
	/>
{/snippet}

{#snippet ContainerMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: ContainerRow;
	mobileFieldVisibility: FieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={(item) => {
			const iconUrl = getThemedIconUrl(item, mode.current);
			return {
				component: ContainersIcon,
				variant: getContainerIconVariant(item.state),
				imageUrl: iconUrl ?? undefined,
				alt: getContainerDisplayName(item)
			};
		}}
		title={displayedContainerName}
		titleContent={ContainerMobileName}
		subtitle={(item) => ((mobileFieldVisibility['id'] ?? true) && item.id.length > 12 ? item.id : null)}
		badges={[
			(item) =>
				(mobileFieldVisibility['state'] ?? true)
					? {
							variant: getStateBadgeVariant(item.state),
							text: getContainerStatusLabel(item.state)
						}
					: null
		]}
		fields={[
			{
				label: m.common_image(),
				getValue: (item: ContainerSummary) => item.image,
				icon: ImagesIcon,
				iconVariant: 'blue' as const,
				type: 'component' as const,
				component: ImageReferenceField,
				layout: 'stacked' as const,
				show: mobileFieldVisibility['image'] ?? true
			},
			{
				label: m.common_status(),
				getValue: (item: ContainerSummary) => item.status,
				icon: ClockIcon,
				iconVariant: 'purple' as const,
				show: (mobileFieldVisibility['status'] ?? true) && !(mobileFieldVisibility['state'] ?? true) && item.status !== undefined
			},
			{
				label: m.common_ports(),
				getValue: (item: ContainerRow) => item,
				icon: NetworksIcon,
				iconVariant: 'blue' as const,
				type: 'component' as const,
				component: PortsField,
				show: (mobileFieldVisibility['ports'] ?? true) && (item.ports?.length ?? 0) > 0
			},
			{
				label: m.updates(),
				getValue: (item: ContainerRow) => item,
				icon: UpdateIcon,
				iconVariant: 'purple' as const,
				type: 'component' as const,
				component: ContainerUpdateItem,
				show: mobileFieldVisibility['updates'] ?? true
			},
			{
				label: m.containers_ip_address(),
				getValue: (item: ContainerSummary) => getContainerIpAddresses(item),
				icon: NetworksIcon,
				iconVariant: 'sky' as const,
				type: 'component' as const,
				component: IPAddressesField,
				show: mobileFieldVisibility['ipAddress'] ?? false
			},
			{
				label: m.cpu_usage(),
				getValue: (item: ContainerSummary) => {
					if (item.state !== 'running') return m.common_na();
					if (resourceSortActive) {
						const cpu = item.resourceSample?.cpuPercent;
						return cpu === undefined ? m.common_unavailable() : `${cpu.toFixed(1)}%`;
					}
					const cpu = statsManager.getCPUPercent(rowKey(item));
					if (cpu === undefined) return statsManager.hasError(rowKey(item)) ? m.common_unavailable() : '...';
					return `${cpu.toFixed(1)}%`;
				},
				icon: ClockIcon,
				iconVariant: 'orange' as const,
				show: mobileFieldVisibility['cpuUsage'] ?? false
			},
			{
				label: m.memory_usage(),
				getValue: (item: ContainerSummary) => {
					if (item.state !== 'running') return m.common_na();
					if (resourceSortActive) {
						const usage = item.resourceSample?.memoryUsageBytes;
						return usage === undefined ? m.common_unavailable() : `${(usage / 1024 / 1024).toFixed(0)} MB`;
					}
					const memData = statsManager.getMemoryUsage(rowKey(item));
					if (!memData?.usage) return statsManager.hasError(rowKey(item)) ? m.common_unavailable() : '...';
					return `${(memData.usage / 1024 / 1024).toFixed(0)} MB`;
				},
				icon: ClockIcon,
				iconVariant: 'purple' as const,
				show: mobileFieldVisibility['memoryUsage'] ?? false
			},
			{
				label: m.network_received(),
				getValue: (item: ContainerSummary) => networkRateLabel(item, 'networkRxBytesPerSecond'),
				icon: NetworksIcon,
				iconVariant: 'sky' as const,
				show: mobileFieldVisibility['networkRx'] ?? false
			},
			{
				label: m.network_sent(),
				getValue: (item: ContainerSummary) => networkRateLabel(item, 'networkTxBytesPerSecond'),
				icon: NetworksIcon,
				iconVariant: 'sky' as const,
				show: mobileFieldVisibility['networkTx'] ?? false
			}
		]}
		footer={(mobileFieldVisibility['created'] ?? false)
			? {
					label: m.common_created(),
					getValue: (item) => formatDateTimeShort(Temporal.Instant.fromEpochMilliseconds(item.created * 1000)),
					icon: ClockIcon
				}
			: undefined}
		rowActions={RowActions}
		href={(item: ContainerRow) =>
			resolve(`/(app)/containers/[containerId]?env=${encodeURIComponent(item.environmentId)}`, { containerId: item.id })}
	/>
{/snippet}

{#snippet RowActions({ item, view }: { item: ContainerRow; view?: TableViewMode })}
	{#if resourcesCurrent}
		{@const status = actionStatus[rowKey(item)]}
		{@const envId = item.environmentId}
		{@const inlineStateActions = view === 'grid' || (view === 'list' && columnVisibility['state'] !== false)}
		{#if view === 'grid'}
			{@render StateActions(item, getRowActionStatus(item))}
		{/if}
		<RowActionsMenu name={getContainerDisplayName(item)}>
			<DropdownMenu.Item
				onclick={() =>
					goto(resolve(`/(app)/containers/[containerId]?env=${encodeURIComponent(envId)}`, { containerId: item.id }))}
				disabled={isBulkActionRunning || !!status}
			>
				<InspectIcon class="size-4" />
				{m.common_inspect()}
			</DropdownMenu.Item>

			{#if hasPermission('containers:update', envId) && !item.redeployDisabled && !item.labels?.[COMPOSE_PROJECT_LABEL]}
				<DropdownMenu.Item
					onclick={() =>
						goto(resolve(`/(app)/containers/[containerId]/edit?env=${encodeURIComponent(envId)}`, { containerId: item.id }))}
					disabled={isBulkActionRunning || !!status}
				>
					<EditIcon class="size-4" />
					{m.common_edit()}
				</DropdownMenu.Item>
			{/if}

			{#if canConvertToCompose && hasPermission('projects:create', envId) && !item.labels?.[COMPOSE_PROJECT_LABEL]}
				<DropdownMenu.Item
					onclick={() => goto(resolve(`/(app)/projects/new?fromContainers=${item.id}&fromEnv=${encodeURIComponent(envId)}`))}
					disabled={isBulkActionRunning || !!status}
				>
					<ProjectsIcon class="size-4" />
					{m.compose_convert_action()}
				</DropdownMenu.Item>
			{/if}

			<DropdownMenu.Separator />

			{#if !inlineStateActions && item.updateInfo?.hasUpdate && hasPermission('image-updates:apply', envId)}
				<ActionMenuItem
					onclick={() => handleUpdateContainer(item)}
					disabled={isBulkActionRunning || !!status}
					icon={UpdateIcon}
					label={status === 'updating' ? '' : m.common_update()}
					loading={status === 'updating'}
				/>
			{/if}
			{#if item.state === 'paused'}
				<IfPermitted perm="containers:pause" {envId}>
					<ActionMenuItem
						onclick={() => performContainerAction('unpause', item.id, envId)}
						disabled={isBulkActionRunning || !!status}
						icon={PlayIcon}
						label={m.common_unpause()}
						loading={status === 'unpausing'}
					/>
				</IfPermitted>
			{:else if item.state !== 'running'}
				{#if !inlineStateActions && hasPermission('containers:start', envId)}
					<ActionMenuItem
						onclick={() => performContainerAction('start', item.id, envId)}
						disabled={isBulkActionRunning || !!status}
						icon={PlayIcon}
						label={m.common_start()}
						loading={status === 'starting'}
					/>
				{/if}
			{:else}
				{#if !inlineStateActions}
					<IfPermitted perm="containers:stop" {envId}>
						<ActionMenuItem
							icon={StopIcon}
							label={m.common_stop()}
							onclick={() => performContainerAction('stop', item.id, envId)}
							loading={status === 'stopping'}
							disabled={isBulkActionRunning || !!status}
						/>
					</IfPermitted>
				{/if}

				<IfPermitted perm="containers:restart" {envId}>
					<ActionMenuItem
						icon={RefreshIcon}
						label={m.common_restart()}
						onclick={() => performContainerAction('restart', item.id, envId)}
						loading={status === 'restarting'}
						disabled={isBulkActionRunning || !!status}
					/>
				</IfPermitted>

				<IfPermitted perm="containers:pause" {envId}>
					<ActionMenuItem
						onclick={() => performContainerAction('pause', item.id, envId)}
						disabled={isBulkActionRunning || !!status}
						icon={PauseIcon}
						label={m.common_pause()}
						loading={status === 'pausing'}
					/>
				</IfPermitted>
			{/if}

			{#if (item.state === 'running' || item.state === 'paused') && hasPermission('containers:kill', envId)}
				<DropdownMenu.Item onclick={() => openKillDialog(item)} disabled={isBulkActionRunning || !!status}>
					<ZapIcon class="size-4" />
					{m.common_kill()}
				</DropdownMenu.Item>
			{/if}

			<IfPermitted perm="containers:redeploy" {envId}>
				{#if item.redeployDisabled}
					<DropdownMenu.Item disabled title={m.common_redeploy_disabled_arcane_self()}>
						<RedeployIcon class="size-4 opacity-50" />
						{m.common_redeploy()}
					</DropdownMenu.Item>
				{:else}
					<ActionMenuItem
						onclick={() => handleRedeployContainer(item)}
						disabled={isBulkActionRunning || !!status}
						icon={RedeployIcon}
						label={m.common_redeploy()}
						loading={status === 'redeploying'}
					/>
				{/if}
			</IfPermitted>

			<DropdownMenu.Separator />

			<IfPermitted perm="containers:delete" {envId}>
				<ActionMenuItem
					icon={TrashIcon}
					label={m.common_remove()}
					onclick={() => handleRemoveContainer(item.id, getContainerDisplayName(item), envId)}
					loading={status === 'removing'}
					disabled={isBulkActionRunning || !!status}
					destructive
				/>
			</IfPermitted>
		</RowActionsMenu>
	{/if}
{/snippet}

{#if !resourceSortSupported && !groupByProject && environmentStore.shown.length > 0}
	<Alert.Root class="mb-4">
		<InfoIcon class="size-4" />
		<Alert.Title>{m.containers_resource_sort_unsupported()}</Alert.Title>
	</Alert.Root>
{/if}

{#if resourceSortActive && resourcePoller.error}
	<Alert.Root variant="destructive" class="mb-4">
		<AlertIcon class="size-4" />
		<Alert.Title>{m.containers_resource_refresh_failed({ message: resourcePoller.error })}</Alert.Title>
	</Alert.Root>
{/if}

<ArcaneTable
	bind:this={tablePreferences}
	persistKey="arcane-container-table"
	items={containers}
	bind:requestOptions={() => tableRequestOptions, (next) => (requestOptions = withSupportedSort(next))}
	bind:selectedIds
	bind:mobileFieldVisibility
	bind:customSettings
	bind:columnVisibility
	bind:viewMode
	bind:preferencesReady={() => tablePreferencesReady, setTablePreferencesReady}
	{withoutFilters}
	{loading}
	{onRetry}
	{refreshError}
	{columns}
	{mobileFields}
	{bulkActions}
	rowActions={RowActions}
	mobileCard={ContainerMobileCardSnippet}
	customViewOptions={CustomViewOptions}
	viewActions={GroupByMenu}
	groupedRows={tableGroupedRows}
	groupBy={groupByProject && !backendGroupedRows ? getGroupName : undefined}
	groupIcon={groupByEnvironment || groupByProject ? getGroupIcon : undefined}
	groupCollapsedState={collapsedGroups}
	onGroupToggle={toggleGroup}
>
	{#snippet emptyState()}
		<EmptyState icon={ContainersIcon} title={m.no_containers_yet()} description={m.containers_you_run_appear_here()} />
	{/snippet}
</ArcaneTable>

{#snippet CustomViewOptions()}
	<DropdownMenu.CheckboxItem
		checked={showSwarmTaskHostnames}
		aria-label={m.show_swarm_task_hostnames()}
		aria-describedby={hostnameHintId}
		onCheckedChange={(value) => {
			customSettings = { ...customSettings, showSwarmTaskHostnames: !!value };
			tablePreferences?.persistCustomSettings(customSettings);
		}}
	>
		<span class="flex flex-col">
			<span>{m.show_swarm_task_hostnames()}</span>
			<span id={hostnameHintId} class="text-xs text-muted-foreground">{m.search_and_sort_use_docker_names()}</span>
		</span>
	</DropdownMenu.CheckboxItem>
	<DropdownMenu.CheckboxItem
		checked={showInternal}
		onCheckedChange={(v) => setIncludeFlag('showInternalContainers', 'includeInternal', !!v)}
	>
		{`${m.common_show()} ${m.internal()} ${m.containers()}`}
	</DropdownMenu.CheckboxItem>
	<DropdownMenu.CheckboxItem
		checked={showHidden}
		onCheckedChange={(v) => setIncludeFlag('showHiddenContainers', 'includeHidden', !!v)}
	>
		{`${m.common_show()} ${m.hidden()} ${m.containers()}`}
	</DropdownMenu.CheckboxItem>
	<DropdownMenu.CheckboxItem
		checked={hideExposedPorts}
		onCheckedChange={(v) => {
			customSettings = { ...customSettings, hideExposedPorts: !!v };
			tablePreferences?.persistCustomSettings(customSettings);
		}}
	>
		{m.containers_hide_unexposed_ports()}
	</DropdownMenu.CheckboxItem>
{/snippet}

{#snippet GroupByMenu()}
	<DropdownMenu.Root>
		<DropdownMenu.Trigger>
			{#snippet child({ props })}
				<ArcaneButton
					{...props}
					action="base"
					tone="ghost"
					icon={LayersIcon}
					customLabel={m.group_by()}
					class="border border-input hover:bg-card/60 hover:text-inherit"
				/>
			{/snippet}
		</DropdownMenu.Trigger>
		<DropdownMenu.Content align="end">
			<DropdownMenu.CheckboxItem checked={groupByProject} onCheckedChange={(v) => setGroupByProject(!!v)}>
				{m.project()}
			</DropdownMenu.CheckboxItem>
			<DropdownMenu.CheckboxItem checked={groupByEnvironment} onCheckedChange={(v) => setGroupByEnvironment(!!v)}>
				{m.environment()}
			</DropdownMenu.CheckboxItem>
		</DropdownMenu.Content>
	</DropdownMenu.Root>
{/snippet}

{#if killTarget}
	<KillContainerDialog
		containerId={killTarget.id}
		containerName={getContainerDisplayName(killTarget)}
		environmentId={killTarget.environmentId}
		onClose={() => (killTarget = null)}
		onComplete={invalidateContainers}
	/>
{/if}
