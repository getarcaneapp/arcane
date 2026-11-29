<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import type { ColumnVisibilityState } from '@tanstack/table-core';
	import { onMount } from 'svelte';
	import { toast } from 'svelte-sonner';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import InUseStatus from '#lib/components/arcane-table/cells/in-use-status.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import type { ColumnSpec, MobileFieldVisibility, BulkAction } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import ResourceName from '#lib/components/resource-name.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { TrashIcon, InspectIcon, VolumesIcon, CalendarIcon, EditIcon, RefreshIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { volumeBackupVolumeNamesQuery, volumeSizesQuery } from '#lib/query/volumes.js';
	import { volumeService } from '#lib/services/volume-service.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import type { VolumesPaginatedResponse } from '#lib/types/ui/volume.js';
	import type { VolumeSizeInfo, Volume } from '#lib/types/volume.js';
	import { cn } from '#lib/utils.js';
	import { activityToastOptions, extractActivityId } from '#lib/utils/activity-toast.js';
	import { handleApiResultWithCallbacks, extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { bulkConfirmAndRun } from '#lib/utils/bulk-actions.js';
	import {
		type EnvironmentPage,
		type EnvironmentRow,
		hasShownPermission,
		parseRowKey,
		readableEnvironments,
		rowKey,
		withFailedEnvironments
	} from '#lib/utils/environments.js';
	import { bytes, formatDateTimeShort, formatRelativeTime } from '#lib/utils/formatting.js';
	import { inUseBadge } from '#lib/utils/mobile-card-badges.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import RenameVolumeDialog from './rename-volume-dialog.svelte';

	type VolumeRow = EnvironmentRow<Volume>;

	const SIZE_POLL_INTERVAL_MS = 2000;

	let {
		volumes,
		selectedIds = $bindable(),
		requestOptions = $bindable(),
		onRetry,
		refreshError
	}: {
		volumes: EnvironmentPage<VolumesPaginatedResponse>;
		selectedIds: string[];
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
		refreshError?: unknown;
	} = $props();

	const isLoading = $state({
		removing: false,
		renaming: false
	});
	let volumeToRename = $state<VolumeRow | null>(null);
	let renameDialogOpen = $state(false);
	let renameSession = $state(0);
	let renameEnvironmentId = $state('0');

	const scope = $derived(environmentStore.shownKey);
	const canDeleteVolume = $derived(hasShownPermission('volumes:delete'));
	const canRenameVolume = $derived(hasShownPermission('volumes:rename'));
	let tablePreferences = $state<{ persistCustomSettings(settings: Record<string, unknown>): void }>();
	let customSettings = $state<Record<string, unknown>>({});
	let showInternal = $derived((customSettings['showInternalVolumes'] as boolean) ?? false);

	async function invalidateVolumes() {
		await Promise.all([
			queryClient.invalidateQueries({ queryKey: queryKeys.volumes.listPrefix(scope) }),
			queryClient.invalidateQueries({ queryKey: queryKeys.volumes.sizes(scope) })
		]);
	}

	async function retryFailedEnvironments() {
		await Promise.all([
			onRetry(),
			sizesEnabled && sizesQuery.refetch({ cancelRefetch: false }),
			(backupVolumeNamesQuery.isError || backupVolumeNamesQuery.data?.failures.length) && backupVolumeNamesQuery.refetch()
		]);
	}

	function getCurrentLimit() {
		return requestOptions?.pagination?.limit ?? volumes?.pagination?.itemsPerPage ?? 20;
	}

	function setShowInternal(value: boolean) {
		const currentSetting = (customSettings['showInternalVolumes'] as boolean) ?? false;
		const currentRequest = requestOptions?.includeInternal ?? false;
		if (value === currentSetting && value === currentRequest) return;

		customSettings = { ...customSettings, showInternalVolumes: value };
		tablePreferences?.persistCustomSettings(customSettings);
		requestOptions = {
			...requestOptions,
			includeInternal: value,
			pagination: { page: 1, limit: getCurrentLimit() }
		};
	}

	let columnVisibility = $state<ColumnVisibilityState>({});
	let tablePreferencesReady = $state(false);
	const queryClient = useQueryClient();

	const backupVolumeNamesQuery = createQuery(() => {
		const environments = readableEnvironments('volumes:list');
		return {
			...volumeBackupVolumeNamesQuery(scope, environments),
			enabled: environments.length > 0,
			refetchOnWindowFocus: false
		};
	});
	const isBackupVolumeName = (name: string, environmentId: string) => {
		const configured = backupVolumeNamesQuery.data?.names.get(environmentId);
		return configured === undefined || name === configured;
	};
	const isBackupVolume = (item: VolumeRow) => isBackupVolumeName(item.name, item.environmentId);
	const sizesEnabled = $derived(
		tablePreferencesReady && columnVisibility['size'] !== false && hasShownPermission('volumes:read')
	);
	const sizesQuery = createQuery(() => {
		const queryScope = scope;
		const environments = readableEnvironments('volumes:list');
		return {
			...volumeSizesQuery(queryScope, environments),
			enabled: sizesEnabled,
			refetchOnWindowFocus: false,
			retry: false,
			refetchInterval: (query) => (query.state.data?.some((size) => size.refreshing) ? SIZE_POLL_INTERVAL_MS : false)
		};
	});
	const sizesMap = $derived(
		new Map<string, VolumeSizeInfo>(
			sizesEnabled ? (sizesQuery.data ?? []).map((size) => [rowKey({ ...size, id: size.name }), size]) : []
		)
	);
	const sizesLoading = $derived(sizesEnabled && sizesQuery.isPending && sizesQuery.isFetching);

	async function patchVolumeSize(item: VolumeRow, patch: Partial<VolumeSizeInfo>) {
		await queryClient.cancelQueries({ queryKey: queryKeys.volumes.sizes(scope) });
		const matches = (row: EnvironmentRow<VolumeSizeInfo>) => row.name === item.name && row.environmentId === item.environmentId;
		queryClient.setQueryData<EnvironmentRow<VolumeSizeInfo>[]>(queryKeys.volumes.sizes(scope), (rows = []) => {
			if (rows.some(matches)) return rows.map((row) => (matches(row) ? { ...row, ...patch } : row));
			return [
				...rows,
				{
					name: item.name,
					size: -1,
					refCount: 0,
					environmentId: item.environmentId,
					environmentName: item.environmentName,
					environmentTagged: true,
					...patch
				}
			];
		});
	}

	async function refreshVolumeSize(item: VolumeRow) {
		await patchVolumeSize(item, { refreshing: true });
		await handleApiResultWithCallbacks({
			result: await tryCatch(volumeService.refreshVolumeSize(item.environmentId, item.name)),
			message: m.common_refresh_failed({ resource: m.common_size() }),
			onSuccess: (size) => patchVolumeSize(item, size),
			onError: () => patchVolumeSize(item, { refreshing: false })
		});
	}

	function sizeStatusTitle(sizeInfo: VolumeSizeInfo | undefined, refreshing: boolean): string {
		if (refreshing) return m.calculating_size();
		if (sizeInfo?.error) return m.volumes_size_calculation_failed({ error: sizeInfo.error });
		if (sizeInfo?.checkedAt) return m.size_checked({ time: formatRelativeTime(sizeInfo.checkedAt) });
		return m.size_not_checked();
	}

	onMount(() => {
		const cache = queryClient.getQueryCache();
		return cache.subscribe((event) => {
			if (event.type !== 'updated') return;
			if (event.query !== cache.find({ queryKey: queryKeys.volumes.sizes(scope), exact: true })) return;
			const sizes = event.query.state.data as VolumeSizeInfo[] | undefined;
			if (
				event.action.type === 'success' &&
				sizesEnabled &&
				requestOptions?.sort?.column === 'size' &&
				!sizes?.some((size) => size.refreshing)
			) {
				void tryCatch(
					queryClient.invalidateQueries({ queryKey: queryKeys.volumes.listPrefix(scope) }, { throwOnError: true })
				).then((result) =>
					handleApiResultWithCallbacks({ result, message: m.common_refresh_failed({ resource: m.resource_volumes_cap() }) })
				);
			}
		});
	});

	async function handleRemoveVolumeConfirm(name: string, environmentId: string) {
		const safeName = name?.trim() || m.common_unknown();
		if (isBackupVolumeName(safeName, environmentId)) return;
		openConfirmDialog({
			title: m.common_remove_title({ resource: m.resource_volume() }),
			message: m.common_remove_confirm({ resource: `${m.resource_volume()} "${safeName}"` }),
			confirm: {
				label: m.common_remove(),
				destructive: true,
				action: async () => {
					isLoading.removing = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(volumeService.deleteVolume(safeName, environmentId)),
						message: m.common_remove_failed({ resource: `${m.resource_volume()} "${safeName}"` }),
						setLoadingState: (value) => (isLoading.removing = value),
						onSuccess: async (data) => {
							toast.success(
								m.common_remove_success({ resource: `${m.resource_volume()} "${safeName}"` }),
								activityToastOptions(extractActivityId(data))
							);
							await invalidateVolumes();
						}
					});
				}
			}
		});
	}

	function handleRenameVolume(item: VolumeRow) {
		volumeToRename = item;
		renameEnvironmentId = item.environmentId;
		renameSession += 1;
		renameDialogOpen = true;
	}

	async function handleRenameSubmit(newName: string) {
		if (!volumeToRename) return;
		const oldName = volumeToRename.name;
		isLoading.renaming = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(volumeService.renameVolume(oldName, { name: newName }, renameEnvironmentId)),
			message: m.volumes_rename_failed({ name: oldName }),
			setLoadingState: (value) => (isLoading.renaming = value),
			onSuccess: async (data) => {
				toast.success(m.volumes_rename_success({ oldName, newName }), activityToastOptions(extractActivityId(data)));
				renameDialogOpen = false;
				await invalidateVolumes();
			}
		});
	}

	function handleDeleteSelected(ids: string[]) {
		// A volume id is its name, so selections across pages delete by id directly.
		const idsToDelete = ids.filter((key) => {
			const { environmentId, id } = parseRowKey(key);
			return environmentId !== undefined && !isBackupVolumeName(id, environmentId);
		});

		bulkConfirmAndRun({
			ids: idsToDelete,
			title: m.volumes_remove_selected_title({ count: idsToDelete.length }),
			message: m.volumes_remove_selected_message({ count: idsToDelete.length }),
			confirmLabel: m.common_remove(),
			destructive: true,
			runInEnvironment: (id, environmentId) => volumeService.deleteVolume(id, environmentId),
			messages: {
				success: (count) => m.common_bulk_remove_success({ count, resource: m.resource_volumes_cap() }),
				partial: (success, total, failed) =>
					m.common_bulk_remove_partial({ success, total, failed, resource: m.resource_volumes_cap() }),
				failure: () => m.common_bulk_remove_failed({ count: idsToDelete.length, resource: m.resource_volumes_cap() })
			},
			setLoading: (loading) => (isLoading.removing = loading),
			onComplete: async (result) => {
				if (result.success > 0) await invalidateVolumes();
			},
			clearSelection: () => (selectedIds = [])
		});
	}

	const columns = $derived([
		...environmentColumns<VolumeRow>(),
		{ accessorKey: 'id', title: m.common_id(), hidden: true },
		{ accessorKey: 'name', title: m.common_name(), sortable: true, cell: NameCell },
		{ accessorKey: 'inUse', title: m.common_status(), sortable: true, cell: StatusCell },
		{ accessorKey: 'size', title: m.common_size(), sortable: true, cell: SizeCell, align: 'right' },
		{ accessorKey: 'createdAt', title: m.common_created(), sortable: true, cell: CreatedCell },
		{ accessorKey: 'driver', title: m.common_driver(), sortable: true }
	] satisfies ColumnSpec<VolumeRow>[]);

	const mobileFields = [
		{ id: 'id', label: m.common_id(), defaultVisible: false },
		{ id: 'inUse', label: m.common_status(), defaultVisible: true },
		{ id: 'size', label: m.common_size(), defaultVisible: true },
		{ id: 'createdAt', label: m.common_created(), defaultVisible: true },
		{ id: 'driver', label: m.common_driver(), defaultVisible: true }
	];

	// Volume id === name, so the backup-volume filter works on the id directly.
	const deletableSelectedIds = $derived(
		(selectedIds ?? []).filter((key) => {
			const { environmentId, id } = parseRowKey(key);
			return environmentId !== undefined && !isBackupVolumeName(id, environmentId);
		})
	);

	const bulkActions = $derived.by<BulkAction[]>(() => [
		{
			id: 'remove',
			label: m.common_remove_selected_count({ count: deletableSelectedIds.length }),
			action: 'remove',
			onclick: () => handleDeleteSelected(deletableSelectedIds),
			loading: isLoading.removing,
			disabled: !canDeleteVolume || isLoading.removing || deletableSelectedIds.length === 0,
			icon: TrashIcon
		}
	]);

	let mobileFieldVisibility = $state<Record<string, boolean>>({});
</script>

{#snippet NameCell({ item }: { item: VolumeRow })}
	<ResourceName
		name={item.name}
		href={resolve(`/(app)/volumes/[volumeName]?env=${encodeURIComponent(item.environmentId)}`, { volumeName: item.id })}
		class="font-mono text-xs-plus leading-5 font-medium"
	/>
{/snippet}

{#snippet StatusCell({ item }: { item: VolumeRow })}
	<InUseStatus inUse={item.inUse} />
{/snippet}

{#snippet SizeCell({ item }: { item: VolumeRow })}
	{@const sizeInfo = sizesMap.get(rowKey(item))}
	{@const refreshing = sizesLoading || !!sizeInfo?.refreshing}
	{@const measured = sizeInfo !== undefined && sizeInfo.size >= 0}
	{@const size = measured ? sizeInfo.size : item.size}
	{@const error = sizeInfo?.error ?? (sizesQuery.isError ? extractApiErrorMessage(sizesQuery.error) : undefined)}
	<div class="flex items-center justify-end gap-1">
		{#if measured || size > 0}
			<span class="text-sm tabular-nums">{bytes.format(size)}</span>
		{:else if error && !refreshing}
			<span class="text-sm text-muted-foreground" title={m.volumes_size_calculation_failed({ error })}
				>{m.common_unavailable()}</span
			>
		{:else if !refreshing}
			<span class="text-sm text-muted-foreground" title={sizeInfo?.checkedAt ? m.volumes_size_not_reported() : undefined}>-</span>
		{/if}
		{#if sizesEnabled && hasPermission('volumes:read', item.environmentId)}
			<Button
				variant="ghost"
				size="icon"
				class="size-6"
				disabled={refreshing}
				aria-label={m.recalculate_size()}
				title={sizeStatusTitle(sizeInfo, refreshing)}
				onclick={() => refreshVolumeSize(item)}
			>
				<RefreshIcon class={cn('size-3.5', error ? 'text-warning' : 'text-muted-foreground', refreshing && 'animate-spin')} />
			</Button>
		{/if}
	</div>
{/snippet}

{#snippet CreatedCell({ value }: { value: unknown })}
	{formatDateTimeShort(String(value))}
{/snippet}

{#snippet VolumeMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: VolumeRow;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={(item) => ({
			component: VolumesIcon,
			variant: item.inUse ? 'emerald' : 'amber'
		})}
		title={(item) => item.name}
		subtitle={(item) => ((mobileFieldVisibility['id'] ?? true) ? item.id : null)}
		badges={[inUseBadge(mobileFieldVisibility['inUse'] ?? true)]}
		fields={[
			{
				label: m.common_driver(),
				getValue: (item: VolumeRow) => item.driver,
				icon: VolumesIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['driver'] ?? true
			}
		]}
		footer={(mobileFieldVisibility['createdAt'] ?? true)
			? {
					label: m.common_created(),
					getValue: (item) => formatDateTimeShort(String(item.createdAt)),
					icon: CalendarIcon
				}
			: undefined}
		rowActions={RowActions}
		href={() => resolve(`/(app)/volumes/[volumeName]?env=${encodeURIComponent(item.environmentId)}`, { volumeName: item.id })}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: VolumeRow })}
	<RowActionsMenu name={item.name}>
		<DropdownMenu.Item
			onclick={() =>
				goto(resolve(`/(app)/volumes/[volumeName]?env=${encodeURIComponent(item.environmentId)}`, { volumeName: item.id }))}
		>
			<InspectIcon class="size-4" />
			{m.common_inspect()}
		</DropdownMenu.Item>

		{#if canRenameVolume || canDeleteVolume}
			<DropdownMenu.Separator />
		{/if}

		{#if canRenameVolume && hasPermission('volumes:rename', item.environmentId)}
			<DropdownMenu.Item
				onclick={() => handleRenameVolume(item)}
				disabled={item.inUse || isBackupVolume(item) || isLoading.renaming}
			>
				<EditIcon class="size-4" />
				{m.rename()}
			</DropdownMenu.Item>
		{/if}

		{#if canDeleteVolume && hasPermission('volumes:delete', item.environmentId)}
			<DropdownMenu.Item
				variant="destructive"
				onclick={() => handleRemoveVolumeConfirm(item.name, item.environmentId)}
				disabled={item.inUse || isBackupVolume(item)}
			>
				<TrashIcon class="size-4" />
				{m.common_remove()}
			</DropdownMenu.Item>
		{/if}
	</RowActionsMenu>
{/snippet}

<ArcaneTable
	bind:this={tablePreferences}
	persistKey="arcane-volumes-table"
	items={withFailedEnvironments(volumes, backupVolumeNamesQuery.data?.failures)}
	bind:requestOptions
	bind:selectedIds
	bind:mobileFieldVisibility
	bind:customSettings
	bind:columnVisibility
	bind:preferencesReady={
		() => tablePreferencesReady,
		(ready) => {
			const wasReady = tablePreferencesReady;
			tablePreferencesReady = ready;
			if (!ready || wasReady) return;
			const persistedInternal = (customSettings['showInternalVolumes'] as boolean) ?? false;
			if (persistedInternal !== (requestOptions?.includeInternal ?? false)) setShowInternal(persistedInternal);
		}
	}
	hiddenSortFallback={{ column: 'name', direction: 'asc' }}
	{bulkActions}
	onRetry={retryFailedEnvironments}
	{refreshError}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={VolumeMobileCardSnippet}
	customViewOptions={CustomViewOptions}
>
	{#snippet emptyState()}
		<EmptyState icon={VolumesIcon} title={m.no_volumes_yet()} description={m.create_volume_to_keep_data()} />
	{/snippet}
</ArcaneTable>

{#if renameSession > 0}
	{#key renameSession}
		<RenameVolumeDialog
			bind:open={renameDialogOpen}
			volume={volumeToRename}
			isLoading={isLoading.renaming}
			onSubmit={handleRenameSubmit}
		/>
	{/key}
{/if}

{#snippet CustomViewOptions()}
	<DropdownMenu.CheckboxItem checked={showInternal} onCheckedChange={(v) => setShowInternal(!!v)}>
		{`${m.common_show()} ${m.internal()} ${m.resource_volumes_cap()}`}
	</DropdownMenu.CheckboxItem>
{/snippet}
