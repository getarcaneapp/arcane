<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import RoleAssignmentsEditor from '#lib/components/forms/role-assignments-editor.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { useUnsavedChangesGuard } from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
	import { CloseIcon } from '#lib/icons/index.js';
	import { SettingsPageLayout } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { groupService } from '#lib/services/group-service.js';
	import type { Environment } from '#lib/types/environment.js';
	import type { Group, GroupIdpMapping, GroupMember, GroupRoleAssignment } from '#lib/types/group.js';
	import type { Role, UserRoleAssignmentInput } from '#lib/types/role.js';
	import type { User } from '#lib/types/user.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { changedFields } from '#lib/utils/payload.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import { invalidateGroupQueries } from '../group-data.js';

	type Props = {
		title: string;
		group: Group | null;
		members?: GroupMember[];
		roleAssignments?: GroupRoleAssignment[];
		idpMappings?: GroupIdpMapping[];
		users: User[];
		roles: Role[];
		environments: Environment[];
	};

	let {
		title,
		group,
		members = [],
		roleAssignments = [],
		idpMappings = [],
		users,
		roles,
		environments
	}: Props = $props();

	const queryClient = useQueryClient();

	let name = $state(untrack(() => group?.name ?? ''));
	let description = $state(untrack(() => group?.description ?? ''));
	let userSearch = $state('');
	let mappings = $state.raw<GroupIdpMapping[]>(untrack(() => [...idpMappings]));
	let newClaimValue = $state('');
	let isUpdatingMappings = $state(false);
	let isLoading = $state(false);

	async function handleAddIdpMapping() {
		const claim = newClaimValue.trim();
		if (!group || !claim || isUpdatingMappings) return;
		const groupId = group.id;
		isUpdatingMappings = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(groupService.createIdpMapping({ claimValue: claim, groupId })),
			message: m.common_create_failed({ resource: claim }),
			setLoadingState: (value) => (isUpdatingMappings = value),
			onSuccess: async (created) => {
				mappings = [...mappings, created];
				newClaimValue = '';
				await queryClient.invalidateQueries({ queryKey: queryKeys.groups.idpMappings(groupId) });
				toast.success(m.common_create_success({ resource: created.claimValue }));
			}
		});
	}

	function handleDeleteIdpMapping(mapping: GroupIdpMapping) {
		if (!group || isUpdatingMappings) return;
		const groupId = group.id;
		const resource = `"${mapping.claimValue}"`;
		openConfirmDialog({
			title: m.common_remove_title({ resource }),
			message: m.common_remove_confirm({ resource }),
			confirm: {
				label: m.common_remove(),
				destructive: true,
				action: async () => {
					isUpdatingMappings = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(groupService.deleteIdpMapping(mapping.id)),
						message: m.common_delete_failed({ resource: mapping.claimValue }),
						setLoadingState: (value) => (isUpdatingMappings = value),
						onSuccess: async () => {
							mappings = mappings.filter((item) => item.id !== mapping.id);
							await queryClient.invalidateQueries({ queryKey: queryKeys.groups.idpMappings(groupId) });
							toast.success(m.common_delete_success({ resource: mapping.claimValue }));
						}
					});
				}
			}
		});
	}

	let selectedUserIds = $state.raw<string[]>(
		untrack(() => members.filter((member) => member.source === 'manual').map((member) => member.userId))
	);

	let manualRoleAssignments = $state<UserRoleAssignmentInput[]>(
		untrack(() =>
			roleAssignments
				.filter((assignment) => assignment.source === 'manual')
				.map((assignment) => ({
					roleId: assignment.roleId,
					environmentId: assignment.environmentId,
					resourceType: assignment.resourceType,
					resourceId: assignment.resourceId
				}))
		)
	);

	// Mappings save on their own, so they are not part of the unsaved form state.
	const formSnapshot = () =>
		JSON.stringify([name.trim(), description.trim(), [...selectedUserIds].sort(), manualRoleAssignments]);
	const initialSnapshot = untrack(formSnapshot);
	const leaveGuard = useUnsavedChangesGuard(() => formSnapshot() !== initialSnapshot);

	const manualMemberIds = $derived(new Set(selectedUserIds));
	const syncedMemberIds = $derived(
		new Set(members.filter((member) => member.source !== 'manual').map((member) => member.userId))
	);

	const filteredUsers = $derived.by(() => {
		const term = userSearch.trim().toLowerCase();
		if (!term) return users;
		return users.filter(
			(user) =>
				user.username.toLowerCase().includes(term) ||
				(user.displayName ?? '').toLowerCase().includes(term) ||
				(user.email ?? '').toLowerCase().includes(term)
		);
	});

	function toggleUser(userId: string, checked: boolean) {
		if (checked) {
			if (!manualMemberIds.has(userId)) {
				selectedUserIds = [...selectedUserIds, userId];
			}
		} else {
			selectedUserIds = selectedUserIds.filter((id) => id !== userId);
		}
	}

	async function handleSubmit(event: SubmitEvent) {
		event.preventDefault();
		const trimmedName = name.trim();
		if (!trimmedName) return;
		const trimmedDesc = description.trim();
		const fields = { name: trimmedName, description: trimmedDesc ? trimmedDesc : null };
		const resource = `${m.group()} "${trimmedName}"`;
		isLoading = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(saveGroup(fields)),
			message: group ? m.common_update_failed({ resource }) : m.common_create_failed({ resource }),
			setLoadingState: (value) => (isLoading = value),
			onSuccess: async () => {
				await invalidateGroupQueries(queryClient);
				toast.success(group ? m.common_update_success({ resource }) : m.common_create_success({ resource }));
				if (leaveGuard.allowLeave()) await goto(resolve('/(app)/system/groups'));
			}
		});
	}

	function saveGroup(fields: { name: string; description: string | null }) {
		const assignments = { memberUserIds: selectedUserIds, roleAssignments: manualRoleAssignments };
		if (!group) return groupService.create({ ...fields, ...assignments });
		const original = { name: group.name, description: group.description ?? null };
		return groupService.update(group.id, { ...changedFields(original, fields), ...assignments });
	}
</script>

<SettingsPageLayout {title} description={m.groups_subtitle()} pageType="form">
	{#snippet mainContent()}
		<form onsubmit={handleSubmit} class="space-y-6">
			<SettingsSection title={m.group_details()}>
				<SettingsRow for="group-name" label={m.common_name()}>
					{#snippet children({ describedBy })}
						<Input
							id="group-name"
							bind:value={name}
							placeholder={m.group_name_placeholder()}
							required
							disabled={isLoading}
							aria-describedby={describedBy}
						/>
					{/snippet}
				</SettingsRow>
				<SettingsRow for="group-description" label={m.common_description()}>
					{#snippet children({ describedBy })}
						<Input
							id="group-description"
							bind:value={description}
							placeholder={m.group_description_placeholder()}
							disabled={isLoading}
							aria-describedby={describedBy}
						/>
					{/snippet}
				</SettingsRow>
			</SettingsSection>

			<SettingsSection title={m.group_members()} description={m.group_members_description()}>
				<div class="flex flex-col gap-3 px-5 py-4">
					<Input bind:value={userSearch} placeholder={m.search_users()} disabled={isLoading} />

					{#if filteredUsers.length === 0}
						<p class="py-4 text-center text-sm text-muted-foreground">{m.no_users_found()}</p>
					{:else}
						<div class="max-h-64 space-y-1 overflow-y-auto">
							{#each filteredUsers as user (user.id)}
								{const synced = $derived(syncedMemberIds.has(user.id))}
								<label
									class="flex cursor-pointer items-center justify-between gap-3 rounded-md px-2 py-1.5 hover:bg-accent/40"
								>
									<div class="flex min-w-0 items-center gap-3">
										<Checkbox
											checked={manualMemberIds.has(user.id)}
											disabled={isLoading}
											onCheckedChange={(checked) => toggleUser(user.id, checked === true)}
										/>
										<div class="min-w-0">
											<div class="truncate text-sm font-medium">{user.username}</div>
											{#if user.displayName || user.email}
												<div class="truncate text-xs text-muted-foreground">
													{[user.displayName, user.email].filter(Boolean).join(' · ')}
												</div>
											{/if}
										</div>
									</div>
									{#if synced}
										<Badge variant="gray" size="sm">{m.idp()}</Badge>
									{/if}
								</label>
							{/each}
						</div>
					{/if}
				</div>
			</SettingsSection>

			<SettingsSection title={m.group_role_assignments()} description={m.group_role_assignments_description()}>
				<div class="px-5 py-4">
					<RoleAssignmentsEditor bind:assignments={manualRoleAssignments} {roles} {environments} disabled={isLoading} />
				</div>
			</SettingsSection>

			{#if group}
				<SettingsSection title={m.oidc_ldap_group_mappings()} description={m.oidc_ldap_group_mappings_description()}>
					<div class="flex flex-col gap-3 px-5 py-4">
						<div class="flex gap-2">
							<Input
								bind:value={newClaimValue}
								placeholder={m.oidc_ldap_group_claim_placeholder()}
								disabled={isLoading || isUpdatingMappings}
								onkeydown={(e) => {
									if (e.key === 'Enter') {
										e.preventDefault();
										handleAddIdpMapping();
									}
								}}
							/>
							<ArcaneButton
								action="base"
								tone="outline"
								type="button"
								disabled={isLoading || isUpdatingMappings || !newClaimValue.trim()}
								loading={isUpdatingMappings}
								onclick={handleAddIdpMapping}
								customLabel={m.add_claim_mapping()}
							/>
						</div>

						{#if mappings.length === 0}
							<p class="py-3 text-center text-xs text-muted-foreground">
								{m.no_oidc_ldap_group_mappings()}
							</p>
						{:else}
							<div class="flex flex-wrap gap-2">
								{#each mappings as mapping (mapping.id)}
									<Badge variant="outline">
										<span>{mapping.claimValue}</span>
										{#if mapping.source === 'manual'}
											<button
												type="button"
												class="ml-1 rounded-sm p-0.5 text-muted-foreground hover:text-destructive"
												aria-label={m.common_remove()}
												disabled={isLoading || isUpdatingMappings}
												onclick={() => handleDeleteIdpMapping(mapping)}
											>
												<CloseIcon class="size-3" />
											</button>
										{/if}
									</Badge>
								{/each}
							</div>
						{/if}
					</div>
				</SettingsSection>
			{/if}

			<div class="flex items-center justify-end gap-2">
				<ArcaneButton
					action="cancel"
					tone="outline"
					type="button"
					disabled={isLoading}
					onclick={() => goto(resolve('/(app)/system/groups'))}
				/>
				<ArcaneButton
					action={group ? 'save' : 'create'}
					type="submit"
					customLabel={group ? m.roles_save_changes() : undefined}
					loading={isLoading}
					disabled={isLoading || !name.trim()}
				/>
			</div>
		</form>
	{/snippet}
</SettingsPageLayout>
