<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import TextInputWithLabel from '#lib/components/form/text-input-with-label.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { userService } from '#lib/services/user-service.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { changePasswordSchema, passwordRequirements } from '#lib/utils/password-policy.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let { open = $bindable(false) }: { open: boolean } = $props();

	const passwords = $derived.by(() => {
		void open;
		const empty: z.input<typeof changePasswordSchema> = $state({
			currentPassword: '',
			newPassword: '',
			confirmPassword: ''
		});
		return empty;
	});
	let saving = $state(false);
	const validation = $derived(changePasswordSchema.safeParse(passwords));
	const fieldErrors = $derived(validation.error && z.flattenError(validation.error).fieldErrors);
	const newPasswordError = $derived(passwords.newPassword ? fieldErrors?.newPassword?.[0] : undefined);
	const confirmPasswordError = $derived(passwords.confirmPassword ? fieldErrors?.confirmPassword?.[0] : undefined);

	async function changePassword(event: SubmitEvent) {
		event.preventDefault();
		if (!validation.success || saving) return;
		const { currentPassword, newPassword } = validation.data;
		saving = true;
		try {
			const changed = await tryCatch(userService.changePassword({ currentPassword, newPassword }));
			if (changed.error !== null) {
				toast.error(m.common_update_failed({ resource: m.common_password() }), {
					description: extractApiErrorMessage(changed.error)
				});
				return;
			}
			toast.success(m.account_password_updated());
			open = false;
		} finally {
			saving = false;
		}
	}
</script>

<ResponsiveDialog bind:open dismissible={!saving} title={m.first_login_submit()} contentClass="sm:max-w-md">
	<form id="change-password-form" class="space-y-5 pb-1" onsubmit={changePassword}>
		<TextInputWithLabel
			id="account-current-password"
			type="password"
			bind:value={passwords.currentPassword}
			label={m.account_current_password()}
			autocomplete="current-password"
		/>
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
	</form>

	{#snippet footer()}
		<ArcaneButton action="cancel" disabled={saving} onclick={() => (open = false)} />
		<ArcaneButton
			action="save"
			type="submit"
			form="change-password-form"
			customLabel={m.first_login_submit()}
			loading={saving}
			disabled={!validation.success || saving}
		/>
	{/snippet}
</ResponsiveDialog>
