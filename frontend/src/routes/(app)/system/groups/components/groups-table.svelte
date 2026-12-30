<script lang="ts">
	import { resolve } from '$app/paths';
	import type { Group, PaginatedGroup } from '@getarcaneapp/types';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import type { ColumnSpec, MobileFieldVisibility } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import IfPermitted from '#lib/components/if-permitted.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { EditIcon, ShieldAlertIcon, TrashIcon, UsersIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { groupService } from '#lib/services/group-service.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { bulkConfirmAndRun, confirmAndRun } from '#lib/utils/bulk-actions.js';

	import { removeSelectedAction } from '../../remove-selected-action.js';
	import { invalidateGroupQueries } from '../group-data.js';

	let {
		groups,
		selectedIds = $bindable(),
		requestOptions = $bindable(),
		onRetry,
		refreshError
	}: {
		groups: PaginatedGroup;
		selectedIds: string[];
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
		refreshError?: unknown;
	} = $props();

	const queryClient = useQueryClient();
	const isAdmin = $derived(userStore.isGlobalAdmin());

	const isLoading = $state({
		removing: false
	});

	function handleDeleteSelected() {
		if (!selectedIds || selectedIds.length === 0) return;
		const ids = [...selectedIds];

		const title =
			ids.length === 1
				? m.common_delete_title({ resource: m.group() })
				: m.delete_selected_groups_title({ count: ids.length });
		const success =
			ids.length === 1
				? m.common_delete_success({ resource: m.group() })
				: m.common_bulk_delete_success({ count: ids.length, resource: m.groups() });
		const failure =
			ids.length === 1
				? m.common_delete_failed({ resource: m.group() })
				: m.common_bulk_delete_failed({ count: ids.length, resource: m.groups() });
		bulkConfirmAndRun({
			ids,
			title,
			message: m.delete_group_message({ name: m.common_unknown() }),
			confirmLabel: m.common_delete(),
			destructive: true,
			run: (groupId) => groupService.delete(groupId),
			messages: {
				success: () => success,
				partial: (success, total, failed) =>
					m.common_bulk_delete_partial({ success, total, failed, resource: m.groups() }),
				failure: () => failure
			},
			setLoading: (loading) => (isLoading.removing = loading),
			onComplete: async ({ success }) => {
				if (success > 0) {
					await invalidateGroupQueries(queryClient);
				}
			},
			clearSelection: () => (selectedIds = []),
			sequential: true
		});
	}

	function handleDeleteGroup(group: Group) {
		const safeName = group.name?.trim() || m.common_unknown();
		confirmAndRun({
			title: m.delete_group_title({ name: safeName }),
			message: m.delete_group_message({ name: safeName }),
			confirmLabel: m.common_delete(),
			destructive: true,
			setLoading: (loading) => (isLoading.removing = loading),
			run: () => groupService.delete(group.id),
			failureMessage: m.common_delete_failed({ resource: `${m.group()} "${safeName}"` }),
			onSuccess: async () => {
				toast.success(m.common_delete_success({ resource: `${m.group()} "${safeName}"` }));
				await invalidateGroupQueries(queryClient);
			}
		});
	}

	const columns = [
		{ accessorKey: 'name', title: m.common_name(), sortable: true, cell: NameCell },
		{ accessorKey: 'description', title: m.common_description(), sortable: false, cell: DescriptionCell },
		{ id: 'members', accessorKey: 'memberCount', title: m.group_members(), sortable: false, cell: MembersCell },
		{
			id: 'roleAssignments',
			accessorKey: 'roleAssignmentCount',
			title: m.group_role_assignments(),
			sortable: false,
			cell: RoleAssignmentsCell
		}
	] satisfies ColumnSpec<Group>[];

	const mobileFields = [
		{ id: 'description', label: m.common_description(), defaultVisible: true },
		{ id: 'members', label: m.group_members(), defaultVisible: true },
		{ id: 'roleAssignments', label: m.group_role_assignments(), defaultVisible: true }
	];

	const bulkActions = $derived([
		removeSelectedAction({
			count: selectedIds?.length ?? 0,
			onclick: handleDeleteSelected,
			loading: isLoading.removing,
			disabled: isLoading.removing || (selectedIds?.length ?? 0) === 0 || !isAdmin
		})
	]);

	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});
</script>

{#snippet NameCell({ item }: { item: Group })}
	{#if isAdmin}
		<a class="font-medium hover:underline" href={resolve('/(app)/system/groups/[id]', { id: item.id })}>{item.name}</a>
	{:else}
		<span class="font-medium">{item.name}</span>
	{/if}
{/snippet}

{#snippet DescriptionCell({ item }: { item: Group })}
	{#if item.description}
		<span class="text-sm">{item.description}</span>
	{:else}
		<span class="text-muted-foreground">—</span>
	{/if}
{/snippet}

{#snippet MembersCell({ item }: { item: Group })}
	<span class="tabular-nums">
		{item.memberCount === 1 ? m.members_count_one() : m.members_count({ count: item.memberCount })}
	</span>
{/snippet}

{#snippet RoleAssignmentsCell({ item }: { item: Group })}
	<span class="tabular-nums">
		{item.roleAssignmentCount === 1
			? m.role_assignments_count_one()
			: m.role_assignments_count({ count: item.roleAssignmentCount })}
	</span>
{/snippet}

{#snippet GroupMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: Group;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={{ component: UsersIcon, variant: 'blue' }}
		title={(item: Group) => item.name}
		subtitle={(item: Group) =>
			(mobileFieldVisibility['description'] ?? true) && item.description ? item.description : null
		}
		fields={[
			{
				label: m.group_members(),
				getValue: (item: Group) =>
					item.memberCount === 1 ? m.members_count_one() : m.members_count({ count: item.memberCount }),
				icon: UsersIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['members'] ?? true
			},
			{
				label: m.group_role_assignments(),
				getValue: (item: Group) => {
					if (item.roleAssignmentCount === 1) return m.role_assignments_count_one();
					return m.role_assignments_count({ count: item.roleAssignmentCount });
				},
				icon: ShieldAlertIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['roleAssignments'] ?? true
			}
		]}
		rowActions={RowActions}
		href={isAdmin ? (item: Group) => resolve('/(app)/system/groups/[id]', { id: item.id }) : undefined}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: Group })}
	{#if isAdmin}
		<RowActionsMenu name={item.name}>
			<IfPermitted adminOnly>
				<DropdownMenu.Item href={resolve('/(app)/system/groups/[id]', { id: item.id })}>
					<EditIcon class="size-4" />
					{m.common_edit()}
				</DropdownMenu.Item>

				<DropdownMenu.Separator />

				<DropdownMenu.Item variant="destructive" disabled={isLoading.removing} onclick={() => handleDeleteGroup(item)}>
					<TrashIcon class="size-4" />
					{m.common_delete()}
				</DropdownMenu.Item>
			</IfPermitted>
		</RowActionsMenu>
	{/if}
{/snippet}

<ArcaneTable
	persistKey="arcane-groups-table"
	items={groups}
	bind:requestOptions
	bind:selectedIds
	bind:mobileFieldVisibility
	{bulkActions}
	{onRetry}
	{refreshError}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={GroupMobileCardSnippet}
>
	{#snippet emptyState()}
		<EmptyState icon={UsersIcon} title={m.no_groups_yet()} description={m.create_group_to_share_roles()} />
	{/snippet}
</ArcaneTable>
