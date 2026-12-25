<script lang="ts">
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { type ComponentProps, untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import type { ActionButton } from '#lib/components/action-button-group/types.js';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import UserFormSheet from '#lib/components/sheets/user-form-sheet.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { SettingsPageLayout } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { userListQuery } from '#lib/query/users.js';
	import { roleService } from '#lib/services/role-service.js';
	import { userService } from '#lib/services/user-service.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import type { Settings } from '#lib/types/settings.js';
	import type { User } from '#lib/types/user.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { ResourceListPageState } from '#lib/utils/resource-list-page.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import UserTable from './components/user-table.svelte';

	let { data } = $props();
	const queryClient = useQueryClient();

	const pageState = new ResourceListPageState(untrack(() => data.userRequestOptions));
	const usersQuery = createQuery(() => ({
		...userListQuery(pageState.requestOptions),
		placeholderData: (previous) => previous
	}));
	const users = $derived(usersQuery.data ?? data.users);

	const isDialogOpen = $state({
		create: false,
		edit: false
	});

	let userToEdit = $state.raw<User | null>(null);

	// Role assignment is admin-only on the server. Non-admins editing users can
	// still update profile fields but must not call the assignments endpoint.
	const isAdmin = $derived(userStore.isGlobalAdmin());

	const editingAssignments = $derived(
		userToEdit?.roleAssignments
			?.filter((a) => a.source === 'manual')
			.map((a) => ({
				roleId: a.roleId,
				environmentId: a.environmentId,
				resourceType: a.resourceType,
				resourceId: a.resourceId
			}))
			.sort(compareAssignments) ?? []
	);

	const nameCollator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

	// Global assignments sort first because their environment name is empty.
	function compareAssignments(
		a: { roleId: string; environmentId?: string },
		b: { roleId: string; environmentId?: string }
	) {
		const envName = (id?: string) => (id ? (data.environments.find((e) => e.id === id)?.name ?? id) : '');
		const roleName = (id: string) => data.roles.find((r) => r.id === id)?.name ?? id;
		return (
			nameCollator.compare(envName(a.environmentId), envName(b.environmentId)) ||
			nameCollator.compare(roleName(a.roleId), roleName(b.roleId))
		);
	}

	const isLoading = $state({
		creating: false,
		editing: false,
		refresh: false
	});

	function openCreateDialog() {
		userToEdit = null;
		isDialogOpen.create = true;
	}

	function openEditDialog(user: User) {
		userToEdit = user;
		isDialogOpen.edit = true;
	}

	async function completeUserEdit(username: string) {
		toast.success(m.common_update_success({ resource: `${m.resource_user()} "${username}"` }));
		isDialogOpen.edit = false;
		await queryClient.invalidateQueries({ queryKey: queryKeys.users.all });
	}

	async function handleUserSubmit(
		submission: Parameters<ComponentProps<typeof UserFormSheet>['onSubmit']>[0]
	): Promise<boolean> {
		const loading = submission.isEditMode ? 'editing' : 'creating';
		isLoading[loading] = true;
		let assignmentsFailed = false;

		if (submission.isEditMode) {
			const { userId } = submission;
			const safeUsername = userToEdit?.username || m.common_unknown();
			const { roleAssignments, ...profile } = submission.user;

			// OIDC users submit role assignments only — skip the empty profile PUT.
			if (Object.keys(profile).length === 0 && isAdmin) {
				const assignmentsResult = await tryCatch(
					roleService.setUserAssignments(userId, { assignments: roleAssignments })
				);
				await handleApiResultWithCallbacks({
					result: assignmentsResult,
					message: m.common_update_failed({ resource: `${m.resource_user()} "${safeUsername}"` }),
					setLoadingState: (value) => (isLoading[loading] = value),
					onSuccess: async () => {
						await completeUserEdit(safeUsername);
					}
				});
				return !assignmentsResult.error;
			}

			const result = await tryCatch(userService.update(userId, profile));
			await handleApiResultWithCallbacks({
				result,
				message: m.common_update_failed({ resource: `${m.resource_user()} "${safeUsername}"` }),
				setLoadingState: (value) => (isLoading[loading] = value),
				onSuccess: async () => {
					if (isAdmin) {
						const assignmentsResult = await tryCatch(
							roleService.setUserAssignments(userId, { assignments: roleAssignments })
						);
						await handleApiResultWithCallbacks({
							result: assignmentsResult,
							message: m.common_update_failed({ resource: `${m.resource_user()} "${safeUsername}"` })
						});
						assignmentsFailed = assignmentsResult.error !== null;
						if (assignmentsFailed) return;
					}
					await completeUserEdit(safeUsername);
				}
			});
			return !result.error && !assignmentsFailed;
		}

		const { roleAssignments, ...profile } = submission.user;

		const result = await tryCatch(userService.create(profile));
		await handleApiResultWithCallbacks({
			result,
			message: m.common_create_failed({ resource: `${m.resource_user()} "${profile.username}"` }),
			setLoadingState: (value) => (isLoading[loading] = value),
			onSuccess: async (created) => {
				if (isAdmin && created?.id) {
					const assignmentsResult = await tryCatch(
						roleService.setUserAssignments(created.id, { assignments: roleAssignments })
					);
					await handleApiResultWithCallbacks({
						result: assignmentsResult,
						message: m.common_update_failed({ resource: `${m.resource_user()} "${profile.username}"` })
					});
					assignmentsFailed = assignmentsResult.error !== null;
				}
				if (!assignmentsFailed) {
					toast.success(m.common_create_success({ resource: `${m.resource_user()} "${profile.username}"` }));
				}
				isDialogOpen.create = false;
				await queryClient.invalidateQueries({ queryKey: queryKeys.users.all });
			}
		});
		return !result.error;
	}

	const gravatarEnabled = $derived(Boolean(settingsStore.current?.enableGravatar));
	const avatarMaxUploadSizeMb = $derived(
		Number(settingsStore.current?.avatarMaxUploadSizeMb) > 0 ? Number(settingsStore.current?.avatarMaxUploadSizeMb) : 2
	);
	const avatarSizeRange = { error: () => m.general_avatar_upload_size_help() };
	const avatarSizeSchema = z.int(avatarSizeRange).min(1, avatarSizeRange).max(50, avatarSizeRange);
	// A cleared number input holds null
	let avatarSizeInput = $derived<number | null>(avatarMaxUploadSizeMb);
	let avatarSizeError = $state<string | null>(null);

	async function saveAvatarSettings(patch: Partial<Settings>) {
		await handleApiResultWithCallbacks({
			result: await tryCatch(settingsStore.save(patch)),
			message: m.common_update_failed({ resource: m.settings() }),
			onSuccess: () => {
				toast.success(m.common_update_success({ resource: m.settings() }));
			}
		});
	}

	function handleAvatarSizeCommit() {
		const { data: size, error } = avatarSizeSchema.safeParse(avatarSizeInput);
		avatarSizeError = error?.issues[0]?.message ?? null;
		if (size === undefined || size === avatarMaxUploadSizeMb) return;
		void saveAvatarSettings({ avatarMaxUploadSizeMb: size });
	}

	const actionButtons: ActionButton[] = $derived.by(() => [
		{
			id: 'create',
			action: 'create',
			placement: 'primary',
			label: m.common_create_button({ resource: m.common_user() }),
			onclick: openCreateDialog,
			loading: isLoading.creating,
			disabled: isLoading.creating
		}
	]);
</script>

<SettingsPageLayout title={m.users_title()} description={m.users_subtitle()} pageType="management" {actionButtons}>
	{#snippet mainContent()}
		<SettingsSection
			title={m.settings_section_avatars()}
			description={m.settings_section_avatars_description()}
			class="mb-8"
		>
			<SettingsRow
				for="enableGravatar"
				label={m.general_enable_gravatar_label()}
				description={m.general_enable_gravatar_description()}
				layout="switch"
				lock={settingsStore.lock('enableGravatar')}
			>
				{#snippet children({ describedBy })}
					<Switch
						id="enableGravatar"
						checked={gravatarEnabled}
						onCheckedChange={(checked) => void saveAvatarSettings({ enableGravatar: checked })}
						aria-describedby={describedBy}
					/>
				{/snippet}
			</SettingsRow>
			<SettingsRow
				for="avatarMaxUploadSizeMb"
				label={m.general_avatar_upload_size_label()}
				description={m.general_avatar_upload_size_description()}
				helpText={m.general_avatar_upload_size_help()}
				error={avatarSizeError}
				lock={settingsStore.lock('avatarMaxUploadSizeMb')}
			>
				{#snippet children({ describedBy, errorId })}
					<Input
						id="avatarMaxUploadSizeMb"
						type="number"
						min="1"
						max="50"
						bind:value={avatarSizeInput}
						placeholder="2"
						aria-invalid={Boolean(avatarSizeError)}
						onblur={handleAvatarSizeCommit}
						aria-describedby={describedBy}
						aria-errormessage={errorId}
					/>
				{/snippet}
			</SettingsRow>
		</SettingsSection>

		<UserTable
			{users}
			bind:selectedIds={pageState.selectedIds}
			bind:requestOptions={pageState.requestOptions}
			roles={data.roles}
			onRetry={() => usersQuery.refetch()}
			onEditUser={openEditDialog}
		/>
	{/snippet}

	{#snippet additionalContent()}
		<UserFormSheet
			bind:open={isDialogOpen.create}
			userToEdit={null}
			roles={data.roles}
			environments={data.environments}
			availableRoleAssignments={[]}
			onSubmit={handleUserSubmit}
			isLoading={isLoading.creating}
		/>

		{#key userToEdit?.id ?? 'new'}
			<UserFormSheet
				bind:open={isDialogOpen.edit}
				{userToEdit}
				roles={data.roles}
				environments={data.environments}
				availableRoleAssignments={editingAssignments}
				onSubmit={handleUserSubmit}
				isLoading={isLoading.editing}
				allowUsernameEdit={true}
			/>
		{/key}
	{/snippet}
</SettingsPageLayout>
