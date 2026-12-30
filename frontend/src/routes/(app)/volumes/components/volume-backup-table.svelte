<script lang="ts">
	import type {
		BackupRestoreSelection,
		CreateVolumeBackupRequest,
		PaginatedWithWarningsVolumeBackup,
		RemoteDestination,
		VolumeBackupEntry,
		VolumeBackupPolicy
	} from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as ButtonGroup from '@getarcaneapp/ui/button-group';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { onDestroy } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import {
		backupRunCardFields,
		backupRunColumns,
		backupRunMobileFields
	} from '#lib/components/arcane-table/backup-columns.js';
	import BackupDestinationCell from '#lib/components/arcane-table/cells/backup-destination-cell.svelte';
	import BackupSizeCell from '#lib/components/arcane-table/cells/backup-size-cell.svelte';
	import BackupStatusCell from '#lib/components/arcane-table/cells/backup-status-cell.svelte';
	import BackupTriggerCell from '#lib/components/arcane-table/cells/backup-trigger-cell.svelte';
	import RelativeTimeCell from '#lib/components/arcane-table/cells/relative-time-cell.svelte';
	import {
		UniversalMobileCard,
		type BulkAction,
		type ColumnSpec,
		type MobileFieldVisibility
	} from '#lib/components/arcane-table/index.js';
	import BackupDestinationsAlert from '#lib/components/backup-destinations-alert.svelte';
	import BackupFilePicker from '#lib/components/backup-file-picker.svelte';
	import BackupPolicyCard from '#lib/components/backup-policy-card.svelte';
	import BackupPolicyDialog from '#lib/components/backup-policy-dialog.svelte';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import RowActionsMenu from '#lib/components/file-browser/row-actions-menu.svelte';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import IfPermitted from '#lib/components/if-permitted.svelte';
	import { EmptyState, LoadingState } from '#lib/components/states/index.js';
	import { useBackupActivity } from '#lib/hooks/use-backup-activity.svelte.js';
	import {
		TrashIcon,
		AddIcon,
		BackupIcon,
		ClockIcon,
		VolumesIcon,
		InfoIcon,
		DownloadIcon,
		RestartIcon,
		FileTextIcon,
		AlertIcon,
		UploadIcon,
		ArrowDownIcon
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { remoteDestinationAllQuery } from '#lib/query/backups.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { volumeBackupListQuery, volumeBackupPoliciesQuery } from '#lib/query/volumes.js';
	import { volumeBackupService } from '#lib/services/volume-backup-service.js';
	import { volumeService } from '#lib/services/volume-service.js';
	import type { BackupFileProvider } from '#lib/types/ui/backup.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { GLOBAL_SCOPE } from '#lib/types/ui/role.js';
	import { activityToastOptions, extractActivityId } from '#lib/utils/activity-toast.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { remoteDestinationOptions as buildRemoteDestinationOptions } from '#lib/utils/backups.js';
	import { bulkConfirmAndRun } from '#lib/utils/bulk-actions.js';
	import { formatDateTime } from '#lib/utils/formatting.js';
	import { createForm } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		volumeName,
		environmentId,
		hasWorkspaceChanges = false,
		onWorkspaceRestored
	}: {
		volumeName: string;
		environmentId: string;
		hasWorkspaceChanges?: boolean;
		onWorkspaceRestored?: () => void | Promise<void>;
	} = $props();

	const currentEnvId = $derived(environmentId);
	const canTrackActivities = $derived(hasPermission('activities:list', currentEnvId));
	const canReadActivities = $derived(hasPermission('activities:read', currentEnvId));
	const canBackupVolume = $derived(hasPermission('volumes:backup', currentEnvId));
	const canDeleteBackup = $derived(hasPermission('volumes:backup', currentEnvId));
	// Destinations are a global resource; an environment-scoped backup grant does not cover them.
	const canListRemoteDestinations = $derived(hasPermission('s3-destinations:list', GLOBAL_SCOPE));

	const policiesQuery = createQuery(() => ({
		...volumeBackupPoliciesQuery(currentEnvId, volumeName),
		staleTime: 0,
		gcTime: 0,
		retry: false,
		refetchOnWindowFocus: false
	}));
	const backupPolicies = $derived<VolumeBackupPolicy[]>(policiesQuery.data?.policies ?? []);
	const remoteDestinationsQuery = createQuery(() => ({
		...remoteDestinationAllQuery(),
		enabled: canBackupVolume && canListRemoteDestinations,
		staleTime: 0,
		retry: false,
		refetchOnWindowFocus: false
	}));
	const remoteDestinations = $derived<RemoteDestination[]>(
		canBackupVolume && canListRemoteDestinations ? (remoteDestinationsQuery.data ?? []) : []
	);
	const remoteDestinationsError = $derived(
		remoteDestinationsQuery.error ? extractApiErrorMessage(remoteDestinationsQuery.error) : null
	);
	let showBackupPolicy = $state(false);
	let policySession = $state(0);
	let editingBackupPolicyId = $state<string | undefined>();
	let showRemoteDestinationDialog = $state(false);
	let onDemandDestination: 's3' | 'local_s3' = 's3';
	const s3BackupSchema = z.object({
		s3DestinationId: z.string().min(1, m.volume_backup_remote_destination_required())
	});
	const s3BackupForm = createForm(s3BackupSchema, { s3DestinationId: '' });
	const remoteDestinationOptions = $derived(buildRemoteDestinationOptions(remoteDestinations));

	let requestOptions = $state.raw<SearchPaginationSortRequest>({
		pagination: { page: 1, limit: 10 },
		sort: { column: 'createdAt', direction: 'desc' }
	});

	let creating = $state(false);
	let deletingSelected = $state(false);
	let selectedIds = $state.raw<string[]>([]);
	let uploadingBackupId = $state<string | null>(null);
	let restoringFiles = $state(false);
	let showRestoreFiles = $state(false);
	let restoreTarget: VolumeBackupEntry | null = null;
	let backupFileProvider = $state.raw<BackupFileProvider | null>(null);
	let backupFilesSearch = $state('');
	let selectedPaths = $state.raw<string[]>([]);
	let selectAllBackupFiles = $state(false);
	let active = true;
	onDestroy(() => {
		active = false;
	});

	const queryClient = useQueryClient();
	const backupsQuery = createQuery(() => ({
		...volumeBackupListQuery(currentEnvId, volumeName, requestOptions),
		placeholderData: (previous, query) =>
			query?.queryKey[1] === currentEnvId && query?.queryKey[2] === volumeName ? previous : undefined
	}));
	const backupsPaginated = $derived<PaginatedWithWarningsVolumeBackup>(
		backupsQuery.data ?? {
			data: [],
			success: true,
			pagination: {
				currentPage: 1,
				totalPages: 1,
				totalItems: 0,
				itemsPerPage: 10,
				hasNextPage: false
			}
		}
	);
	const backupWarnings = $derived(backupsQuery.data?.warnings ?? []);

	function invalidateBackups() {
		return queryClient.invalidateQueries({ queryKey: queryKeys.volumes.backupListPrefix(currentEnvId, volumeName) });
	}

	const backupActivity = useBackupActivity(
		() => currentEnvId,
		(activity) => {
			const action = activity.metadata?.['action'];
			return (
				((action === 'create_volume_backup' || action === 'scheduled_volume_backup') &&
					activity.resourceName === volumeName) ||
				(action === 'run_system_volume_backups' &&
					Array.isArray(activity.metadata?.['volumeNames']) &&
					activity.metadata['volumeNames'].includes(volumeName))
			);
		},
		invalidateBackups,
		() => volumeName,
		() => {
			const name = volumeName;
			if (canTrackActivities) return undefined;
			return async (environmentId) => {
				const ids: string[] = [];
				let page = 1;
				let hasNextPage = false;
				do {
					const result = await volumeBackupService.listBackups(
						name,
						{
							search: 'running',
							pagination: { page, limit: 100 }
						},
						environmentId
					);
					ids.push(...result.data.filter((backup) => backup.status === 'running').map((backup) => backup.id));
					hasNextPage = result.pagination.hasNextPage ?? false;
					page++;
				} while (hasNextPage);
				return ids;
			};
		}
	);

	async function handleCreate(request?: CreateVolumeBackupRequest) {
		if (creating || backupActivity.activeIds.length) return false;
		creating = true;
		const environmentId = currentEnvId;
		const name = volumeName;
		const tracksActivities = canTrackActivities;
		try {
			const created = await tryCatch(volumeBackupService.createBackup(name, request, environmentId));
			if (created.error !== null) {
				toast.error(created.error.message || m.common_failed());
				return false;
			}
			if (!active || environmentId !== currentEnvId || name !== volumeName) return false;
			showRemoteDestinationDialog = false;
			s3BackupForm.reset();
			creating = false;
			let activityId: string | undefined = created.data.id;
			if (tracksActivities) activityId = extractActivityId(created.data);
			backupActivity.accepted(activityId);
			let toastOptions;
			if (canReadActivities) {
				toastOptions = activityToastOptions(extractActivityId(created.data), false);
			}
			toast.success(m.backups_started(), toastOptions);
			void invalidateBackups();
			return true;
		} finally {
			creating = false;
		}
	}

	function openRemoteDestinationDialog(destination: 's3' | 'local_s3') {
		onDemandDestination = destination;
		s3BackupForm.reset({ s3DestinationId: remoteDestinations.length === 1 ? (remoteDestinations[0]?.id ?? '') : '' });
		showRemoteDestinationDialog = true;
	}

	async function createS3Backup() {
		const data = s3BackupForm.validate();
		if (!data) return;
		await handleCreate({ destination: onDemandDestination, s3DestinationId: data.s3DestinationId });
	}

	async function handleDelete(backup: VolumeBackupEntry) {
		openConfirmDialog({
			title: m.common_remove_title({ resource: m.volumes_workspace_backup() }),
			message: m.common_remove_confirm({
				resource: `${m.project_backup_name({ name: backup.volumeName })} (${formatDateTime(backup.createdAt)})`
			}),
			confirm: {
				label: m.common_remove(),
				destructive: true,
				action: async () => {
					const deleted = await tryCatch(volumeBackupService.deleteBackup(backup.id, currentEnvId));
					if (deleted.error !== null) {
						toast.error(extractApiErrorMessage(deleted.error));
						await invalidateBackups();
						return;
					}
					toast.success(
						m.common_delete_success({ resource: m.volumes_workspace_backup() }),
						activityToastOptions(extractActivityId(deleted.data))
					);
					await invalidateBackups();
				}
			}
		});
	}

	function handleDeleteSelected(ids: string[]) {
		const title =
			ids.length === 1
				? m.volume_backups_remove_selected_title_one()
				: m.volume_backups_remove_selected_title({ count: ids.length });
		const message =
			ids.length === 1
				? m.volume_backups_remove_selected_message_one()
				: m.volume_backups_remove_selected_message({ count: ids.length });
		const success =
			ids.length === 1
				? m.common_remove_success({ resource: m.volumes_workspace_backup() })
				: m.common_bulk_remove_success({ count: ids.length, resource: m.volumes_backups_title() });
		const failure =
			ids.length === 1
				? m.common_remove_failed({ resource: m.volumes_workspace_backup() })
				: m.common_bulk_remove_failed({ count: ids.length, resource: m.volumes_backups_title() });
		bulkConfirmAndRun({
			ids,
			title,
			message,
			confirmLabel: m.common_remove(),
			destructive: true,
			run: (id) => volumeBackupService.deleteBackup(id, currentEnvId),
			messages: {
				success: () => success,
				partial: (success, total, failed) =>
					m.common_bulk_remove_partial({ success, total, failed, resource: m.volumes_backups_title() }),
				failure: () => failure
			},
			setLoading: (loading) => (deletingSelected = loading),
			onComplete: invalidateBackups,
			clearSelection: () => (selectedIds = [])
		});
	}

	async function performBackupAction(
		run: () => Promise<unknown>,
		successMessage: () => string,
		afterRun?: () => void | Promise<void>
	) {
		const response = await run();
		await afterRun?.();
		toast.success(successMessage(), activityToastOptions(extractActivityId(response)));
		await invalidateBackups();
	}

	async function runBackupAction(
		run: () => Promise<unknown>,
		successMessage: () => string,
		failureMessage: () => string,
		afterRun?: () => void | Promise<void>
	) {
		const performed = await tryCatch(performBackupAction(run, successMessage, afterRun));
		if (performed.error !== null) {
			toast.error(performed.error.message || failureMessage());
		}
	}

	async function handleUpload(backup: VolumeBackupEntry, s3DestinationId: string) {
		uploadingBackupId = backup.id;
		try {
			await runBackupAction(
				() => volumeBackupService.uploadBackup(backup.id, s3DestinationId, currentEnvId),
				m.backups_upload_remote_success,
				m.backups_upload_remote_failed
			);
		} finally {
			uploadingBackupId = null;
		}
	}

	function openRestoreFilesDialog(backup: VolumeBackupEntry) {
		restoreTarget = backup;
		selectedPaths = [];
		selectAllBackupFiles = false;
		backupFilesSearch = '';
		backupFileProvider = {
			browse: (request) => volumeBackupService.browseBackupFiles(backup.id, request, environmentId)
		};
		showRestoreFiles = true;
	}

	async function handleRestore(backup: VolumeBackupEntry) {
		const name = volumeName;
		const environmentId = currentEnvId;
		let usageWarning = '';
		const usage = await tryCatch(volumeService.getVolumeUsage(volumeName, environmentId));
		if (usage.data?.inUse && usage.data.containers?.length > 0) {
			usageWarning =
				usage.data.containers.length === 1
					? m.volumes_backup_restore_in_use_warning_one()
					: m.volumes_backup_restore_in_use_warning({ count: usage.data.containers.length });
		}

		openConfirmDialog({
			title: m.volumes_backup_restore_title(),
			message:
				m.volumes_backup_restore_message({ volumeName }) +
				usageWarning +
				(hasWorkspaceChanges ? `\n\n${m.volumes_backup_restore_discard_changes()}` : ''),
			confirm: {
				label: m.volumes_backups_restore(),
				destructive: !!usageWarning || hasWorkspaceChanges,
				button: 'confirm',
				action: () =>
					runBackupAction(
						() => volumeBackupService.restoreBackup(name, backup.id, environmentId),
						m.volumes_backup_restore_success,
						m.common_failed,
						() => onWorkspaceRestored?.()
					)
			}
		});
	}

	async function restoreSelectedBackupFiles(
		name: string,
		backupId: string,
		environmentId: string,
		selection: BackupRestoreSelection
	) {
		const result = await volumeBackupService.restoreBackupFiles(name, backupId, selection, environmentId);
		await onWorkspaceRestored?.();
		toast.success(m.volumes_backup_restore_selection_success(), activityToastOptions(extractActivityId(result)));
		showRestoreFiles = false;
	}

	async function handleRestoreFiles() {
		if (!restoreTarget) return;
		if (!selectAllBackupFiles && !selectedPaths.length) return;

		const name = volumeName;
		const backupId = restoreTarget.id;
		const environmentId = currentEnvId;
		const selection = { paths: [...selectedPaths], selectAll: selectAllBackupFiles };
		restoringFiles = true;
		try {
			const restored = await tryCatch(
				restoreSelectedBackupFiles(name, backupId, environmentId, {
					...selection,
					search: selection.selectAll ? backupFilesSearch.trim() : undefined
				})
			);
			if (restored.error !== null) {
				toast.error(restored.error.message || m.common_failed());
			}
		} finally {
			restoringFiles = false;
		}
	}

	const columns = [
		{ accessorKey: 'id', title: m.common_id(), sortable: true, cell: IdCell },
		...backupRunColumns({ status: StatusCell, trigger: TriggerCell, destination: DestinationCell, size: SizeCell }),
		{ accessorKey: 'createdAt', title: m.common_created(), sortable: true, cellComponent: RelativeTimeCell },
		{
			accessorKey: 'remoteSnapshotId',
			title: m.volume_backup_remote_snapshot(),
			sortable: true,
			cell: RemoteSnapshotCell,
			hidden: true
		},
		{ accessorKey: 'error', title: m.common_error(), sortable: false, cell: ErrorCell, hidden: true }
	] satisfies ColumnSpec<VolumeBackupEntry>[];

	const mobileFields = [
		...backupRunMobileFields(),
		{ id: 'remoteSnapshotId', label: m.volume_backup_remote_snapshot(), defaultVisible: false }
	];

	const bulkActions = $derived.by<BulkAction[]>(() => [
		{
			id: 'remove',
			label: m.common_remove_selected_count({ count: selectedIds.length }),
			action: 'remove',
			onclick: handleDeleteSelected,
			loading: deletingSelected,
			disabled: !canDeleteBackup || deletingSelected || selectedIds.length === 0,
			icon: TrashIcon
		}
	]);

	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});
</script>

{#snippet IdCell({ item }: { item: VolumeBackupEntry })}
	<code class="font-mono text-xs font-medium">{item.id}</code>
{/snippet}

{#snippet StatusCell({ item }: { item: VolumeBackupEntry })}
	<BackupStatusCell status={item.status} />
{/snippet}

{#snippet TriggerCell({ item }: { item: VolumeBackupEntry })}
	<BackupTriggerCell trigger={item.trigger} />
{/snippet}

{#snippet DestinationCell({ item }: { item: VolumeBackupEntry })}
	<BackupDestinationCell {item} />
{/snippet}

{#snippet SizeCell({ item }: { item: VolumeBackupEntry })}
	<BackupSizeCell size={item.size} />
{/snippet}

{#snippet RemoteSnapshotCell({ item }: { item: VolumeBackupEntry })}
	<code class="text-xs">{item.remoteSnapshotId || m.volume_backup_not_uploaded()}</code>
{/snippet}

{#snippet ErrorCell({ item }: { item: VolumeBackupEntry })}
	<span class="line-clamp-2 max-w-80 text-xs text-destructive">{item.error || '—'}</span>
{/snippet}

{#snippet RowActions({ item }: { item: VolumeBackupEntry })}
	<RowActionsMenu openMenuLabel={m.actions_for_name({ name: item.id })}>
		{#if canBackupVolume}
			<DropdownMenu.Item onclick={() => handleRestore(item)}>
				<RestartIcon class="size-4" />
				{m.volumes_backups_restore()}
			</DropdownMenu.Item>
			<DropdownMenu.Item onclick={() => openRestoreFilesDialog(item)}>
				<FileTextIcon class="size-4" />
				{m.volume_restore_files()}
			</DropdownMenu.Item>
		{/if}
		{#if item.format === 'archive' || item.localSnapshotId}
			<DropdownMenu.Item onclick={() => volumeBackupService.downloadBackup(item.id, currentEnvId)}>
				<DownloadIcon class="size-4" />
				{m.templates_download()}
			</DropdownMenu.Item>
		{/if}
		{#if canBackupVolume && remoteDestinations.length}
			{#each remoteDestinations as destination (destination.id)}
				<DropdownMenu.Item
					disabled={item.status !== 'succeeded' || Boolean(item.remoteSnapshotId) || uploadingBackupId === item.id}
					onclick={() => handleUpload(item, destination.id)}
				>
					<UploadIcon class="size-4" />
					{m.backups_upload_remote()} · {destination.name}
				</DropdownMenu.Item>
			{/each}
		{/if}
		<IfPermitted perm="volumes:backup" envId={currentEnvId}>
			<DropdownMenu.Separator />
			<DropdownMenu.Item variant="destructive" onclick={() => handleDelete(item)}>
				<TrashIcon class="size-4" />
				{m.common_remove()}
			</DropdownMenu.Item>
		</IfPermitted>
	</RowActionsMenu>
{/snippet}

{#snippet BackupsEmptyState()}
	<EmptyState
		icon={BackupIcon}
		title={m.system_backups_empty_title()}
		description={m.volume_backups_empty_description()}
	/>
{/snippet}

{#snippet BackupsLoadingState()}
	<LoadingState icon={BackupIcon} title={m.loading_backups()} description={m.loading_backups_description()} />
{/snippet}

{#snippet ToolbarActions()}
	{#if canBackupVolume}
		<div class="flex flex-wrap items-center justify-end gap-2">
			<ArcaneButton
				action="create"
				customLabel={m.system_backups_add_schedule()}
				onclick={() => {
					editingBackupPolicyId = undefined;
					policySession += 1;
					showBackupPolicy = true;
				}}
				icon={AddIcon}
			/>
			<ButtonGroup.Root>
				<ArcaneButton
					action="create"
					customLabel={m.volumes_backup_create()}
					loading={creating}
					disabled={creating || backupActivity.activeIds.length > 0}
					onclick={() => handleCreate()}
					icon={AddIcon}
				/>
				{#if canListRemoteDestinations}
					<DropdownMenu.Root>
						<DropdownMenu.Trigger disabled={creating || backupActivity.activeIds.length > 0}>
							{#snippet child({ props })}
								<ArcaneButton
									{...props}
									action="base"
									tone="outline-primary"
									size="icon"
									icon={ArrowDownIcon}
									class="size-8 rounded-md"
									aria-label={m.common_open_menu()}
								/>
							{/snippet}
						</DropdownMenu.Trigger>
						<DropdownMenu.Content align="end" class="w-64">
							<DropdownMenu.Label>{m.backups_destination_label()}</DropdownMenu.Label>
							<DropdownMenu.Item onclick={() => handleCreate({ destination: 'local' })}>
								{m.local()}
							</DropdownMenu.Item>
							<DropdownMenu.Item onclick={() => openRemoteDestinationDialog('s3')}>
								{m.backups_destination_remote()}
							</DropdownMenu.Item>
							<DropdownMenu.Item onclick={() => openRemoteDestinationDialog('local_s3')}>
								{m.backups_destination_local_remote()}
							</DropdownMenu.Item>
						</DropdownMenu.Content>
					</DropdownMenu.Root>
				{/if}
			</ButtonGroup.Root>
		</div>
	{/if}
{/snippet}

{#snippet BackupMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: VolumeBackupEntry;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	{const card = $derived(backupRunCardFields(mobileFieldVisibility, ClockIcon))}
	<UniversalMobileCard
		{item}
		icon={{ component: VolumesIcon, variant: 'blue' }}
		title={(item) => item.id}
		fields={[
			card.trigger,
			card.size,
			card.destination,
			{
				label: m.volume_backup_remote_snapshot(),
				getValue: (item) => item.remoteSnapshotId || m.volume_backup_not_uploaded(),
				icon: DownloadIcon,
				iconVariant: 'gray',
				show: mobileFieldVisibility['remoteSnapshotId'] ?? false
			}
		]}
		footer={{
			label: m.common_created(),
			getValue: (item) => item.createdAt,
			icon: ClockIcon
		}}
		rowActions={RowActions}
	/>
{/snippet}

<div class="space-y-4">
	<div class="flex items-center justify-between">
		<h2 class="text-lg font-semibold">{m.volumes_backups_title()}</h2>
	</div>
	<div class="grid grid-cols-1 gap-1.5 text-xs text-muted-foreground sm:grid-cols-2 xl:grid-cols-3">
		{#each backupPolicies as policy (policy.id)}
			<BackupPolicyCard
				{policy}
				showStopContainers
				onEdit={
					canBackupVolume
						? () => {
								editingBackupPolicyId = policy.id;
								policySession += 1;
								showBackupPolicy = true;
							}
						: undefined
				}
			/>
		{/each}
	</div>

	<Alert.Root size="sm">
		<InfoIcon class="size-4" />
		<Alert.Description>
			{m.volume_backup_encryption_note()}
		</Alert.Description>
	</Alert.Root>

	{#if backupWarnings.length > 0}
		<Alert.Root variant="warning" size="sm">
			<AlertIcon class="size-4" />
			<Alert.Description>
				{backupWarnings[0]}
			</Alert.Description>
		</Alert.Root>
	{/if}

	<BackupDestinationsAlert error={remoteDestinationsError} />

	<ArcaneTable
		persistKey="arcane-volume-backup-table"
		items={backupsPaginated}
		bind:selectedIds
		bind:requestOptions
		bind:mobileFieldVisibility
		{columns}
		{mobileFields}
		{bulkActions}
		rowActions={RowActions}
		mobileCard={BackupMobileCardSnippet}
		customToolbarActions={ToolbarActions}
		loadingState={BackupsLoadingState}
		loading={backupsQuery.isPending}
		emptyState={backupsQuery.isError ? undefined : BackupsEmptyState}
		onRetry={() => backupsQuery.refetch()}
		refreshError={backupsQuery.error}
	/>
</div>

<ResponsiveDialog
	bind:open={showRestoreFiles}
	title={m.volume_restore_files()}
	description={m.volumes_backup_restore_desc()}
	contentClass="sm:max-w-160"
>
	<div class="space-y-3 py-2">
		<Alert.Root size="sm">
			<InfoIcon class="size-4" />
			<Alert.Description>
				{m.volume_backup_restore_files_lifecycle_info()}
			</Alert.Description>
		</Alert.Root>

		{#if backupFileProvider}
			{#key backupFileProvider}
				<BackupFilePicker
					provider={backupFileProvider}
					bind:selectedPaths
					bind:selectAll={selectAllBackupFiles}
					bind:search={backupFilesSearch}
				/>
			{/key}
		{/if}

		<Alert.Root variant="warning" size="sm">
			<AlertIcon class="size-4" />
			<Alert.Description>
				{m.volumes_backup_overwrite_warning()}
			</Alert.Description>
		</Alert.Root>

		{#if hasWorkspaceChanges}
			<Alert.Root variant="warning" size="sm">
				<AlertIcon class="size-4" />
				<Alert.Description>
					{m.volumes_backup_restore_discard_changes()}
				</Alert.Description>
			</Alert.Root>
		{/if}
	</div>

	{#snippet footer()}
		<ArcaneButton
			action="cancel"
			onclick={() => {
				showRestoreFiles = false;
			}}
		/>
		{#if canBackupVolume}
			<ArcaneButton
				action="create"
				customLabel={m.volume_restore_files()}
				onclick={handleRestoreFiles}
				loading={restoringFiles}
				disabled={restoringFiles || (!selectAllBackupFiles && selectedPaths.length === 0)}
			/>
		{/if}
	{/snippet}
</ResponsiveDialog>

<ResponsiveDialog
	bind:open={showRemoteDestinationDialog}
	title={m.volume_backup_choose_remote_destination()}
	description={m.volume_backup_choose_s3_destination_description()}
	contentClass="sm:max-w-130"
>
	<div class="py-2">
		<SelectWithLabel
			id="on-demand-volume-backup-s3-destination"
			bind:value={s3BackupForm.inputs.s3DestinationId.value}
			error={s3BackupForm.inputs.s3DestinationId.error}
			label={m.volume_backup_remote_destination_label()}
			description={m.volume_backup_s3_destination_description()}
			options={remoteDestinationOptions}
		/>
		{#if remoteDestinations.length === 0}
			<p class="mt-2 text-xs text-muted-foreground">{m.volume_backup_no_remote_destinations()}</p>
		{/if}
	</div>
	{#snippet footer()}
		<ArcaneButton action="cancel" onclick={() => (showRemoteDestinationDialog = false)} disabled={creating} />
		<ArcaneButton
			action="create"
			onclick={createS3Backup}
			loading={creating}
			disabled={
				creating || backupActivity.activeIds.length > 0 || !s3BackupSchema.safeParse(s3BackupForm.data()).success
			}
		/>
	{/snippet}
</ResponsiveDialog>

{#if policySession > 0}
	{#key policySession}
		<BackupPolicyDialog
			bind:open={showBackupPolicy}
			idPrefix="volume-backup-policy"
			policies={backupPolicies}
			policyId={editingBackupPolicyId}
			description={m.volume_backup_policy_description()}
			enabledDescription={m.volume_backup_policy_enabled_description()}
			defaultSchedule="0 2 * * *"
			showStopContainers
			destinations={canListRemoteDestinations && !remoteDestinationsError ? remoteDestinations : undefined}
			updatePolicies={async (policies) =>
				(await volumeBackupService.updatePolicies(volumeName, policies, currentEnvId)).policies
			}
			messages={{
				saved: m.volume_backup_policy_saved(),
				saveFailed: m.volume_backup_policy_save_failed(),
				removed: m.volume_backup_schedule_removed()
			}}
			onSaved={(policies) =>
				queryClient.setQueryData(volumeBackupPoliciesQuery(currentEnvId, volumeName).queryKey, (current) => ({
					s3Available: current?.s3Available ?? false,
					policies
				}))
			}
		/>
	{/key}
{/if}
