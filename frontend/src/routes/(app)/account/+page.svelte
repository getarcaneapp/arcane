<script lang="ts">
	import type { RoleAssignmentSummary } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as Avatar from '@getarcaneapp/ui/avatar';
	import { Spinner } from '@getarcaneapp/ui/spinner';
	import * as Tabs from '@getarcaneapp/ui/tabs';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import SignInPath from '#lib/components/auth/sign-in-path.svelte';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import TextInputWithLabel from '#lib/components/form/text-input-with-label.svelte';
	import { TabBar, type TabItem } from '#lib/components/tab-bar/index.js';
	import * as ImageCropper from '#lib/components/ui/image-cropper/index.js';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import { UserIcon, SettingsIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { userService } from '#lib/services/user-service.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import { GLOBAL_SCOPE } from '#lib/types/ui/role.js';
	import { avatarUploadLimitBytes, prepareAvatarUploadFile } from '#lib/utils/avatar-upload.js';
	import { getDefaultProfilePicture } from '#lib/utils/docker.js';
	import { environmentName } from '#lib/utils/environments.js';
	import { formatDate, formatRelativeTime } from '#lib/utils/formatting.js';
	import { changedFields } from '#lib/utils/payload.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import AccountApiKeysPanel from './components/account-api-keys-panel.svelte';
	import AccountPreferencesPanel from './components/account-preferences-panel.svelte';

	type AccountTab = 'account' | 'preferences';

	const accountTabItems = $derived.by(
		() =>
			[
				{ value: 'account', label: m.common_account(), icon: UserIcon },
				{ value: 'preferences', label: m.account_preferences(), icon: SettingsIcon }
			] satisfies TabItem[]
	);
	const urlTab = useUrlTab<AccountTab>({
		validTabs: () => accountTabItems.map((tab) => tab.value as AccountTab),
		defaultTab: () => 'account'
	});
	const activeTab = $derived(urlTab.value);

	const BUILT_IN_ROLE_LABELS: Record<string, () => string> = {
		role_admin: m.account_role_administrator,
		role_editor: m.account_role_editor,
		role_deployer: m.account_role_deployer,
		role_viewer: m.account_role_viewer
	};

	function prettyRoleName(ra: RoleAssignmentSummary): string {
		return BUILT_IN_ROLE_LABELS[ra.roleId]?.() ?? ra.roleName ?? ra.roleId;
	}

	const queryClient = useQueryClient();
	const currentUser = $derived(userStore.current);
	const roleAssignments = $derived([
		...(currentUser?.roleAssignments ?? []).map((ra) => ({ ...ra, group: '' })),
		...[...new Map((currentUser?.groups ?? []).map((group) => [group.id, group])).values()].flatMap((group) =>
			group.roleAssignments.map((ra) => ({ ...ra, group: group.name }))
		)
	]);
	const isOidcUser = $derived(Boolean(currentUser?.oidcSubjectId));

	const settings = settingsStore;
	const isProfileManaged = $derived(
		isOidcUser || (Boolean(currentUser?.ldapId) && settings.current?.ldapEnabled === true)
	);
	const managedBy = $derived(isOidcUser ? settings.current?.oidcProviderName || m.common_oidc() : m.ldap());
	const gravatarEnabled = $derived(Boolean(settings.current?.enableGravatar));
	const avatarMaxUploadSizeMb = $derived(
		Number(settings.current?.avatarMaxUploadSizeMb) > 0 ? Number(settings.current?.avatarMaxUploadSizeMb) : 2
	);
	const avatarMaxUploadSizeBytes = $derived(avatarUploadLimitBytes(avatarMaxUploadSizeMb));

	let profileDraft = $state.raw<{ userId: string; displayName: string; email: string } | null>(null);
	const activeProfileDraft = $derived.by(() => {
		if (profileDraft?.userId === currentUser?.id) return profileDraft;
		return null;
	});
	const profileDisplayName = $derived(activeProfileDraft?.displayName ?? currentUser?.displayName ?? '');
	const profileEmail = $derived(activeProfileDraft?.email ?? currentUser?.email ?? '');
	let profileSaving = $state(false);

	const displayNameMaxLength = 255;
	const profileSchema = z.object({
		displayName: z
			.string()
			.trim()
			.refine((value) => [...value].length <= displayNameMaxLength, {
				error: () => m.common_max_length({ field: m.common_display_name(), maxLength: displayNameMaxLength })
			}),
		// The backend also accepts addresses like admin@localhost, which the default pattern rejects.
		email: z
			.string()
			.trim()
			.pipe(
				z.union([z.literal(''), z.email({ pattern: z.regexes.unicodeEmail, error: () => m.common_invalid_email() })])
			)
	});
	const profileValidation = $derived(profileSchema.safeParse({ displayName: profileDisplayName, email: profileEmail }));
	let showProfileErrors = $state(false);
	const profileErrors = $derived(
		showProfileErrors && profileValidation.error ? z.flattenError(profileValidation.error).fieldErrors : undefined
	);

	const avatarUrl = $derived(updateAvatar(currentUser?.email ?? undefined, gravatarEnabled));
	let avatarCacheBuster = $state(Temporal.Now.instant().epochMilliseconds);
	const avatarSrc = $derived(currentUser?.avatarUrl ? `${currentUser.avatarUrl}?t=${avatarCacheBuster}` : '');
	let cropperAvatarSrc = $state('');

	let avatarUploading = $state(false);

	const profileDirty = $derived(
		profileDisplayName.trim() !== (currentUser?.displayName ?? '') || profileEmail.trim() !== (currentUser?.email ?? '')
	);

	async function gravatarUrl(email: string) {
		const encoder = new TextEncoder();
		const data = encoder.encode(email.toLowerCase().trim());
		const hashBuffer = await crypto.subtle.digest('SHA-256', data);
		const hash = Array.from(new Uint8Array(hashBuffer))
			.map((b) => b.toString(16).padStart(2, '0'))
			.join('');
		return `https://www.gravatar.com/avatar/${hash}?s=128&d=404`;
	}

	async function updateAvatar(email: string | undefined, enabled: boolean) {
		if (!enabled || !email) {
			return getDefaultProfilePicture();
		}
		const avatar = await tryCatch(gravatarUrl(email));
		if (avatar.error !== null) return getDefaultProfilePicture();
		return avatar.data;
	}

	function updateProfileField(field: 'displayName' | 'email', value: string) {
		if (!currentUser) return;
		profileDraft = { userId: currentUser.id, displayName: profileDisplayName, email: profileEmail, [field]: value };
	}

	async function saveProfile() {
		if (!currentUser || !profileDirty || profileSaving) return;
		showProfileErrors = !profileValidation.success;
		if (!profileValidation.success) return;
		const { displayName, email } = profileValidation.data;
		const submittedDraft = profileDraft;
		profileSaving = true;
		try {
			const updated = await tryCatch(
				userService.updateMyProfile(
					changedFields(
						{ ...currentUser, displayName: currentUser.displayName || null, email: currentUser.email || null },
						{ displayName: displayName || null, email: email || null }
					)
				)
			);
			if (updated.error !== null) {
				toast.error(updated.error.message || m.common_update_failed({ resource: m.account_profile_title() }));
				return;
			}
			await userStore.setUser(updated.data);
			await queryClient.invalidateQueries({ queryKey: queryKeys.users.all });
			if (profileDraft === submittedDraft) profileDraft = null;
			toast.success(m.account_profile_updated());
		} finally {
			profileSaving = false;
		}
	}

	async function handleCroppedAvatar(url: string) {
		avatarUploading = true;
		try {
			const preparedFile = await tryCatch(
				prepareAvatarUploadFile(url, avatarMaxUploadSizeBytes, ImageCropper.getFileFromUrl)
			);
			if (preparedFile.error !== null) {
				toast.error(preparedFile.error.message || m.account_avatar_upload_failed());
				return;
			}
			if (!preparedFile.data.ok) {
				toast.error(m.account_avatar_size_error({ maxSizeMb: avatarMaxUploadSizeMb }));
				return;
			}

			const updatedUser = await tryCatch(userService.uploadMyAvatar(preparedFile.data.file));
			if (updatedUser.error !== null) {
				toast.error(updatedUser.error.message || m.account_avatar_upload_failed());
				return;
			}
			await userStore.setUser(updatedUser.data);
			avatarCacheBuster = Temporal.Now.instant().epochMilliseconds;
			toast.success(m.account_avatar_upload_success());
		} finally {
			avatarUploading = false;
			URL.revokeObjectURL(url);
			if (cropperAvatarSrc === url) cropperAvatarSrc = '';
		}
	}

	function handleUnsupportedAvatarFile() {
		toast.error(m.account_avatar_unsupported_file());
	}

	function handleAvatarCropError() {
		toast.error(m.account_avatar_crop_failed());
	}

	function confirmRemoveAvatar() {
		openConfirmDialog({
			title: m.common_remove_title({ resource: m.resource_profile_picture() }),
			message: m.common_remove_confirm({ resource: m.resource_profile_picture() }),
			confirm: {
				label: m.common_remove(),
				destructive: true,
				action: removeAvatar
			}
		});
	}

	async function removeAvatar() {
		if (!currentUser?.avatarUrl) return;
		avatarUploading = true;
		try {
			const updatedUser = await tryCatch(userService.deleteMyAvatar());
			if (updatedUser.error !== null) {
				toast.error(updatedUser.error.message || m.account_avatar_remove_failed());
				return;
			}
			await userStore.setUser(updatedUser.data);
			avatarCacheBuster = Temporal.Now.instant().epochMilliseconds;
			toast.success(m.account_avatar_remove_success());
		} finally {
			avatarUploading = false;
		}
	}
</script>

<div class="space-y-6 pb-5">
	{#if currentUser}
		{const name = $derived(currentUser.displayName || currentUser.username)}
		<ImageCropper.Root
			id="account-avatar-cropper"
			bind:src={cropperAvatarSrc}
			accept="image/png, image/jpeg, image/webp"
			onCropped={handleCroppedAvatar}
			onError={handleAvatarCropError}
			onUnsupportedFile={handleUnsupportedAvatarFile}
		>
			<ImageCropper.Dialog>
				<div class="space-y-1">
					<h3 class="text-base font-semibold">{m.account_avatar_crop_title()}</h3>
					<p class="text-sm text-muted-foreground">{m.account_avatar_crop_description()}</p>
				</div>
				<div class="h-72 overflow-hidden rounded-lg border bg-muted/40">
					<ImageCropper.Cropper />
				</div>
				<ImageCropper.Controls class="justify-end">
					<ImageCropper.Cancel disabled={avatarUploading} />
					<ImageCropper.Crop disabled={avatarUploading} />
				</ImageCropper.Controls>
			</ImageCropper.Dialog>

			<header class="flex flex-wrap items-center gap-x-3.5 gap-y-3">
				{#key avatarCacheBuster}
					<Avatar.Root size="lg">
						{#if avatarSrc}
							<Avatar.Image src={avatarSrc} alt="" />
						{:else}
							{#await avatarUrl}
								<Avatar.Image src={getDefaultProfilePicture()} alt="" />
							{:then url}
								<Avatar.Image src={url} alt="" />
							{/await}
						{/if}
						<Avatar.Fallback>{name.charAt(0).toUpperCase()}</Avatar.Fallback>
					</Avatar.Root>
				{/key}
				<div class="min-w-45 flex-1">
					<h1 class="text-2xl font-semibold break-words">{name}</h1>
					<p class="mt-0.5 flex flex-wrap gap-x-3 text-sm text-muted-foreground">
						<span class="min-w-0 break-words">@{currentUser.username}</span>
						<span class="min-w-0 break-words">
							{isProfileManaged ? m.account_type_managed({ provider: managedBy }) : m.account_local_account()}
						</span>
					</p>
				</div>
				<div class="flex flex-wrap gap-2">
					<ImageCropper.UploadTrigger disabled={avatarUploading} />
					{#if currentUser.avatarUrl}
						<ArcaneButton
							action="remove"
							tone="ghost"
							size="sm"
							icon={null}
							class="text-muted-foreground! hover:text-destructive!"
							aria-label={m.common_remove_title({ resource: m.resource_profile_picture() })}
							onclick={confirmRemoveAvatar}
							disabled={avatarUploading}
						/>
					{/if}
				</div>
			</header>
		</ImageCropper.Root>

		<Tabs.Root value={activeTab}>
			<TabBar items={accountTabItems} onValueChange={urlTab.select} />

			<Tabs.Content value="account" class="mt-6">
				<SignInPath />

				<div class="@container mt-7 border-t pt-6">
					<div class="grid gap-9 @2xl:grid-cols-2">
						<section class="min-w-0 space-y-5">
							<div>
								<h2 class="text-base font-semibold sm:text-lg">{m.account_profile_title()}</h2>
								<p class="mt-1 text-xs text-muted-foreground sm:text-sm">
									{isProfileManaged
										? m.account_profile_managed_by({ provider: managedBy })
										: m.account_profile_description()}
								</p>
							</div>
							<div class="grid gap-5">
								<TextInputWithLabel
									id="account-display-name"
									bind:value={() => profileDisplayName, (value) => updateProfileField('displayName', value)}
									label={m.common_display_name()}
									placeholder={m.account_display_name_placeholder()}
									error={profileErrors?.displayName?.[0]}
									disabled={isProfileManaged}
								/>
								<TextInputWithLabel
									id="account-email"
									type="email"
									bind:value={() => profileEmail, (value) => updateProfileField('email', value)}
									label={m.common_email()}
									placeholder={m.account_email_placeholder()}
									error={profileErrors?.email?.[0]}
									disabled={isProfileManaged}
								/>
							</div>
							{#if !isProfileManaged}
								<div class="flex justify-end gap-2">
									<ArcaneButton
										action="cancel"
										tone="outline"
										customLabel={m.common_reset()}
										onclick={() => {
											profileDraft = null;
											showProfileErrors = false;
										}}
										disabled={!profileDirty || profileSaving}
									/>
									<ArcaneButton
										action="save"
										customLabel={m.account_save_profile()}
										onclick={saveProfile}
										loading={profileSaving}
										disabled={!profileDirty || profileSaving}
									/>
								</div>
							{/if}

							<dl
								class="grid grid-cols-label-auto gap-x-4 gap-y-1 border-t border-border/50 pt-5 text-xs text-muted-foreground"
							>
								{#if formatDate(currentUser.createdAt)}
									<dt>{m.account_member_since()}</dt>
									<dd>{formatDate(currentUser.createdAt)}</dd>
								{/if}
								<dt>{m.account_last_login_prefix()}</dt>
								<dd title={currentUser.lastLogin ?? ''}>
									{formatRelativeTime(currentUser.lastLogin) || m.common_never()}
								</dd>
							</dl>

							<div class="space-y-2">
								<h3 class="text-xs font-medium text-muted-foreground">
									{m.account_roles_and_access()}
								</h3>
								{#if roleAssignments.length > 0}
									<ul class="flex flex-wrap gap-2">
										{#each
											roleAssignments as ra (`${ra.group}-${ra.source}-${ra.roleId}-${ra.environmentId ?? 'global'}-${ra.resourceType}-${ra.resourceId}`)
										}
											<li class="rounded-lg border border-border/60 bg-muted/20 px-3 py-1.5">
												<span class="text-sm font-medium">{prettyRoleName(ra)}</span>
												<span class="ml-2 text-xs text-muted-foreground">
													{ra.environmentId
														? m.account_role_environment({ env: environmentName(ra.environmentId) })
														: m.account_global_scope()}
													{#if ra.group}
														<span class="ml-1 opacity-70">{m.account_via_group({ group: ra.group })}</span>
													{:else if ra.source === 'oidc'}
														<span class="ml-1 opacity-70">{m.account_via_sso()}</span>
													{:else if ra.source === 'ldap'}
														<span class="ml-1 opacity-70">{m.via_ldap()}</span>
													{/if}
												</span>
											</li>
										{/each}
									</ul>
								{:else}
									<p class="text-sm text-muted-foreground">{m.account_no_roles()}</p>
								{/if}

								{#if currentUser.permissionsByEnv}
									{const envCount = $derived(
										Object.keys(currentUser.permissionsByEnv).filter((env) => env !== GLOBAL_SCOPE).length
									)}
									{const globalCount = $derived(currentUser.permissionsByEnv[GLOBAL_SCOPE]?.length ?? 0)}
									<p class="text-xs text-muted-foreground">
										{m.account_permissions_summary({ globalCount, environmentCount: envCount })}
									</p>
								{/if}
							</div>
						</section>

						<div class="min-w-0"><AccountApiKeysPanel /></div>
					</div>
				</div>
			</Tabs.Content>

			<Tabs.Content value="preferences" class="mt-6">
				<AccountPreferencesPanel />
			</Tabs.Content>
		</Tabs.Root>
	{:else}
		<div class="flex items-center justify-center gap-2 py-12 text-sm text-muted-foreground">
			<Spinner />
			{m.account_loading()}
		</div>
	{/if}
</div>
