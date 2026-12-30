<script lang="ts">
	import type { PaginatedUser, Role, User } from '@getarcaneapp/types';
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
	import { UserIcon, TrashIcon, EditIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { userService } from '#lib/services/user-service.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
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
		users,
		selectedIds = $bindable(),
		requestOptions = $bindable(),
		roles,
		onRetry,
		onEditUser
	}: {
		users: PaginatedUser;
		selectedIds: string[];
		requestOptions: SearchPaginationSortRequest;
		roles: Role[];
		onRetry: () => Promise<unknown>;
		onEditUser: (user: User) => void;
	} = $props();

	const queryClient = useQueryClient();

	const rolesById = $derived(new Map(roles.map((r) => [r.id, r])));

	const isLoading = $state({
		removing: false
	});

	const ldapEnabled = $derived(settingsStore.current?.ldapEnabled === true);

	function canDeleteUser(user: User) {
		return user.canDelete !== false && !(ldapEnabled && user.ldapId && !user.disabled);
	}

	const usersById = $derived(new Map(users.data.map((user) => [user.id, user])));

	const selectedUsers = $derived.by(() =>
		(selectedIds ?? []).map((id) => usersById.get(id)).filter((user): user is User => Boolean(user))
	);

	const hasProtectedSelection = $derived.by(() => selectedUsers.some((user) => !canDeleteUser(user)));

	function handleDeleteSelected() {
		if (selectedIds.length === 0 || hasProtectedSelection) return;
		const ids = [...selectedIds];

		const title =
			ids.length === 1
				? m.common_delete_title({ resource: m.common_user() })
				: m.users_delete_selected_title({ count: ids.length });
		const message =
			ids.length === 1
				? m.users_delete_selected_message_one()
				: m.users_delete_selected_message({ count: ids.length, users: ids.length });
		const success =
			ids.length === 1
				? m.common_delete_success({ resource: m.common_user() })
				: m.common_bulk_delete_success({ count: ids.length, resource: m.users_title() });
		const failure =
			ids.length === 1
				? m.common_delete_failed({ resource: m.resource_user() })
				: m.common_bulk_delete_failed({ count: ids.length, resource: m.users_title() });
		bulkConfirmAndRun({
			ids,
			title,
			message,
			confirmLabel: m.common_delete(),
			destructive: true,
			run: (userId) => userService.delete(userId),
			messages: {
				success: () => success,
				partial: (success, total, failed) =>
					m.common_bulk_delete_partial({ success, total, failed, resource: m.users_title() }),
				failure: () => failure
			},
			setLoading: (loading) => (isLoading.removing = loading),
			onComplete: async ({ success }) => {
				if (success > 0) await queryClient.invalidateQueries({ queryKey: queryKeys.users.all });
			},
			clearSelection: () => (selectedIds = []),
			sequential: true
		});
	}

	function handleDeleteUser(user: User) {
		if (!canDeleteUser(user)) return;

		const safeName = user.username?.trim() || m.common_unknown();
		confirmAndRun({
			title: m.users_delete_user_title({ username: safeName }),
			message: m.users_delete_user_message({ username: safeName }),
			confirmLabel: m.common_delete(),
			destructive: true,
			setLoading: (loading) => (isLoading.removing = loading),
			run: () => userService.delete(user.id),
			failureMessage: m.users_delete_user_failed({ username: safeName }),
			onSuccess: async () => {
				toast.success(m.users_delete_user_success({ username: safeName }));
				await queryClient.invalidateQueries({ queryKey: queryKeys.users.all });
			}
		});
	}

	type BadgeVariant = 'red' | 'blue' | 'purple' | 'gray' | 'green';

	function isGlobalAdmin(user: User): boolean {
		return user.isGlobalAdmin === true;
	}

	/** Color variant for a role badge keyed off the role ID (not its localized name). */
	function roleVariant(roleId: string): BadgeVariant {
		switch (roleId) {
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

	function roleName(roleId: string): string {
		return rolesById.get(roleId)?.name ?? m.common_unknown();
	}

	function rolesSummary(user: User): { text: string; variant: BadgeVariant; tooltip: string[] }[] {
		const assignments = [
			...user.roleAssignments.map((a) => ({ ...a, group: '' })),
			...(user.groups ?? []).flatMap((group) => group.roleAssignments.map((a) => ({ ...a, group: group.name })))
		];
		if (isGlobalAdmin(user)) {
			const adminAssignments = assignments.filter((a) => a.roleId === BUILT_IN_ROLE_ADMIN && !a.environmentId);
			return [{ text: m.common_admin(), variant: 'red', tooltip: groupSources(adminAssignments) }];
		}
		if (assignments.length === 0) {
			return [{ text: m.users_role_summary_none(), variant: 'gray', tooltip: [] }];
		}
		// Group by roleId so a user assigned the same role on multiple envs gets
		// one badge with a tooltip listing the env count.
		// A Set per role, since manual and OIDC can both grant the same environment.
		return Array.from(
			Map.groupBy(assignments, (a) => a.roleId),
			([roleId, roleAssignments]) => {
				const envCount = new Set(roleAssignments.map((a) => a.environmentId ?? 'global')).size;
				return {
					text: roleName(roleId),
					variant: roleVariant(roleId),
					tooltip: [
						...(envCount > 1 ? [m.users_role_summary_env_count({ count: envCount })] : []),
						...groupSources(roleAssignments)
					]
				};
			}
		);
	}

	function groupSources(assignments: { group: string }[]): string[] {
		if (assignments.some((a) => !a.group)) return [];
		return [...new Set(assignments.map((a) => m.users_role_from_group({ group: a.group })))];
	}

	const columns = [
		{ accessorKey: 'username', title: m.common_username(), sortable: true, cell: UsernameCell },
		{ accessorKey: 'displayName', title: m.common_display_name(), sortable: true, cell: DisplayNameCell },
		{ accessorKey: 'email', title: m.common_email(), sortable: true, cell: EmailCell },
		{ accessorKey: 'roleAssignments', title: m.common_role(), sortable: false, cell: RoleCell }
	] satisfies ColumnSpec<User>[];

	const mobileFields = [
		{ id: 'displayName', label: m.common_display_name(), defaultVisible: true },
		{ id: 'email', label: m.common_email(), defaultVisible: true },
		{ id: 'roleAssignments', label: m.common_role(), defaultVisible: true }
	];

	const bulkActions = $derived([
		removeSelectedAction({
			count: selectedIds?.length ?? 0,
			onclick: handleDeleteSelected,
			loading: isLoading.removing,
			disabled: isLoading.removing || hasProtectedSelection
		})
	]);

	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});
</script>

{#snippet UsernameCell({ item }: { item: User })}
	<div class="flex flex-wrap items-center gap-2">
		<span class="font-medium">{item.username}</span>
		{#if item.ldapId}
			<Badge variant="blue">{m.ldap()}</Badge>
		{/if}
		{#if item.disabled}
			<Badge variant="gray">{m.common_disabled()}</Badge>
		{/if}
	</div>
{/snippet}

{#snippet DisplayNameCell({ value }: { value: unknown })}
	{String(value || '—')}
{/snippet}

{#snippet EmailCell({ value }: { value: unknown })}
	{String(value || '—')}
{/snippet}

{#snippet RoleCell({ item }: { item: User })}
	<div class="flex flex-wrap items-center gap-1">
		{#each rolesSummary(item) as badge (badge.text)}
			{#if badge.tooltip.length > 0}
				<ArcaneTooltip.Root>
					<ArcaneTooltip.Trigger>
						<Badge variant={badge.variant} minWidth="20">{badge.text}</Badge>
					</ArcaneTooltip.Trigger>
					<ArcaneTooltip.Content>
						{#each badge.tooltip as line (line)}
							<p class="max-w-xs text-xs">{line}</p>
						{/each}
					</ArcaneTooltip.Content>
				</ArcaneTooltip.Root>
			{:else}
				<Badge variant={badge.variant} minWidth="20">{badge.text}</Badge>
			{/if}
		{/each}
	</div>
{/snippet}

{#snippet UserMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: User;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={{ component: UserIcon, variant: 'blue' }}
		title={(item: User) => item.username}
		subtitle={(item: User) => ((mobileFieldVisibility['email'] ?? true) && item.email ? item.email : null)}
		badges={[
			(item: User) => {
				if (!(mobileFieldVisibility['roleAssignments'] ?? true)) return null;
				const summary = rolesSummary(item);
				// Mobile cards take a single badge; show the first (or a "+N" hint
				// when the user has multiple distinct roles).
				const [head, ...rest] = summary;
				if (!head) return null;
				if (rest.length === 0) {
					return { variant: head.variant, text: head.text };
				}
				return { variant: head.variant, text: `${head.text} +${rest.length}` };
			},
			(item: User) => (item.ldapId ? { variant: 'blue' as const, text: m.ldap() } : null),
			(item: User) => (item.disabled ? { variant: 'gray' as const, text: m.common_disabled() } : null)
		]}
		fields={[
			{
				label: m.common_display_name(),
				getValue: (item: User) => item.displayName,
				icon: UserIcon,
				iconVariant: 'gray' as const,
				show: (mobileFieldVisibility['displayName'] ?? true) && !!item.displayName
			}
		]}
		rowActions={RowActions}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: User })}
	<RowActionsMenu name={item.username}>
		<IfPermitted perm="users:update">
			<DropdownMenu.Item onclick={() => onEditUser(item)}>
				<EditIcon class="size-4" />
				{m.common_edit()}
			</DropdownMenu.Item>

			<DropdownMenu.Separator />
		</IfPermitted>

		<IfPermitted perm="users:delete">
			<DropdownMenu.Item
				variant="destructive"
				disabled={!canDeleteUser(item) || isLoading.removing}
				onclick={() => handleDeleteUser(item)}
			>
				<TrashIcon class="size-4" />
				{m.common_delete()}
			</DropdownMenu.Item>
		</IfPermitted>
	</RowActionsMenu>
{/snippet}

<ArcaneTable
	persistKey="arcane-users-table"
	items={users}
	bind:requestOptions
	bind:selectedIds
	bind:mobileFieldVisibility
	{bulkActions}
	{onRetry}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={UserMobileCardSnippet}
/>
