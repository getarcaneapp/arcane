<script lang="ts">
	import { resolve } from '$app/paths';
	import type { PaginatedProject, Project, ProjectTag, ProjectTagOption } from '@getarcaneapp/types';
	import * as ArcaneTooltip from '@getarcaneapp/ui/arcane-tooltip';
	import { Badge } from '@getarcaneapp/ui/badge';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import { Label } from '@getarcaneapp/ui/label';
	import { Switch } from '@getarcaneapp/ui/switch';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { mode } from 'mode-watcher';
	import type { Snippet } from 'svelte';
	import { toast } from 'svelte-sonner';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import ActionMenuItem from '#lib/components/arcane-table/cells/action-menu-item.svelte';
	import RelativeTimeCell from '#lib/components/arcane-table/cells/relative-time-cell.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import type { ColumnSpec, MobileFieldVisibility, BulkAction } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import { PortBadge } from '#lib/components/badges/index.js';
	import ProjectTransferDialog, {
		projectTransferTargets
	} from '#lib/components/dialogs/project-transfer-dialog.svelte';
	import IconImage from '#lib/components/icon-image.svelte';
	import IfPermitted from '#lib/components/if-permitted.svelte';
	import ProjectTagEditor from '#lib/components/project-tag-editor.svelte';
	import ProjectUpdateItem from '#lib/components/project-update-item.svelte';
	import {
		AlertIcon,
		ContainersIcon,
		EditIcon,
		InspectIcon,
		PlayIcon,
		RestartIcon,
		StopIcon,
		TrashIcon,
		RedeployIcon
	} from '#lib/icons/index.js';
	import {
		FolderMoveIcon,
		FolderOpenIcon,
		LayersIcon,
		CalendarIcon,
		ProjectsIcon,
		GitBranchIcon,
		RefreshIcon,
		type IconType
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { projectService } from '#lib/services/project-service.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { hasAnyLoadingState } from '#lib/utils/bulk-actions.js';
	import { getStatusVariant, getThemedIconUrl, parseRuntimePorts } from '#lib/utils/docker.js';
	import {
		getProjectUpdateStatus,
		getProjectUpdateText,
		getProjectUpdateTooltip,
		getProjectUpdateVariant
	} from '#lib/utils/docker.js';
	import { type EnvironmentPage, type EnvironmentRow, hasShownPermission, rowKey } from '#lib/utils/environments.js';
	import { capitalizeFirstLetter } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';
	import { summarizeUpdateCheckResult } from '#lib/utils/update-actions.js';

	import { createProjectActions } from '../projects-table.actions';
	import type { ActionStatus } from '../projects-table.helpers';

	type ProjectRow = EnvironmentRow<Project>;

	let {
		projects,
		selectedIds = $bindable(),
		requestOptions = $bindable(),
		withoutFilters = false,
		showArchived = false,
		onToggleArchived,
		onRetry,
		refreshError,
		availableTags = [],
		emptyState
	}: {
		projects: EnvironmentPage<PaginatedProject>;
		selectedIds: string[];
		requestOptions: SearchPaginationSortRequest;
		withoutFilters?: boolean;
		showArchived?: boolean;
		onToggleArchived?: (checked: boolean) => void | Promise<void>;
		onRetry: () => Promise<unknown>;
		refreshError?: unknown;
		availableTags?: ProjectTagOption[];
		emptyState?: Snippet;
	} = $props();

	const actionStatus = $state<Record<string, ActionStatus>>({});
	let checkingProjectIds = $state.raw<Record<string, boolean>>({});
	let transferOpen = $state(false);
	let transferProject = $state.raw<ProjectRow | null>(null);
	let tagCatalog = $derived(availableTags);

	const isBulkLoading = $state({
		up: false,
		down: false,
		redeploy: false,
		archive: false,
		destroy: false
	});

	const queryClient = useQueryClient();

	async function refreshProjects() {
		await queryClient.invalidateQueries({ queryKey: queryKeys.projects.listPrefix(environmentStore.shownKey) });
	}

	async function checkProjectUpdates(project: ProjectRow) {
		const result = await projectService.checkUpdates(project.id, project.environmentId);
		summarizeUpdateCheckResult(result);
		await refreshProjects();
	}

	async function handleCheckProjectUpdates(project: ProjectRow) {
		if (checkingProjectIds[rowKey(project)]) {
			return;
		}

		checkingProjectIds = {
			...checkingProjectIds,
			[rowKey(project)]: true
		};

		try {
			const checked = await tryCatch(checkProjectUpdates(project));
			if (checked.error !== null) {
				toast.error(m.containers_check_updates_failed(), { description: extractApiErrorMessage(checked.error) });
			}
		} finally {
			checkingProjectIds = {
				...checkingProjectIds,
				[rowKey(project)]: false
			};
		}
	}

	async function handleTagToggle(project: ProjectRow, name: string, attached: boolean, color: ProjectTag['color']) {
		const response = await projectService.updateProjectTag(project.id, name, attached, color, project.environmentId);
		if (attached && !tagCatalog.some((tag) => tag.name === name)) {
			tagCatalog = [...tagCatalog, { name, color }].sort((a, b) => a.name.localeCompare(b.name));
		}
		await refreshProjects();
		return response.tags;
	}

	function getConfigurationErrorMessage(project: Project): string | undefined {
		const configurationError = project.configurationError;
		if (!configurationError) return undefined;
		const params = { path: configurationError.path, uid: configurationError.uid, gid: configurationError.gid };
		return configurationError.blocksOperations
			? m.env_file_unreadable_blocked(params)
			: m.env_file_unreadable_ignored(params);
	}

	function getStatusTooltip(project: Project): string | undefined {
		const configurationMessage = getConfigurationErrorMessage(project);
		if (configurationMessage) return configurationMessage;
		return project.status.toLowerCase() === 'unknown' && project.statusReason ? project.statusReason : undefined;
	}

	function getPublishedPorts(project: Project) {
		return (project.runtimeServices ?? []).flatMap((service) =>
			parseRuntimePorts(service.ports ?? [])
				.filter((port) => port.publicPort)
				.map((port) => ({ ...port, service: service.name }))
		);
	}

	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});
	const canDeployProject = $derived(hasShownPermission('projects:deploy'));
	const canDownProject = $derived(hasShownPermission('projects:down'));
	const canArchiveProject = $derived(hasShownPermission('projects:archive'));
	const canDeleteProject = $derived(hasShownPermission('projects:delete'));

	const {
		performProjectAction,
		handleDestroyProject,
		handleSyncFromGit,
		handleBulkUp,
		handleBulkDown,
		handleBulkRedeploy,
		handleBulkArchive,
		handleBulkDestroy
	} = createProjectActions({
		getRequestOptions: () => requestOptions,
		refreshProjects,
		setSelectedIds: (next) => {
			selectedIds = next;
		},
		actionStatus,
		isBulkLoading
	});

	const isAnyLoading = $derived(hasAnyLoadingState(actionStatus, isBulkLoading));
	const isBulkActionRunning = $derived(Object.values(isBulkLoading).some(Boolean));
	const showProjectsRoot = $derived(
		new Set((projects?.data ?? []).flatMap((project) => (project.projectsRoot ? [project.projectsRoot] : []))).size > 1
	);
	const selectedKeys = $derived(new Set(selectedIds));
	const selectedProjects = $derived((projects?.data ?? []).filter((project) => selectedKeys.has(rowKey(project))));
	const hasRedeployDisabledSelection = $derived.by(() => selectedProjects.some((project) => project.redeployDisabled));
	const hasArchivedSelection = $derived.by(() => selectedProjects.some((project) => project.isArchived));
	const isProjectArchiveBlocked = (project: Project) =>
		Number(project.runningCount) > 0 ||
		project.status === 'running' ||
		project.status === 'partially running' ||
		project.status === 'deploying' ||
		project.status === 'restarting';
	const hasRunningSelection = $derived.by(() => selectedProjects.some((project) => isProjectArchiveBlocked(project)));
	const hasConfigurationBlockedSelection = $derived.by(() =>
		selectedProjects.some((project) => project.configurationError?.blocksOperations)
	);
	const hasDiscoveredSelection = $derived.by(() => selectedProjects.some((project) => project.isDiscovered));

	const columns = $derived.by(
		() =>
			[
				...environmentColumns<ProjectRow>(),
				{ accessorKey: 'id', title: m.common_id(), hidden: true },
				{ accessorKey: 'name', title: m.common_name(), sortable: true, cell: NameCell },
				{
					id: 'tags',
					accessorFn: (row) => row.tags?.map((tag) => tag.name) ?? [],
					title: m.common_tags(),
					cell: TagsCell,
					filterOptions: tagCatalog.map((tag) => ({ label: tag.name, value: tag.name }))
				},
				{ accessorKey: 'path', title: m.common_working_directory(), sortable: true, cell: DirectoryCell },
				{ accessorKey: 'gitOpsManagedBy', title: m.projects_col_provider(), cell: ProviderCell },
				{ accessorKey: 'status', title: m.common_status(), sortable: true, cell: StatusCell },
				{
					id: 'updates',
					accessorFn: (row) => getProjectUpdateStatus(row.updateInfo),
					title: m.updates(),
					sortable: false,
					cell: UpdatesCell
				},
				{
					id: 'ports',
					accessorFn: (row) => row.runtimeServices?.flatMap((service) => service.ports ?? []) ?? [],
					title: m.common_ports(),
					sortable: false,
					cell: PortsCell
				},
				{ accessorKey: 'createdAt', title: m.common_created(), sortable: true, cellComponent: RelativeTimeCell },
				{ accessorKey: 'serviceCount', title: m.services(), sortable: true },
				{ id: 'label', accessorFn: () => '', title: m.common_labels(), hidden: true }
			] satisfies ColumnSpec<ProjectRow>[]
	);

	const mobileFields = [
		{ id: 'id', label: m.common_id(), defaultVisible: false },
		{ id: 'directory', label: m.common_working_directory(), defaultVisible: true },
		{ id: 'provider', label: m.projects_col_provider(), defaultVisible: true },
		{ id: 'status', label: m.common_status(), defaultVisible: true },
		{ id: 'tags', label: m.common_tags(), defaultVisible: true },
		{ id: 'updates', label: m.updates(), defaultVisible: true },
		{ id: 'ports', label: m.common_ports(), defaultVisible: true },
		{ id: 'serviceCount', label: m.services(), defaultVisible: true },
		{ id: 'createdAt', label: m.common_created(), defaultVisible: true }
	];

	const selectionDisabledReason = $derived.by(() => {
		if (hasDiscoveredSelection) return m.projects_external_limited_reason();
		if (hasConfigurationBlockedSelection) return m.env_file_unreadable_title();
		if (hasArchivedSelection) return m.projects_archived_badge();
		return undefined;
	});
	const redeployDisabledReason = $derived.by(() => {
		if (selectionDisabledReason) return selectionDisabledReason;
		if (hasRedeployDisabledSelection) return m.common_redeploy_disabled_arcane_self();
		return undefined;
	});
	const archiveDisabledReason = $derived.by(() => {
		if (hasDiscoveredSelection) return m.projects_external_limited_reason();
		if (hasRunningSelection) return m.projects_archive_requires_stopped();
		if (hasArchivedSelection) return m.projects_archived_badge();
		return undefined;
	});

	const bulkActions = $derived.by<BulkAction[]>(() => [
		{
			id: 'up',
			label: m.projects_bulk_up({ count: selectedIds?.length ?? 0 }),
			action: 'up',
			onclick: handleBulkUp,
			loading: isBulkLoading.up,
			disabled:
				!canDeployProject ||
				isAnyLoading ||
				hasDiscoveredSelection ||
				hasArchivedSelection ||
				hasConfigurationBlockedSelection,
			disabledReason: selectionDisabledReason,
			icon: PlayIcon
		},
		{
			id: 'down',
			label: m.projects_bulk_down({ count: selectedIds?.length ?? 0 }),
			action: 'down',
			onclick: handleBulkDown,
			loading: isBulkLoading.down,
			disabled:
				!canDownProject ||
				isAnyLoading ||
				hasDiscoveredSelection ||
				hasArchivedSelection ||
				hasConfigurationBlockedSelection,
			disabledReason: selectionDisabledReason,
			icon: StopIcon
		},
		{
			id: 'redeploy',
			label: m.projects_bulk_redeploy({ count: selectedIds?.length ?? 0 }),
			action: 'redeploy',
			onclick: handleBulkRedeploy,
			loading: isBulkLoading.redeploy,
			disabled:
				!canDeployProject ||
				isAnyLoading ||
				hasDiscoveredSelection ||
				hasRedeployDisabledSelection ||
				hasArchivedSelection ||
				hasConfigurationBlockedSelection,
			disabledReason: redeployDisabledReason,
			icon: RedeployIcon
		},
		{
			id: 'archive',
			label: m.projects_bulk_archive({ count: selectedIds?.length ?? 0 }),
			action: 'archive',
			onclick: handleBulkArchive,
			loading: isBulkLoading.archive,
			disabled:
				!canArchiveProject || isAnyLoading || hasDiscoveredSelection || hasArchivedSelection || hasRunningSelection,
			disabledReason: archiveDisabledReason
		},
		{
			id: 'destroy',
			label: m.destroy_count({ count: selectedIds?.length ?? 0 }),
			action: 'remove',
			onclick: handleBulkDestroy,
			loading: isBulkLoading.destroy,
			disabled: !canDeleteProject || isAnyLoading || hasDiscoveredSelection,
			disabledReason: hasDiscoveredSelection ? m.projects_external_limited_reason() : undefined,
			icon: TrashIcon
		}
	]);

	function getProjectIconVariant(status: string): 'emerald' | 'red' | 'amber' {
		if (status === 'running') return 'emerald';
		if (status === 'exited') return 'red';
		return 'amber';
	}

	function getRowArchivedTitle(item: ProjectRow, configurationBlocked: boolean): string | undefined {
		if (configurationBlocked) return m.env_file_unreadable_title();
		if (item.isArchived) return m.projects_archived_badge();
		return undefined;
	}
</script>

{#snippet NameCell({ item }: { item: ProjectRow })}
	<div class="flex items-center gap-2">
		<IconImage
			src={getThemedIconUrl(item, mode.current)}
			alt={item.name}
			fallback={FolderOpenIcon}
			class="size-6"
			containerClass="size-8"
		/>
		<a
			class="font-medium hover:underline"
			href={resolve(`/(app)/projects/[projectId]?env=${encodeURIComponent(item.environmentId)}`, {
				projectId: item.id
			})}
		>
			{item.name}
		</a>
		{#if item.isDiscovered}
			<Badge variant="gray" title={m.projects_external_tooltip()}>
				{m.projects_external_badge()}
			</Badge>
		{/if}
		{#if item.isArchived}
			<span class="rounded-xl bg-muted px-1.5 py-0.5 text-xs font-medium text-muted-foreground">
				{m.projects_archived_badge()}
			</span>
		{/if}
	</div>
{/snippet}

{#snippet TagsCell({ item }: { item: ProjectRow })}
	<ProjectTagEditor
		tags={item.tags ?? []}
		availableTags={tagCatalog}
		canEdit={hasPermission('projects:update', item.environmentId) && !item.isDiscovered}
		onToggle={(name, attached, color) => handleTagToggle(item, name, attached, color)}
	/>
{/snippet}

{#snippet DirectoryCell({ item }: { item: ProjectRow })}
	<span class="block max-w-88 truncate text-muted-foreground" title={item.path}>
		{#if showProjectsRoot && item.projectsRoot && item.relativePath}
			<span class="text-muted-foreground/60">{item.projectsRoot}/</span>{item.relativePath}
		{:else if showProjectsRoot && item.projectsRoot}
			{item.path}
		{:else}
			{item.relativePath || item.dirName || item.path}
		{/if}
	</span>
{/snippet}

{#snippet ProviderCell({ item }: { item: ProjectRow })}
	<div class="flex items-center gap-2">
		{#if item.isDiscovered}
			<ContainersIcon class="size-4 text-muted-foreground" />
			<span class="text-muted-foreground" title={m.projects_external_tooltip()}>
				{m.projects_external_badge()}
			</span>
		{:else if item.gitOpsManagedBy}
			<GitBranchIcon class="size-4" />
			<a
				class="font-medium hover:underline"
				href={resolve(`/(app)/gitops?env=${encodeURIComponent(item.environmentId)}`)}
			>
				{m.git()}
			</a>
		{:else}
			<ProjectsIcon class="size-4" />
			<span>{m.local()}</span>
		{/if}
	</div>
{/snippet}

{#snippet ProviderField(value: { icon: IconType; text: string })}
	{const Icon = $derived(value.icon)}
	<span class="inline-flex items-center gap-2">
		<Icon class="size-3" />
		<span>{value.text}</span>
	</span>
{/snippet}

{#snippet StatusCell({ item }: { item: ProjectRow })}
	{const statusTooltip = $derived(getStatusTooltip(item))}
	{#if actionStatus[rowKey(item)] === 'redeploying'}
		<Badge variant="primary" minWidth="20" beam>{m.common_action_redeploying()}</Badge>
	{:else if statusTooltip}
		<ArcaneTooltip.Root>
			<ArcaneTooltip.Trigger>
				<span class="inline-flex items-center gap-1.5">
					<Badge variant={getStatusVariant(item.status)} minWidth="20">{capitalizeFirstLetter(item.status)}</Badge>
					{#if item.configurationError}
						<AlertIcon class="size-4 text-warning" aria-hidden={false} aria-label={m.env_file_unreadable_title()} />
					{/if}
				</span>
			</ArcaneTooltip.Trigger>
			<ArcaneTooltip.Content>
				<p class="max-w-xs text-xs">{statusTooltip}</p>
			</ArcaneTooltip.Content>
		</ArcaneTooltip.Root>
	{:else}
		<Badge variant={getStatusVariant(item.status)} minWidth="20">{capitalizeFirstLetter(item.status)}</Badge>
	{/if}
{/snippet}

{#snippet UpdatesCell({ item }: { item: ProjectRow })}
	<ProjectUpdateItem
		updateInfo={item.updateInfo}
		environmentId={item.environmentId}
		onCheck={() => handleCheckProjectUpdates(item)}
		checking={!!checkingProjectIds[rowKey(item)]}
		disabled={!!item.isArchived || !!item.isDiscovered || !!item.configurationError?.blocksOperations}
		class="mr-2"
	/>
{/snippet}

{#snippet PortsCell({ item }: { item: ProjectRow })}
	<PortBadge ports={getPublishedPorts(item)} environmentId={item.environmentId} />
{/snippet}

{#snippet ProjectMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: ProjectRow;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={(item: ProjectRow) => ({
			component: FolderOpenIcon,
			variant: getProjectIconVariant(item.status),
			imageUrl: getThemedIconUrl(item, mode.current) ?? undefined,
			alt: item.name
		})}
		title={(item: ProjectRow) => item.name}
		subtitle={(item: ProjectRow) => ((mobileFieldVisibility['id'] ?? true) ? item.id : null)}
		badges={[
			(item: ProjectRow) =>
				(mobileFieldVisibility['status'] ?? true)
					? {
							variant: getStatusVariant(item.status),
							text: capitalizeFirstLetter(item.status),
							tooltip: getStatusTooltip(item)
						}
					: null,
			(item: ProjectRow) =>
				item.isDiscovered
					? {
							variant: 'gray' as const,
							text: m.projects_external_badge(),
							tooltip: m.projects_external_tooltip()
						}
					: null,
			(item: ProjectRow) =>
				item.isArchived
					? {
							variant: 'gray' as const,
							text: m.projects_archived_badge()
						}
					: null,
			(item: ProjectRow) =>
				(mobileFieldVisibility['updates'] ?? true)
					? {
							variant: getProjectUpdateVariant(item.updateInfo),
							text: getProjectUpdateText(item.updateInfo),
							tooltip: getProjectUpdateTooltip(item.updateInfo)
						}
					: null
		]}
		fields={[
			{
				label: m.common_tags(),
				type: 'component',
				getValue: (item: ProjectRow) => ({ item }),
				component: TagsCell,
				show: mobileFieldVisibility['tags'] ?? true
			},
			{
				label: m.common_working_directory(),
				getValue: (item: ProjectRow) =>
					showProjectsRoot && item.projectsRoot ? item.path : item.relativePath || item.dirName || item.path,
				icon: FolderOpenIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['directory'] ?? true
			},
			{
				label: m.projects_col_provider(),
				type: 'component',
				getValue: (item: ProjectRow) => ({
					icon: item.isDiscovered ? ContainersIcon : item.gitOpsManagedBy ? GitBranchIcon : ProjectsIcon,
					text: item.isDiscovered ? m.projects_external_badge() : item.gitOpsManagedBy ? m.git() : m.local()
				}),
				component: ProviderField,
				show: mobileFieldVisibility['provider'] ?? true
			},
			{
				label: m.common_ports(),
				type: 'component',
				getValue: (item: ProjectRow) => ({ item }),
				component: PortsCell,
				layout: 'stacked' as const,
				show: mobileFieldVisibility['ports'] ?? true
			},
			{
				label: m.services(),
				getValue: (item: ProjectRow) => {
					const serviceCount = item.serviceCount ? Number(item.serviceCount) : (item.services?.length ?? 0);
					return `${serviceCount} ${Number(serviceCount) === 1 ? 'service' : 'services'}`;
				},
				icon: LayersIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['serviceCount'] ?? true
			}
		]}
		footer={
			(mobileFieldVisibility['createdAt'] ?? true) && item.createdAt
				? {
						label: m.common_created(),
						getValue: (item: ProjectRow) => item.createdAt,
						icon: CalendarIcon
					}
				: undefined
		}
		rowActions={RowActions}
		href={() =>
			resolve(`/(app)/projects/[projectId]?env=${encodeURIComponent(item.environmentId)}`, { projectId: item.id })
		}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: ProjectRow })}
	{const status = $derived(actionStatus[rowKey(item)])}
	{const envId = $derived(item.environmentId)}
	{const configurationBlocked = $derived(!!item.configurationError?.blocksOperations)}
	{const lifecycleDisabled = $derived(item.isArchived || isBulkActionRunning || !!status || configurationBlocked)}
	{const archivedTitle = $derived(getRowArchivedTitle(item, configurationBlocked))}
	<RowActionsMenu resource={{ type: 'project', id: item.id, envId: item.environmentId }} name={item.name}>
		{#if item.isDiscovered}
			<DropdownMenu.Item
				href={resolve(`/(app)/projects/[projectId]?env=${encodeURIComponent(envId)}`, { projectId: item.id })}
				disabled={isBulkActionRunning || !!status}
			>
				<InspectIcon class="size-4" />
				{m.common_inspect()}
			</DropdownMenu.Item>

			<DropdownMenu.Separator />

			{#if item.status !== 'running'}
				<IfPermitted perm="projects:deploy" {envId}>
					<ActionMenuItem
						onclick={() => performProjectAction('startExternal', item.id, envId)}
						disabled={isBulkActionRunning || !!status}
						icon={PlayIcon}
						label={m.common_start()}
						loading={status === 'starting'}
					/>
				</IfPermitted>
			{/if}
			{#if item.status === 'running' || item.status === 'partially running'}
				<IfPermitted perm="projects:down" {envId}>
					<ActionMenuItem
						onclick={() => performProjectAction('stopExternal', item.id, envId)}
						disabled={isBulkActionRunning || !!status}
						icon={StopIcon}
						label={m.common_stop()}
						loading={status === 'stopping'}
					/>
				</IfPermitted>

				<IfPermitted perm="projects:restart" {envId}>
					<ActionMenuItem
						onclick={() => performProjectAction('restart', item.id, envId)}
						disabled={isBulkActionRunning || !!status}
						icon={RestartIcon}
						label={m.common_restart()}
						loading={status === 'restarting'}
					/>
				</IfPermitted>
			{/if}
		{:else}
			<DropdownMenu.Item
				href={resolve(`/(app)/projects/[projectId]?env=${encodeURIComponent(envId)}`, { projectId: item.id })}
				disabled={isBulkActionRunning || !!status}
			>
				<EditIcon class="size-4" />
				{m.common_edit()}
			</DropdownMenu.Item>

			{#if
				item.gitOpsManagedBy &&
				hasPermission('gitops:sync', envId) &&
				(item.gitOpsSyncMode !== 'bidirectional' || hasPermission('gitops:bidirectional', envId))
			}
				<ActionMenuItem
					onclick={() => handleSyncFromGit(item.id, item.gitOpsManagedBy!, envId)}
					disabled={isBulkActionRunning || !!status}
					icon={RefreshIcon}
					label={m.git_sync_from_git()}
					loading={status === 'syncing'}
				/>
			{/if}

			<DropdownMenu.Separator />

			{#if item.status !== 'running'}
				<IfPermitted perm="projects:deploy" {envId}>
					<ActionMenuItem
						onclick={() => performProjectAction('start', item.id, envId)}
						disabled={lifecycleDisabled}
						title={archivedTitle}
						icon={PlayIcon}
						label={m.common_up()}
						loading={status === 'starting'}
					/>
				</IfPermitted>
			{:else}
				<IfPermitted perm="projects:down" {envId}>
					<ActionMenuItem
						onclick={() => performProjectAction('stop', item.id, envId)}
						disabled={lifecycleDisabled}
						title={archivedTitle}
						icon={StopIcon}
						label={m.common_down()}
						loading={status === 'stopping'}
					/>
				</IfPermitted>

				<IfPermitted perm="projects:restart" {envId}>
					<ActionMenuItem
						onclick={() => performProjectAction('restart', item.id, envId)}
						disabled={lifecycleDisabled}
						title={archivedTitle}
						icon={RestartIcon}
						label={m.common_restart()}
						loading={status === 'restarting'}
					/>
				</IfPermitted>
			{/if}

			<IfPermitted perm="projects:deploy" {envId}>
				{#if item.redeployDisabled}
					<DropdownMenu.Item disabled title={m.common_redeploy_disabled_arcane_self()}>
						<RedeployIcon class="size-4 opacity-50" />
						{m.compose_pull_redeploy()}
					</DropdownMenu.Item>
				{:else}
					<ActionMenuItem
						onclick={() => performProjectAction('redeploy', item.id, envId)}
						disabled={lifecycleDisabled}
						title={archivedTitle}
						icon={RedeployIcon}
						label={m.compose_pull_redeploy()}
						loading={status === 'redeploying'}
					/>
				{/if}
			</IfPermitted>

			<DropdownMenu.Separator />

			<IfPermitted perm="projects:archive" {envId}>
				{#if item.isArchived}
					<ActionMenuItem
						onclick={() => performProjectAction('unarchive', item.id, envId)}
						disabled={isBulkActionRunning || !!status}
						icon={ContainersIcon}
						label={m.projects_unarchive()}
						loading={status === 'unarchiving'}
					/>
				{:else}
					<ActionMenuItem
						onclick={() => performProjectAction('archive', item.id, envId)}
						disabled={isProjectArchiveBlocked(item) || isBulkActionRunning || !!status}
						title={isProjectArchiveBlocked(item) ? m.projects_archive_requires_stopped() : undefined}
						icon={ContainersIcon}
						label={m.projects_archive()}
						loading={status === 'archiving'}
					/>
				{/if}
			</IfPermitted>

			{#if projectTransferTargets(envId).length > 0}
				<ActionMenuItem
					onclick={() => {
						transferProject = item;
						transferOpen = true;
					}}
					disabled={isBulkActionRunning || !!status}
					icon={FolderMoveIcon}
					label={m.copy_or_move()}
				/>
			{/if}

			<IfPermitted perm="projects:delete" {envId}>
				<ActionMenuItem
					destructive
					onclick={() => handleDestroyProject(item.id, item.name, envId)}
					disabled={isBulkActionRunning || !!status}
					icon={TrashIcon}
					label={m.compose_destroy()}
					loading={status === 'destroying'}
				/>
			</IfPermitted>
		{/if}
	</RowActionsMenu>
{/snippet}

{#snippet ArchivedToolbarAction()}
	<div
		class="flex min-h-9 w-full items-center gap-2 rounded-md border border-border/60 bg-muted/30 px-2.5 py-1.5 md:w-auto md:border-0 md:bg-transparent md:px-1 md:py-0"
	>
		<Switch
			id="projects-show-archived"
			checked={showArchived}
			onCheckedChange={(checked) => {
				void onToggleArchived?.(checked === true);
			}}
		/>
		<Label for="projects-show-archived" variant="muted" class="mb-0 min-w-0">
			{m.projects_show_archived()}
		</Label>
	</div>
{/snippet}

<ArcaneTable
	{emptyState}
	persistKey="arcane-project-table"
	items={projects}
	bind:requestOptions
	bind:selectedIds
	bind:mobileFieldVisibility
	{withoutFilters}
	{onRetry}
	{refreshError}
	{columns}
	{mobileFields}
	{bulkActions}
	customToolbarActions={ArchivedToolbarAction}
	rowActions={RowActions}
	mobileCard={ProjectMobileCardSnippet}
/>

<ProjectTransferDialog
	bind:open={transferOpen}
	project={transferProject}
	environmentId={transferProject?.environmentId ?? ''}
/>
