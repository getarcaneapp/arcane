<script lang="ts">
	import type { Snippet } from 'svelte';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import { backupRunColumns, backupRunMobileFields, backupManagementBadge } from '#lib/components/arcane-table/backup-columns.js';
	import BackupDestinationCell from '#lib/components/arcane-table/cells/backup-destination-cell.svelte';
	import BackupManagementCell from '#lib/components/arcane-table/cells/backup-management-cell.svelte';
	import BackupSizeCell from '#lib/components/arcane-table/cells/backup-size-cell.svelte';
	import BackupStatusCell from '#lib/components/arcane-table/cells/backup-status-cell.svelte';
	import BackupTriggerCell from '#lib/components/arcane-table/cells/backup-trigger-cell.svelte';
	import CreatedAtCell from '#lib/components/arcane-table/cells/created-at-cell.svelte';
	import RemoveMenuItem from '#lib/components/arcane-table/cells/remove-menu-item.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import {
		UniversalMobileCard,
		type BulkAction,
		type ColumnSpec,
		type MobileFieldVisibility
	} from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import {
		BackupIcon,
		RestartIcon,
		UploadIcon,
		ClockIcon,
		VolumesIcon,
		FileTextIcon,
		ProjectsIcon,
		CopyIcon,
		TrashIcon
	} from '#lib/icons/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { projectService } from '#lib/services/project-service.js';
	import { systemBackupService } from '#lib/services/system-backup-service.js';
	import { volumeBackupService } from '#lib/services/volume-backup-service.js';
	import { environmentStore, LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
	import type { SystemVolumeBackupHistoryEntry } from '#lib/types/backup.js';
	import type { Paginated } from '#lib/types/base.js';
	import { GLOBAL_SCOPE } from '#lib/types/role.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { hasPermission, isGlobalAdmin } from '#lib/utils/auth.js';
	import {
		backupManagementFilterOptions,
		backupStatusLabel,
		backupStatusVariant,
		backupTriggerLabel
	} from '#lib/utils/backups.js';
	import { bulkConfirmAndRun } from '#lib/utils/bulk-actions.js';
	import { rowKey, type EnvironmentPage, type EnvironmentRow } from '#lib/utils/environments.js';
	import { bytes, formatDateTimeShort } from '#lib/utils/formatting.js';

	type BackupRow = EnvironmentRow<SystemVolumeBackupHistoryEntry>;

	let {
		backups,
		localDockerDisabled,
		requestOptions = $bindable(),
		onRetry,
		onRestore,
		onRestoreFiles,
		onRestoreVolume,
		onUpload,
		onDelete,
		onOpenVolume,
		onOpenProject,
		onRestoreProjectAsNew,
		emptyState,
		loadingState,
		loading,
		refreshError
	}: {
		backups: EnvironmentPage<Paginated<SystemVolumeBackupHistoryEntry>>;
		localDockerDisabled: boolean;
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
		onRestore: (backup: BackupRow) => void;
		onRestoreFiles: (backup: BackupRow) => void;
		onRestoreVolume?: (backup: BackupRow) => void;
		onUpload: (backup: BackupRow) => void;
		onDelete: (backup: BackupRow) => void;
		onOpenVolume: (backup: BackupRow) => void;
		onOpenProject: (backup: BackupRow) => void;
		onRestoreProjectAsNew: (backup: BackupRow) => void;
		emptyState?: Snippet;
		loadingState?: Snippet;
		loading: boolean;
		refreshError: unknown;
	} = $props();

	let mobileFieldVisibility = $state<Record<string, boolean>>({});
	const canUploadBackups = $derived(hasPermission('system-backups:upload', GLOBAL_SCOPE));
	const canDeleteBackups = $derived(hasPermission('system-backups:delete', GLOBAL_SCOPE));
	const canRestoreBackups = $derived(isGlobalAdmin());
	const columns = $derived<ColumnSpec<BackupRow>[]>([
		...environmentColumns<BackupRow>(environmentStore.enabled),
		{ accessorKey: 'id', title: m.system_backups_id(), sortable: false, cell: IdCell },
		{ accessorKey: 'resourceName', title: m.backups_resource(), sortable: true, cell: ResourceCell },
		{
			accessorKey: 'type',
			title: m.common_type(),
			sortable: true,
			cell: TypeCell,
			filterOptions: backupManagementFilterOptions()
		},
		...backupRunColumns({ status: StatusCell, trigger: TriggerCell, destination: DestinationCell, size: SizeCell }),
		{ accessorKey: 'createdAt', title: m.common_created(), sortable: true, cellComponent: CreatedAtCell },
		{ accessorKey: 'error', title: m.common_error(), sortable: false, cell: ErrorCell }
	]);
	// A selection spans pages and each backup type deletes through its own endpoint, so the selection keeps its rows.
	let selectedRows = $state.raw(new Map<string, BackupRow>());
	const selectedIds = $derived([...selectedRows.keys()]);
	let deletingSelected = $state(false);
	const canDeleteSelected = $derived([...selectedRows.values()].every(canDeleteRow));

	function selectRows(ids: string[]) {
		const page = new Map(backups.data.map((row) => [rowKey(row), row]));
		selectedRows = new Map(
			ids.flatMap((id): [string, BackupRow][] => {
				const row = selectedRows.get(id) ?? page.get(id);
				return row ? [[id, row]] : [];
			})
		);
	}

	function canDeleteRow(row: BackupRow): boolean {
		if (row.resourceType === 'system') return canDeleteBackups;
		if (row.resourceType === 'project') return hasPermission('projects:backup', row.environmentId);
		return hasPermission('volumes:backup', row.environmentId);
	}

	function deleteRow(row: BackupRow): Promise<unknown> {
		if (row.resourceType === 'system') return systemBackupService.delete(row.environmentId, row.id, '');
		if (row.resourceType === 'project') return projectService.deleteBackup(row.resourceId ?? '', row.id, row.environmentId);
		return volumeBackupService.deleteBackup(row.id, row.environmentId);
	}

	function handleDeleteSelected(ids: string[]) {
		// Fixed for the whole run: the table stays editable while the deletes are sent.
		const rows = selectedRows;
		bulkConfirmAndRun({
			ids,
			title: m.remove_selected_backups_title({ count: ids.length }),
			message: m.remove_selected_backups_message(),
			confirmLabel: m.common_remove(),
			destructive: true,
			runInEnvironment: (id, environmentId) =>
				deleteRow(rows.get(rowKey({ id, environmentId, environmentTagged: true })) as BackupRow),
			messages: {
				success: (count) => m.common_bulk_remove_success({ count, resource: m.backups() }),
				partial: (success, total, failed) => m.common_bulk_remove_partial({ success, total, failed, resource: m.backups() }),
				failure: () => m.common_bulk_remove_failed({ count: ids.length, resource: m.backups() })
			},
			// System deletes share one run lease, so concurrent ones would reject each other.
			sequential: true,
			setLoading: (loading) => (deletingSelected = loading),
			onComplete: onRetry,
			clearSelection: () => (selectedRows = new Map())
		});
	}

	const bulkActions = $derived.by<BulkAction[]>(() => [
		{
			id: 'remove',
			label: m.common_remove_selected_count({ count: selectedIds.length }),
			action: 'remove',
			onclick: handleDeleteSelected,
			loading: deletingSelected,
			disabled: !canDeleteSelected || deletingSelected || selectedIds.length === 0,
			disabledReason: canDeleteSelected ? undefined : m.remove_selected_backups_not_permitted(),
			icon: TrashIcon
		}
	]);

	const mobileFields = [
		{ id: 'resourceName', label: m.backups_resource(), defaultVisible: true },
		{ id: 'type', label: m.common_type(), defaultVisible: true },
		...backupRunMobileFields()
	];
</script>

{#snippet IdCell({ item }: { item: BackupRow })}<code class="text-xs">{item.id.slice(0, 18)}…</code>{/snippet}
{#snippet ResourceCell({ item }: { item: BackupRow })}<span class="font-medium">{item.resourceName}</span>{/snippet}
{#snippet TypeCell({ item }: { item: BackupRow })}
	<BackupManagementCell type={item.type} />
{/snippet}
{#snippet StatusCell({ item }: { item: BackupRow })}<BackupStatusCell status={item.status} />{/snippet}
{#snippet TriggerCell({ item }: { item: BackupRow })}<BackupTriggerCell trigger={item.trigger} />{/snippet}
{#snippet DestinationCell({ item }: { item: BackupRow })}<BackupDestinationCell {item} />{/snippet}
{#snippet SizeCell({ item }: { item: BackupRow })}<BackupSizeCell size={item.size} />{/snippet}
{#snippet ErrorCell({ item }: { item: BackupRow })}<span class="max-w-72 truncate text-destructive">
		{item.error || '-'}
	</span>{/snippet}

{#snippet RowActions({ item }: { item: BackupRow })}
	<!-- Every action on a manager row runs through the manager's own Docker. -->
	{@const unavailable = localDockerDisabled && item.environmentId === LOCAL_DOCKER_ENVIRONMENT_ID}
	<RowActionsMenu name={item.resourceName}>
		{#if item.resourceType === 'system'}
			{#if canRestoreBackups}
				{#if item.environmentId === LOCAL_DOCKER_ENVIRONMENT_ID}
					<DropdownMenu.Item onclick={() => onRestore(item)} disabled={unavailable || item.status !== 'succeeded'}>
						<RestartIcon class="size-4" />{m.volumes_backups_restore()}
					</DropdownMenu.Item>
				{/if}
				<DropdownMenu.Item onclick={() => onRestoreFiles(item)} disabled={unavailable || item.status !== 'succeeded'}>
					<FileTextIcon class="size-4" />{m.volume_restore_files()}
				</DropdownMenu.Item>
			{/if}
			{#if canUploadBackups && item.localSnapshotId && !item.remoteSnapshotId}
				<DropdownMenu.Item onclick={() => onUpload(item)} disabled={unavailable}>
					<UploadIcon class="size-4" />{m.backups_upload_s3()}
				</DropdownMenu.Item>
			{/if}
			{#if canDeleteBackups}
				<RemoveMenuItem onclick={() => onDelete(item)} disabled={unavailable} label={m.common_delete()} />
			{/if}
		{:else if item.resourceType === 'project' && item.resourceMissing}
			{@const canRestoreAsNew = hasPermission('projects:create', item.environmentId)}
			<!-- A deleted project's page is gone, so its retained backups are restored or deleted from here. -->
			{#if canRestoreAsNew}
				<DropdownMenu.Item onclick={() => onRestoreProjectAsNew(item)} disabled={unavailable || item.status !== 'succeeded'}>
					<CopyIcon class="size-4" />{m.restore_as_new_project()}
				</DropdownMenu.Item>
			{/if}
			{#if hasPermission('projects:backup', item.environmentId)}
				<RemoveMenuItem
					onclick={() => onDelete(item)}
					disabled={unavailable || item.status === 'running'}
					withSeparator={canRestoreAsNew}
					label={m.common_delete()}
				/>
			{/if}
		{:else if item.resourceType === 'project'}
			<DropdownMenu.Item onclick={() => onOpenProject(item)}>
				<ProjectsIcon class="size-4" />{m.open_project_backups()}
			</DropdownMenu.Item>
		{:else}
			{#if onRestoreVolume && hasPermission('volumes:backup', item.environmentId)}
				<DropdownMenu.Item onclick={() => onRestoreVolume(item)} disabled={unavailable || item.status !== 'succeeded'}>
					<RestartIcon class="size-4" />{m.volumes_backups_restore()}
				</DropdownMenu.Item>
			{/if}
			<DropdownMenu.Item onclick={() => onOpenVolume(item)} disabled={unavailable}>
				<VolumesIcon class="size-4" />{m.backups_open_volume()}
			</DropdownMenu.Item>
		{/if}
	</RowActionsMenu>
{/snippet}

{#snippet MobileCard({ item, mobileFieldVisibility }: { item: BackupRow; mobileFieldVisibility: MobileFieldVisibility })}
	<UniversalMobileCard
		{item}
		icon={{ component: BackupIcon, variant: 'blue' }}
		title={(item) => item.resourceName}
		badges={[
			(item) => ({
				variant: backupStatusVariant(item.status),
				text: backupStatusLabel(item.status)
			}),
			backupManagementBadge
		]}
		fields={[
			{
				label: m.volume_backup_trigger(),
				getValue: (item) => backupTriggerLabel(item.trigger),
				icon: BackupIcon,
				iconVariant: 'gray',
				show: mobileFieldVisibility['trigger'] ?? true
			},
			{
				label: m.common_size(),
				getValue: (item) => bytes(item.size),
				icon: BackupIcon,
				iconVariant: 'gray',
				show: mobileFieldVisibility['size'] ?? true
			}
		]}
		footer={{ label: m.common_created(), getValue: (item) => formatDateTimeShort(item.createdAt), icon: ClockIcon }}
		rowActions={RowActions}
	/>
{/snippet}

<ArcaneTable
	{emptyState}
	{loadingState}
	{loading}
	{refreshError}
	persistKey="arcane-system-backups-table"
	items={backups}
	bind:requestOptions
	bind:mobileFieldVisibility
	bind:selectedIds={() => selectedIds, selectRows}
	{bulkActions}
	{onRetry}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={MobileCard}
/>
