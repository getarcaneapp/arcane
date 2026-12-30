<script lang="ts">
	import { resolve } from '$app/paths';
	import type { PaginatedRole, Role } from '@getarcaneapp/types';
	import * as ArcaneTooltip from '@getarcaneapp/ui/arcane-tooltip';
	import { Badge } from '@getarcaneapp/ui/badge';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import type { ColumnSpec, MobileFieldVisibility } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import IfPermitted from '#lib/components/if-permitted.svelte';
	import { ShieldAlertIcon, TrashIcon, EditIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { roleService } from '#lib/services/role-service.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import {
		BUILT_IN_ROLE_ADMIN,
		BUILT_IN_ROLE_DEPLOYER,
		BUILT_IN_ROLE_EDITOR,
		BUILT_IN_ROLE_VIEWER
	} from '#lib/types/ui/role.js';
	import { bulkConfirmAndRun, confirmAndRun } from '#lib/utils/bulk-actions.js';

	import { removeSelectedAction } from '../../remove-selected-action.js';

	let {
		roles,
		selectedIds = $bindable(),
		requestOptions = $bindable(),
		onRetry
	}: {
		roles: PaginatedRole;
		selectedIds: string[];
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
	} = $props();

	const queryClient = useQueryClient();

	const isAdmin = $derived(userStore.isGlobalAdmin());

	const isLoading = $state({
		removing: false
	});

	type BadgeVariant = 'red' | 'blue' | 'purple' | 'gray' | 'green' | 'amber';
	type IconVariant = 'emerald' | 'red' | 'amber' | 'blue' | 'purple' | 'gray' | 'sky' | 'orange';

	function getRoleBadgeVariant(role: Role): BadgeVariant {
		if (!role.builtIn) return 'green';
		switch (role.id) {
			case BUILT_IN_ROLE_ADMIN:
				return 'red';
			case BUILT_IN_ROLE_EDITOR:
				return 'blue';
			case BUILT_IN_ROLE_DEPLOYER:
				return 'purple';
			case BUILT_IN_ROLE_VIEWER:
				return 'gray';
			default:
				return 'green';
		}
	}

	function getRoleIconVariant(role: Role): IconVariant {
		const v = getRoleBadgeVariant(role);
		return v === 'green' ? 'emerald' : v;
	}

	const rolesById = $derived(new Map(roles.data.map((role) => [role.id, role])));

	const selectedRoles = $derived.by(() =>
		(selectedIds ?? []).map((id) => rolesById.get(id)).filter((role): role is Role => Boolean(role))
	);

	const deletableSelectedIds = $derived.by(() => selectedRoles.filter((role) => !role.builtIn).map((role) => role.id));
	const hasBuiltInSelection = $derived.by(() => selectedRoles.some((role) => role.builtIn));

	function handleDeleteSelected() {
		if (deletableSelectedIds.length === 0) return;
		const ids = [...deletableSelectedIds];

		const title =
			ids.length === 1
				? m.common_delete_title({ resource: m.common_role() })
				: m.roles_delete_selected_title({ count: ids.length });
		const success =
			ids.length === 1
				? m.common_delete_success({ resource: m.common_role() })
				: m.common_bulk_delete_success({ count: ids.length, resource: m.roles_title() });
		const failure =
			ids.length === 1
				? m.common_delete_failed({ resource: m.resource_role() })
				: m.common_bulk_delete_failed({ count: ids.length, resource: m.roles_title() });
		bulkConfirmAndRun({
			ids,
			title,
			message: m.roles_delete_message({ name: m.common_unknown() }),
			confirmLabel: m.common_delete(),
			destructive: true,
			run: (roleId) => roleService.delete(roleId),
			messages: {
				success: () => success,
				partial: (success, total, failed) =>
					m.common_bulk_delete_partial({ success, total, failed, resource: m.roles_title() }),
				failure: () => failure
			},
			setLoading: (loading) => (isLoading.removing = loading),
			onComplete: async ({ success }) => {
				if (success > 0) await queryClient.invalidateQueries({ queryKey: queryKeys.roles.root });
			},
			clearSelection: () => (selectedIds = []),
			sequential: true
		});
	}

	function handleDeleteRole(role: Role) {
		if (role.builtIn) return;

		const safeName = role.name?.trim() || m.common_unknown();
		confirmAndRun({
			title: m.roles_delete_title({ name: safeName }),
			message: m.roles_delete_message({ name: safeName }),
			confirmLabel: m.common_delete(),
			destructive: true,
			setLoading: (loading) => (isLoading.removing = loading),
			run: () => roleService.delete(role.id),
			failureMessage: m.common_delete_failed({ resource: `${m.resource_role()} "${safeName}"` }),
			onSuccess: async () => {
				toast.success(m.common_delete_success({ resource: `${m.resource_role()} "${safeName}"` }));
				await queryClient.invalidateQueries({ queryKey: queryKeys.roles.root });
			}
		});
	}

	const columns = [
		{ accessorKey: 'name', title: m.common_name(), sortable: true, cell: NameCell },
		{ accessorKey: 'description', title: m.common_description(), sortable: false, cell: DescriptionCell },
		{ id: 'type', accessorKey: 'builtIn', title: m.common_type(), sortable: false, cell: TypeCell },
		{
			id: 'assignedUsers',
			accessorKey: 'assignedUserCount',
			title: m.roles_col_assigned_users(),
			sortable: true,
			cell: AssignedUsersCell
		},
		{
			id: 'permissions',
			accessorKey: 'permissions',
			title: m.permissions(),
			sortable: false,
			cell: PermissionsCell
		}
	] satisfies ColumnSpec<Role>[];

	const mobileFields = [
		{ id: 'description', label: m.common_description(), defaultVisible: true },
		{ id: 'permissions', label: m.permissions(), defaultVisible: true },
		{ id: 'assignedUsers', label: m.roles_col_assigned_users(), defaultVisible: true }
	];

	const bulkActions = $derived([
		removeSelectedAction({
			count: selectedIds?.length ?? 0,
			onclick: handleDeleteSelected,
			loading: isLoading.removing,
			disabled: isLoading.removing || deletableSelectedIds.length === 0 || hasBuiltInSelection || !isAdmin
		})
	]);

	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});
</script>

{#snippet NameCell({ item }: { item: Role })}
	{#if isAdmin}
		<a class="font-medium hover:underline" href={resolve('/(app)/system/roles/[id]', { id: item.id })}>{item.name}</a>
	{:else}
		<span class="font-medium">{item.name}</span>
	{/if}
{/snippet}

{#snippet DescriptionCell({ item }: { item: Role })}
	{#if item.description}
		<span class="text-sm">{item.description}</span>
	{:else}
		<span class="text-muted-foreground">—</span>
	{/if}
{/snippet}

{#snippet TypeCell({ item }: { item: Role })}
	<Badge variant={item.builtIn ? 'amber' : 'blue'} minWidth="20">
		{item.builtIn ? m.roles_built_in() : m.custom()}
	</Badge>
{/snippet}

{#snippet AssignedUsersCell({ item }: { item: Role })}
	<span class="tabular-nums">
		{item.assignedUserCount === 1
			? m.roles_assigned_users_count_one()
			: m.roles_assigned_users_count({ count: item.assignedUserCount })}
	</span>
{/snippet}

{#snippet PermissionsCell({ item }: { item: Role })}
	<ArcaneTooltip.Root>
		<ArcaneTooltip.Trigger>
			<span class="tabular-nums underline decoration-dotted underline-offset-4">{item.permissions.length}</span>
		</ArcaneTooltip.Trigger>
		<ArcaneTooltip.Content>
			<p class="max-w-xs text-xs break-words">{item.permissions.join(', ')}</p>
		</ArcaneTooltip.Content>
	</ArcaneTooltip.Root>
{/snippet}

{#snippet RoleMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: Role;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={{ component: ShieldAlertIcon, variant: getRoleIconVariant(item) }}
		title={(item: Role) => item.name}
		subtitle={(item: Role) =>
			(mobileFieldVisibility['description'] ?? true) && item.description ? item.description : null
		}
		badges={[
			(item: Role) => ({
				variant: item.builtIn ? 'amber' : 'blue',
				text: item.builtIn ? m.roles_built_in() : m.custom()
			})
		]}
		fields={[
			{
				label: m.permissions(),
				getValue: (item: Role) => String(item.permissions.length),
				icon: ShieldAlertIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['permissions'] ?? true
			},
			{
				label: m.roles_col_assigned_users(),
				getValue: (item: Role) => {
					if (item.assignedUserCount === 1) return m.roles_assigned_users_count_one();
					return m.roles_assigned_users_count({ count: item.assignedUserCount });
				},
				icon: ShieldAlertIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['assignedUsers'] ?? true
			}
		]}
		rowActions={RowActions}
		href={isAdmin ? (item: Role) => resolve('/(app)/system/roles/[id]', { id: item.id }) : undefined}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: Role })}
	{#if isAdmin}
		<RowActionsMenu name={item.name}>
			<IfPermitted adminOnly>
				<DropdownMenu.Item href={resolve('/(app)/system/roles/[id]', { id: item.id })}>
					<EditIcon class="size-4" />
					{m.common_edit()}
				</DropdownMenu.Item>

				<DropdownMenu.Separator />

				<DropdownMenu.Item
					variant="destructive"
					disabled={item.builtIn || isLoading.removing}
					onclick={() => handleDeleteRole(item)}
				>
					<TrashIcon class="size-4" />
					{m.common_delete()}
				</DropdownMenu.Item>
			</IfPermitted>
		</RowActionsMenu>
	{/if}
{/snippet}

<ArcaneTable
	persistKey="arcane-roles-table"
	items={roles}
	bind:requestOptions
	bind:selectedIds
	bind:mobileFieldVisibility
	{bulkActions}
	{onRetry}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={RoleMobileCardSnippet}
/>
