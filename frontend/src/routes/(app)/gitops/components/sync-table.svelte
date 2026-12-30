<script lang="ts">
	import { resolve } from '$app/paths';
	import type { GitOpsSync, PaginatedWithCountsGitOpsSyncGitOpsSyncCounts } from '@getarcaneapp/types';
	import { Badge } from '@getarcaneapp/ui/badge';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import { cn } from '@getarcaneapp/ui/utils';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import RelativeTimeCell from '#lib/components/arcane-table/cells/relative-time-cell.svelte';
	import RemoveMenuItem from '#lib/components/arcane-table/cells/remove-menu-item.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import type { ColumnSpec, BulkAction } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import BackupHistoryDialog from '#lib/components/gitops/backup-history-dialog.svelte';
	import BackupResolveDialog from '#lib/components/gitops/backup-resolve-dialog.svelte';
	import BackupStateBadge from '#lib/components/gitops/backup-state-badge.svelte';
	import DriftBadge from '#lib/components/gitops/drift-badge.svelte';
	import { LifecycleIndicator } from '#lib/components/lifecycle-indicator/index.js';
	import { EmptyState } from '#lib/components/states/index.js';
	import {
		EditIcon,
		PlayIcon,
		TrashIcon as Trash2Icon,
		RefreshIcon as RefreshCwIcon,
		GitBranchIcon,
		ProjectsIcon as FolderIcon,
		HashIcon,
		UploadIcon,
		DownloadIcon,
		ClockIcon,
		SettingsIcon,
		AlertIcon,
		LayersIcon
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { gitOpsSyncService } from '#lib/services/gitops-sync-service.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import type { FilterMap, SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { bulkConfirmAndRun, bulkRemoveOptions, confirmAndRun } from '#lib/utils/bulk-actions.js';
	import { rowKey, type EnvironmentPage, type EnvironmentRow } from '#lib/utils/environments.js';
	import { toGitRouteUrl } from '#lib/utils/navigation.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	type FieldVisibility = Record<string, boolean>;
	type SyncRow = EnvironmentRow<GitOpsSync>;
	type SyncPage = EnvironmentPage<PaginatedWithCountsGitOpsSyncGitOpsSyncCounts>;

	let {
		syncs,
		selectedIds = $bindable(),
		requestOptions = $bindable(),
		onRetry,
		onEditSync
	}: {
		syncs: SyncPage;
		selectedIds: string[];
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
		onEditSync: (sync: GitOpsSync) => void;
	} = $props();

	const canDelete = (sync: SyncRow) => hasPermission('gitops:delete', sync.environmentId);
	const canPush = (sync: SyncRow) =>
		hasPermission(sync.mode === 'bidirectional' ? 'gitops:bidirectional' : 'gitops:backup', sync.environmentId);
	const canRunPush = (sync: SyncRow) => canPush(sync) && hasPermission('gitops:sync', sync.environmentId);
	const canEditPush = (sync: SyncRow) => canPush(sync) && hasPermission('gitops:update', sync.environmentId);
	const canResolve = (sync: SyncRow) => (sync.mode === 'bidirectional' ? canRunPush(sync) : canPush(sync));

	const isLoading = $state({
		removing: false,
		syncing: false
	});
	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});
	let backupHistoryOpen = $state(false);
	let backupResolveOpen = $state(false);
	let backupDialogSync = $state.raw<SyncRow | null>(null);

	const modeOptions = [
		{ value: '', label: m.common_all() },
		{ value: 'deploy', label: m.pull() },
		{ value: 'discover', label: m.git_sync_discover() },
		{ value: 'backup', label: m.push() },
		{ value: 'bidirectional', label: m.pull_and_push() }
	];

	const activeMode = $derived(String(requestOptions?.filters?.['mode'] ?? ''));

	const queryClient = useQueryClient();

	async function invalidateSyncs() {
		await queryClient.invalidateQueries({ queryKey: queryKeys.gitOpsSyncs.listPrefix(environmentStore.shownKey) });
	}

	function selectMode(mode: string) {
		const filters: FilterMap = { ...requestOptions?.filters };
		if (mode) filters['mode'] = mode;
		else delete filters['mode'];

		requestOptions = {
			...requestOptions,
			filters: Object.keys(filters).length > 0 ? filters : undefined,
			pagination: { page: 1, limit: requestOptions?.pagination?.limit ?? 20 }
		};
	}

	function isBackup(sync: GitOpsSync): boolean {
		return sync.mode === 'backup';
	}

	function isDiscover(sync: GitOpsSync): boolean {
		return sync.mode === 'discover';
	}

	function pushesToGit(sync: GitOpsSync): boolean {
		return sync.mode === 'backup' || sync.mode === 'bidirectional';
	}

	function directionLabel(sync: GitOpsSync): string {
		switch (sync.mode) {
			case 'backup':
				return m.push();
			case 'bidirectional':
				return m.pull_and_push();
			case 'discover':
				return m.git_sync_discover();
			default:
				return m.pull();
		}
	}

	function directionIcon(sync: GitOpsSync) {
		switch (sync.mode) {
			case 'backup':
				return UploadIcon;
			case 'bidirectional':
				return RefreshCwIcon;
			case 'discover':
				return LayersIcon;
			default:
				return DownloadIcon;
		}
	}

	function successMessage(sync: GitOpsSync, message: string): string {
		switch (sync.mode) {
			case 'backup':
				return m.backup_completed();
			case 'bidirectional':
			case 'discover':
				return message || m.git_sync_success();
			default:
				return m.git_sync_success();
		}
	}

	function openBackupHistory(sync: SyncRow) {
		backupDialogSync = sync;
		backupHistoryOpen = true;
	}

	function openBackupResolve(sync: SyncRow) {
		backupDialogSync = sync;
		backupResolveOpen = true;
	}

	async function handleDeleteSelected(ids: string[]) {
		bulkConfirmAndRun({
			...bulkRemoveOptions(ids, m.resource_sync()),
			runInEnvironment: (id, environmentId) => gitOpsSyncService.deleteSync(environmentId, id),
			setLoading: (loading) => (isLoading.removing = loading),
			onItemFailure: (key) => {
				const sync = syncs.data.find((item) => rowKey(item) === key);
				toast.error(m.common_delete_failed({ resource: sync?.name ?? m.common_unknown() }));
			},
			onComplete: async (result) => {
				if (result.success > 0) await invalidateSyncs();
			},
			clearSelection: () => (selectedIds = [])
		});
	}

	async function handleDeleteOne(sync: SyncRow) {
		const safeName = sync.name ?? m.common_unknown();
		let checkboxes;
		if (!isDiscover(sync) && sync.targetType === 'swarm_stack') {
			checkboxes = [{ id: 'removeStack', label: m.also_remove_deployed_swarm_stack(), initialState: false }];
		}
		confirmAndRun({
			title: m.git_sync_remove_confirm(),
			message: isDiscover(sync)
				? m.git_sync_discover_remove_message({ resource: safeName })
				: m.common_remove_confirm({ resource: safeName }),
			confirmLabel: m.common_remove(),
			destructive: true,
			checkboxes,
			setLoading: (loading) => (isLoading.removing = loading),
			run: (checkboxStates) =>
				gitOpsSyncService.deleteSync(sync.environmentId, sync.id, checkboxStates['removeStack'] === true),
			failureMessage: m.common_delete_failed({ resource: safeName }),
			onSuccess: async () => {
				toast.success(m.common_delete_success({ resource: `${m.resource_sync()} "${safeName}"` }));
				await invalidateSyncs();
			}
		});
	}

	async function handleDisconnectBackup(sync: SyncRow) {
		const name = sync.projectName || sync.name;
		const bidirectional = sync.mode === 'bidirectional';
		confirmAndRun({
			title: bidirectional ? m.disconnect_git_sync_title({ name }) : m.disconnect_backup_title({ name }),
			message: bidirectional ? m.disconnect_git_sync_message() : m.disconnect_backup_message(),
			confirmLabel: m.common_disconnect(),
			destructive: true,
			button: 'confirm',
			setLoading: (loading) => (isLoading.removing = loading),
			run: () => gitOpsSyncService.deleteSync(sync.environmentId, sync.id),
			failureMessage: bidirectional ? m.disconnect_git_sync_failed() : m.disconnect_backup_failed(),
			onSuccess: async () => {
				toast.success(bidirectional ? m.disconnect_git_sync_success() : m.disconnect_backup_success());
				await invalidateSyncs();
			}
		});
	}

	async function handlePerformSync(sync: SyncRow) {
		isLoading.syncing = true;
		const result = await tryCatch(gitOpsSyncService.performSync(sync.environmentId, sync.id));
		await handleApiResultWithCallbacks({
			result,
			message: isBackup(sync) ? m.backup_failed() : m.git_sync_failed(),
			setLoadingState: () => {},
			onSuccess: async (data) => {
				toast.success(successMessage(sync, data.message));
				await invalidateSyncs();
			}
		});
		isLoading.syncing = false;
	}

	const columns = $derived([
		{ accessorKey: 'id', title: m.common_id(), hidden: true },
		{
			accessorKey: 'name',
			title: m.git_sync_name(),
			sortable: true,
			cell: NameCell
		},
		...environmentColumns<SyncRow>(),
		{
			accessorKey: 'mode',
			title: m.direction(),
			sortable: true,
			cell: DirectionCell
		},
		{
			accessorKey: 'branch',
			title: m.git_sync_branch(),
			sortable: true,
			cell: BranchCell
		},
		{
			accessorKey: 'composePath',
			title: m.repository_path(),
			sortable: true,
			cell: PathCell
		},
		{
			accessorKey: 'autoSync',
			title: m.git_sync_auto_sync(),
			sortable: true,
			cell: AutoSyncCell
		},
		{
			accessorKey: 'lastSyncStatus',
			title: m.git_sync_status(),
			sortable: true,
			cell: StatusCell
		},
		{
			accessorKey: 'drift',
			title: m.drift(),
			cell: DriftCell
		},
		{
			accessorKey: 'lastSyncCommit',
			title: m.commit(),
			sortable: true,
			cell: CommitCell
		},
		{
			accessorKey: 'lastSyncAt',
			title: m.git_sync_last_sync(),
			sortable: true,
			cell: LastSyncCell
		}
	] satisfies ColumnSpec<SyncRow>[]);

	const mobileFields = [
		{ id: 'id', label: m.common_id(), defaultVisible: false },
		{ id: 'name', label: m.git_sync_name(), defaultVisible: true },
		{ id: 'mode', label: m.direction(), defaultVisible: true },
		{ id: 'branch', label: m.git_sync_branch(), defaultVisible: true },
		{ id: 'composePath', label: m.repository_path(), defaultVisible: true },
		{ id: 'autoSync', label: m.git_sync_auto_sync(), defaultVisible: true },
		{ id: 'lastSyncStatus', label: m.git_sync_status(), defaultVisible: true },
		{ id: 'drift', label: m.drift(), defaultVisible: true },
		{ id: 'backupState', label: m.backup_state(), defaultVisible: true },
		{ id: 'lastSyncCommit', label: m.commit(), defaultVisible: false },
		{ id: 'lastSyncAt', label: m.git_sync_last_sync(), defaultVisible: true }
	];

	const bulkActions = $derived.by<BulkAction[]>(() => [
		{
			id: 'remove',
			label: m.common_remove_selected_count({ count: selectedIds?.length ?? 0 }),
			action: 'remove',
			onclick: handleDeleteSelected,
			loading: isLoading.removing,
			disabled: isLoading.removing,
			icon: Trash2Icon
		}
	]);
</script>

{#snippet NameCell({ item }: { item: SyncRow })}
	<span class="inline-flex items-center gap-1.5">
		{#if item.projectId}
			<a
				class="font-medium hover:underline"
				href={resolve(`/(app)/projects/[projectId]?from=gitops&env=${encodeURIComponent(item.environmentId)}`, {
					projectId: item.projectId
				})}
			>
				{item.name}
			</a>
		{:else}
			<span class="font-medium">{item.name}</span>
		{/if}
		{#if item.parentSyncId}
			<Badge variant="outline" size="xs">{m.discovered()}</Badge>
		{/if}
		<LifecycleIndicator scriptPath={item.preDeployScriptPath} />
	</span>
{/snippet}

{#snippet DirectionCell({ item }: { item: SyncRow })}
	{const DirectionIcon = $derived(directionIcon(item))}
	<span class="inline-flex items-center gap-1.5 text-sm">
		<DirectionIcon class="size-3.5 text-muted-foreground" />
		{directionLabel(item)}
	</span>
{/snippet}

{#snippet BranchCell({ item }: { item: SyncRow })}
	<div class="flex items-center gap-1.5">
		<GitBranchIcon class="size-3.5 text-muted-foreground" />
		<code class="rounded-xl bg-muted px-2 py-0.5 text-xs text-muted-foreground">{item.branch}</code>
	</div>
{/snippet}

{#snippet PathCell({ item }: { item: SyncRow })}
	{const path = $derived(
		isBackup(item) ? (item.backupDirectory ?? '') : isDiscover(item) ? item.discoverPath || '/' : item.composePath
	)}
	{const route = $derived(isBackup(item) || isDiscover(item) ? 'tree' : 'blob')}
	{const routePath = $derived(isDiscover(item) ? (item.discoverPath ?? '') : path)}
	{const fileUrl = $derived(
		item.repository?.url && (routePath || isDiscover(item))
			? toGitRouteUrl(item.repository.url, route, item.branch, routePath, item.repository.provider)
			: null
	)}
	<div class="flex min-w-0 items-center gap-1.5">
		<FolderIcon class="size-3.5 shrink-0 text-muted-foreground" />
		{#if !path}
			<span class="text-sm text-muted-foreground">—</span>
		{:else if fileUrl}
			<a
				href={fileUrl}
				target="_blank"
				rel="external noopener noreferrer"
				class="min-w-0 truncate rounded-xl bg-muted px-2 py-0.5 font-mono text-xs text-muted-foreground transition-colors hover:text-primary"
			>
				{path}
			</a>
		{:else}
			<code class="min-w-0 truncate rounded-xl bg-muted px-2 py-0.5 text-xs text-muted-foreground">{path}</code>
		{/if}
	</div>
{/snippet}

{#snippet AutoSyncCell({ item }: { item: SyncRow })}
	<Badge variant={item.autoSync ? 'blue' : 'gray'} minWidth="20">
		{item.autoSync ? m.common_enabled() : m.common_disabled()}
	</Badge>
{/snippet}

{#snippet StatusCell({ item }: { item: SyncRow })}
	{#if pushesToGit(item)}
		<BackupStateBadge sync={item} />
	{:else if item.lastSyncStatus === 'success'}
		<Badge variant="green" minWidth="20">{m.common_success()}</Badge>
	{:else if item.lastSyncStatus === 'failed'}
		<Badge variant="red" minWidth="20">{m.common_failed()}</Badge>
	{:else if item.lastSyncStatus === 'pending'}
		<Badge variant="amber" minWidth="20">{m.common_pending()}</Badge>
	{:else}
		<span class="text-sm text-muted-foreground">—</span>
	{/if}
{/snippet}

{#snippet DriftField(item: SyncRow)}
	{const allowed = $derived(
		hasPermission('gitops:sync', item.environmentId) && (!pushesToGit(item) || canRunPush(item))
	)}
	<DriftBadge
		sync={item}
		onRefresh={invalidateSyncs}
		onSync={allowed && !isLoading.syncing ? () => handlePerformSync(item) : undefined}
	/>
{/snippet}

{#snippet DriftCell({ item }: { item: SyncRow })}
	{#if isBackup(item) || isDiscover(item)}—{:else}{@render DriftField(item)}{/if}
{/snippet}

{#snippet CommitCell({ item }: { item: SyncRow })}
	{#if item.lastSyncCommit}
		{const commitUrl = $derived(
			item.repository?.url
				? toGitRouteUrl(item.repository.url, 'commit', item.lastSyncCommit, '', item.repository.provider)
				: null
		)}
		<div class="flex min-w-0 items-center gap-1.5">
			<HashIcon class="size-3.5 shrink-0 text-muted-foreground" />
			{#if commitUrl}
				<a
					href={commitUrl}
					target="_blank"
					rel="external"
					class="min-w-0 truncate rounded-xl bg-muted px-2 py-0.5 font-mono text-xs text-muted-foreground transition-colors hover:text-primary"
				>
					{item.lastSyncCommit}
				</a>
			{:else}
				<code class="min-w-0 truncate rounded-xl bg-muted px-2 py-0.5 font-mono text-xs text-muted-foreground">
					{item.lastSyncCommit}
				</code>
			{/if}
		</div>
	{:else}
		<span class="text-sm text-muted-foreground">—</span>
	{/if}
{/snippet}

{#snippet LastSyncCell({ item }: { item: SyncRow })}
	{const timestamp = $derived(isBackup(item) ? item.lastBackupAt : item.lastSyncAt)}
	{#if timestamp}
		<RelativeTimeCell value={timestamp} />
	{:else}
		<span class="text-sm text-muted-foreground">{m.common_never()}</span>
	{/if}
{/snippet}

{#snippet ModeFilter()}
	<div
		class="inline-flex items-center gap-0.5 rounded-lg border border-border/60 bg-muted/40 p-0.5"
		role="group"
		aria-label={m.direction()}
	>
		{#each modeOptions as option (option.value)}
			<button
				type="button"
				aria-pressed={activeMode === option.value}
				class={cn(
					'inline-flex h-7 items-center justify-center rounded-md px-2.5 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none',
					activeMode === option.value && 'bg-primary/15 text-primary ring-1 ring-primary/30'
				)}
				onclick={() => selectMode(option.value)}
			>
				{option.label}
			</button>
		{/each}
	</div>
{/snippet}

{#snippet BackupStateField(value: SyncRow)}
	<BackupStateBadge sync={value} />
{/snippet}

{#snippet SyncMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: SyncRow;
	mobileFieldVisibility: FieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={{ component: RefreshCwIcon, variant: 'purple' as const }}
		title={(item) => item.name}
		subtitle={(item) => ((mobileFieldVisibility['id'] ?? false) ? item.id : item.branch)}
		badges={[{ variant: 'purple' as const, text: m.resource_sync_cap() }]}
		fields={[
			{
				label: m.direction(),
				getValue: (item: SyncRow) => directionLabel(item),
				icon: directionIcon(item),
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['mode'] ?? true
			},
			{
				label: m.git_sync_branch(),
				getValue: (item: SyncRow) => item.branch,
				icon: GitBranchIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['branch'] ?? true
			},
			{
				label: m.repository_path(),
				getValue: (item: SyncRow) =>
					isBackup(item)
						? (item.backupDirectory ?? '—')
						: isDiscover(item)
							? item.discoverPath || '/'
							: item.composePath,
				icon: FolderIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['composePath'] ?? true
			},
			{
				label: m.drift(),
				getValue: (item: SyncRow) => item,
				type: 'component' as const,
				component: DriftField,
				icon: AlertIcon,
				iconVariant: 'gray' as const,
				show: !isBackup(item) && !isDiscover(item) && (mobileFieldVisibility['drift'] ?? true)
			},
			{
				label: item.mode === 'bidirectional' ? m.git_sync_status() : m.backup_state(),
				getValue: (item: SyncRow) => item,
				type: 'component' as const,
				component: BackupStateField,
				icon: UploadIcon,
				iconVariant: 'gray' as const,
				show: pushesToGit(item) && (mobileFieldVisibility['backupState'] ?? true)
			}
		]}
		rowActions={RowActions}
	/>
{/snippet}

{#snippet BackupHistoryItems(item: SyncRow, canResolveItem: boolean)}
	<DropdownMenu.Item onclick={() => openBackupHistory(item)} disabled={!canPush(item)}>
		<ClockIcon class="size-4" />
		{m.history()}
	</DropdownMenu.Item>

	{#if item.backupState === 'needs_attention' && canResolveItem}
		<DropdownMenu.Item onclick={() => openBackupResolve(item)}>
			<AlertIcon class="size-4" />
			{m.resolve()}
		</DropdownMenu.Item>
	{/if}
{/snippet}

{#snippet RowActions({ item }: { item: SyncRow })}
	<RowActionsMenu name={item.name}>
		{#if isBackup(item)}
			<DropdownMenu.Item onclick={() => handlePerformSync(item)} disabled={isLoading.syncing || !canRunPush(item)}>
				<UploadIcon class="size-4" />
				{m.back_up_now()}
			</DropdownMenu.Item>

			{@render BackupHistoryItems(item, canPush(item))}

			<DropdownMenu.Item onclick={() => onEditSync(item)} disabled={!canEditPush(item)}>
				<SettingsIcon class="size-4" />
				{m.settings()}
			</DropdownMenu.Item>

			{#if canDelete(item) && canPush(item)}
				<RemoveMenuItem
					onclick={() => handleDisconnectBackup(item)}
					disabled={isLoading.removing}
					label={m.common_disconnect()}
				/>
			{/if}
		{:else}
			<DropdownMenu.Item
				onclick={() => handlePerformSync(item)}
				disabled={isLoading.syncing || (pushesToGit(item) && !canRunPush(item))}
			>
				{#if pushesToGit(item)}
					<RefreshCwIcon class="size-4" />
					{m.git_sync_perform()}
				{:else if isDiscover(item)}
					<LayersIcon class="size-4" />
					{m.git_sync_discover_now()}
				{:else}
					<PlayIcon class="size-4" />
					{m.pull_from_git()}
				{/if}
			</DropdownMenu.Item>

			{#if pushesToGit(item)}
				{@render BackupHistoryItems(item, canResolve(item))}
			{/if}

			<DropdownMenu.Item onclick={() => onEditSync(item)} disabled={pushesToGit(item) && !canEditPush(item)}>
				<EditIcon class="size-4" />
				{m.common_edit()}
			</DropdownMenu.Item>

			{#if canDelete(item) && !pushesToGit(item)}
				<RemoveMenuItem onclick={() => handleDeleteOne(item)} disabled={isLoading.removing} />
			{:else if canDelete(item) && canPush(item)}
				<RemoveMenuItem
					onclick={() => handleDisconnectBackup(item)}
					disabled={isLoading.removing}
					label={m.common_disconnect()}
				/>
			{/if}
		{/if}
	</RowActionsMenu>
{/snippet}

<ArcaneTable
	persistKey="arcane-gitops-syncs-table"
	items={syncs}
	bind:requestOptions
	bind:selectedIds
	bind:mobileFieldVisibility
	{bulkActions}
	{onRetry}
	{columns}
	{mobileFields}
	customToolbarActions={ModeFilter}
	rowActions={RowActions}
	mobileCard={SyncMobileCardSnippet}
>
	{#snippet emptyState()}
		<EmptyState icon={GitBranchIcon} title={m.no_git_syncs_yet()} description={m.git_sync_keeps_project_updated()} />
	{/snippet}
</ArcaneTable>

{#if backupDialogSync}
	<BackupHistoryDialog
		bind:open={backupHistoryOpen}
		environmentId={backupDialogSync.environmentId}
		sync={backupDialogSync}
	/>

	<BackupResolveDialog
		bind:open={backupResolveOpen}
		environmentId={backupDialogSync.environmentId}
		sync={backupDialogSync}
	/>
{/if}
