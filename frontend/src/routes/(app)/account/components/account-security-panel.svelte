<script lang="ts">
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import PasskeySettings from '#lib/components/auth/passkey-settings.svelte';
	import TextInputWithLabel from '#lib/components/form/text-input-with-label.svelte';
	import { LogoutIcon, ShieldAlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { userService } from '#lib/services/user-service.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { changePasswordSchema, passwordRequirements } from '#lib/utils/password-policy.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	const currentUser = $derived(userStore.current);
	const isPasswordManaged = $derived(
		Boolean(currentUser?.oidcSubjectId) || (Boolean(currentUser?.ldapId) && settingsStore.current?.ldapEnabled === true)
	);
	const autoLogin = settingsStore.autoLoginEnabled;
	const autoLoginEnabled = $derived(autoLogin.current);

	const emptyPasswords: z.input<typeof changePasswordSchema> = {
		currentPassword: '',
		newPassword: '',
		confirmPassword: ''
	};
	// Not a createForm: it trims every value, and spaces are part of a password.
	let passwords = $state({ ...emptyPasswords });
	let passwordSaving = $state(false);
	let revokingAll = $state(false);
	const validation = $derived(changePasswordSchema.safeParse(passwords));
	const fieldErrors = $derived(validation.error && z.flattenError(validation.error).fieldErrors);
	const newPasswordError = $derived(passwords.newPassword ? fieldErrors?.newPassword?.[0] : undefined);
	const confirmPasswordError = $derived(passwords.confirmPassword ? fieldErrors?.confirmPassword?.[0] : undefined);

	async function changePassword() {
		if (!validation.success || passwordSaving) return;
		const { currentPassword, newPassword } = validation.data;
		passwordSaving = true;
		try {
			const changed = await tryCatch(userService.changePassword({ currentPassword, newPassword }));
			if (changed.error !== null) {
				toast.error(m.common_update_failed({ resource: m.common_password() }), {
					description: extractApiErrorMessage(changed.error)
				});
				return;
			}
			toast.success(m.account_password_updated());
			passwords = { ...emptyPasswords };
		} finally {
			passwordSaving = false;
		}
	}

	async function logoutAllOther() {
		if (revokingAll) return;
		revokingAll = true;
		try {
			const signedOut = await tryCatch(userService.logoutAllOtherSessions());
			if (signedOut.error !== null) {
				toast.error(signedOut.error.message || m.common_action_failed());
				return;
			}
			toast.success(m.account_sessions_signed_out());
		} finally {
			revokingAll = false;
		}
	}
</script>

{#if !isPasswordManaged}
	<section class="space-y-5">
		<div>
			<h2 class="text-base font-semibold tracking-tight sm:text-lg">{m.common_password()}</h2>
			<p class="mt-1 text-xs text-muted-foreground sm:text-sm">{m.account_password_desc()}</p>
		</div>
		<TextInputWithLabel
			id="account-current-password"
			type="password"
			bind:value={passwords.currentPassword}
			label={m.account_current_password()}
			autocomplete="current-password"
		/>
		<div class="grid gap-5 sm:grid-cols-2">
			<TextInputWithLabel
				id="account-new-password"
				type="password"
				bind:value={passwords.newPassword}
				label={m.account_new_password()}
				helpText={newPasswordError ? undefined : passwordRequirements()}
				error={newPasswordError}
				autocomplete="new-password"
			/>
			<TextInputWithLabel
				id="account-confirm-password"
				type="password"
				bind:value={passwords.confirmPassword}
				label={m.account_confirm_password()}
				error={confirmPasswordError}
				autocomplete="new-password"
			/>
		</div>
		<div class="flex justify-end">
			<ArcaneButton
				action="save"
				customLabel={m.account_update_password()}
				onclick={changePassword}
				loading={passwordSaving}
				disabled={!validation.success || passwordSaving}
			/>
		</div>
	</section>
{/if}

<PasskeySettings />

{#if !autoLoginEnabled}
	<section class="space-y-5">
		<div>
			<h2 class="flex items-center gap-2 text-base font-semibold tracking-tight sm:text-lg">
				<ShieldAlertIcon class="size-4 text-destructive" />
				{m.danger_zone()}
			</h2>
			<p class="mt-1 text-xs text-muted-foreground sm:text-sm">{m.account_danger_zone_desc()}</p>
		</div>
		<div class="rounded-xl border border-destructive/30 bg-destructive/5 p-4">
			<div class="grid gap-4 sm:grid-cols-2">
				<div class="space-y-2">
					<div class="text-sm font-medium">{m.account_signout_other()}</div>
					<p class="text-xs text-muted-foreground">{m.account_signout_other_desc()}</p>
					<ArcaneButton
						action="restart"
						tone="outline"
						customLabel={m.account_signout_other()}
						onclick={logoutAllOther}
						loading={revokingAll}
						disabled={revokingAll}
					/>
				</div>

				<div class="space-y-2">
					<div class="text-sm font-medium">{m.common_log_out()}</div>
					<p class="text-xs text-muted-foreground">{m.account_signout_this()}</p>
					<form action="/logout" method="POST">
						<ArcaneButton
							action="cancel"
							tone="outline"
							customLabel={m.common_log_out()}
							icon={LogoutIcon}
							type="submit"
							class="border-destructive/30 text-destructive hover:bg-destructive/10 hover:text-destructive"
						/>
					</form>
				</div>
			</div>
		</div>
	</section>
{/if}
