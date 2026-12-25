<script lang="ts" generics="T extends { id: string; createdAt: string; updatedAt: string }">
	import { useQueryClient } from '@tanstack/svelte-query';
	import type { Snippet } from 'svelte';
	import { toast } from 'svelte-sonner';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import type { ColumnSpec, MobileFieldVisibility } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import { LabelBadges } from '#lib/components/badges/index.js';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { CalendarIcon, EditIcon, LockIcon, TrashIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { Paginated } from '#lib/types/base.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import type { EnvironmentPage, EnvironmentRow } from '#lib/utils/environments.js';
	import { formatRelativeTime } from '#lib/utils/formatting.js';
	import type { KvTableResource } from '#lib/utils/swarm-kv.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		resource,
		items,
		scope,
		requestOptions = $bindable(),
		onRetry,
		onEdit,
		emptyState
	}: {
		emptyState?: Snippet;
		resource: KvTableResource<T>;
		items: KvPage;
		scope: string;
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
		onEdit: (item: KvRow) => void;
	} = $props();

	type KvRow = EnvironmentRow<T>;
	type KvPage = EnvironmentPage<Paginated<T>>;

	let isDeleting = $state(false);
	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});

	const queryClient = useQueryClient();

	function handleDelete(item: KvRow) {
		const name = resource.name(item);
		openConfirmDialog({
			title: m.common_delete_title({ resource: resource.resource() }),
			message: resource.deleteConfirm(name),
			confirm: {
				label: m.common_delete(),
				destructive: true,
				action: async () => {
					isDeleting = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(resource.remove(item)),
						message: resource.deleteFailed(name),
						setLoadingState: (value) => (isDeleting = value),
						onSuccess: async () => {
							toast.success(resource.deleteSuccess(name));
							await queryClient.invalidateQueries({ queryKey: resource.listKey(scope) });
						}
					});
				}
			}
		});
	}

	const driverColumns = $derived.by((): ColumnSpec<KvRow>[] => {
		if (!resource.driver) return [];
		return [
			{
				id: 'driver',
				accessorFn: resource.driver.value,
				title: m.common_driver(),
				sortable: resource.driver.sortable,
				cell: DriverCell
			}
		];
	});

	const columns = $derived([
		{ accessorKey: 'id', title: m.common_id(), hidden: true },
		...environmentColumns<KvRow>(),
		{ id: 'name', accessorFn: resource.name, title: m.common_name(), sortable: true, cell: NameCell },
		...driverColumns,
		{ id: 'labels', accessorFn: resource.labels, title: m.common_labels(), cell: LabelsCell },
		{ accessorKey: 'createdAt', title: m.common_created(), sortable: true, cell: TimeCell },
		{ accessorKey: 'updatedAt', title: m.common_updated(), sortable: true, cell: TimeCell }
	] satisfies ColumnSpec<KvRow>[]);

	const mobileFieldSpecs = {
		id: { id: 'id', label: m.common_id(), defaultVisible: false },
		driver: { id: 'driver', label: m.common_driver(), defaultVisible: true },
		labels: { id: 'labels', label: m.common_labels(), defaultVisible: true }
	};

	const mobileFields = $derived([
		...resource.mobileFields.map((field) => mobileFieldSpecs[field]),
		{ id: 'createdAt', label: m.common_created(), defaultVisible: true }
	]);

	function mobileSubtitle(item: KvRow, visibility: MobileFieldVisibility) {
		if (resource.mobileFields.includes('id')) return (visibility['id'] ?? false) ? item.id : null;
		if (!(visibility['labels'] ?? true)) return null;
		return Object.keys(resource.labels(item) ?? {}).join(', ') || null;
	}
</script>

{#snippet NameCell({ item }: { item: KvRow })}
	<button type="button" class="font-medium hover:underline" onclick={() => onEdit(item)}>{resource.name(item)}</button>
{/snippet}

{#snippet DriverCell({ item }: { item: KvRow })}
	<span class="text-sm text-muted-foreground">{resource.driver?.value(item) || '-'}</span>
{/snippet}

{#snippet LabelsCell({ item }: { item: KvRow })}
	<LabelBadges labels={resource.labels(item)} />
{/snippet}

{#snippet TimeCell({ value }: { value: unknown })}
	<span class="text-sm">{formatRelativeTime(String(value ?? '')) || m.common_unknown()}</span>
{/snippet}

{#snippet MobileCard({ item, mobileFieldVisibility }: { item: KvRow; mobileFieldVisibility: MobileFieldVisibility })}
	<UniversalMobileCard
		{item}
		icon={{ component: resource.icon, variant: 'purple' }}
		title={resource.name}
		subtitle={(item: KvRow) => mobileSubtitle(item, mobileFieldVisibility)}
		fields={
			resource.driver && resource.mobileFields.includes('driver')
				? [
						{
							label: m.common_driver(),
							getValue: resource.driver.value,
							icon: LockIcon,
							iconVariant: 'gray' as const,
							show: mobileFieldVisibility['driver'] ?? true
						}
					]
				: []
		}
		footer={
			(mobileFieldVisibility['createdAt'] ?? true)
				? {
						label: m.common_created(),
						getValue: (item: KvRow) => formatRelativeTime(item.createdAt) || m.common_unknown(),
						icon: CalendarIcon
					}
				: undefined
		}
		rowActions={RowActions}
		onclick={() => onEdit(item)}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: KvRow })}
	<RowActionsMenu name={resource.name(item)}>
		{#if hasPermission(resource.permissions.read, item.environmentId)}
			<DropdownMenu.Item onclick={() => onEdit(item)}>
				<EditIcon class="size-4" />
				{m.common_edit()}
			</DropdownMenu.Item>
		{/if}
		{#if hasPermission(resource.permissions.delete, item.environmentId)}
			<DropdownMenu.Separator />
			<DropdownMenu.Item variant="destructive" onclick={() => handleDelete(item)} disabled={isDeleting}>
				<TrashIcon class="size-4" />
				{m.common_delete()}
			</DropdownMenu.Item>
		{/if}
	</RowActionsMenu>
{/snippet}

<ArcaneTable
	persistKey={resource.persistKey}
	{emptyState}
	{items}
	bind:requestOptions
	bind:mobileFieldVisibility
	selectionDisabled={true}
	{onRetry}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={MobileCard}
/>
