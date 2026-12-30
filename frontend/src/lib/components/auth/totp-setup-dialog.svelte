<script lang="ts">
	import type { TOTPEnrollment } from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { CopyButton } from '@getarcaneapp/ui/copy-button';
	import * as InputGroup from '@getarcaneapp/ui/input-group';
	import { Label } from '@getarcaneapp/ui/label';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';

	import { AlertIcon, ShieldCheckIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { passkeyService } from '#lib/services/passkey-service.js';
	import { normalizeAuthenticationError, totpCodeSchema } from '#lib/utils/auth.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		open = $bindable(false),
		enrollment,
		onEnrolled
	}: {
		open: boolean;
		enrollment: TOTPEnrollment;
		onEnrolled: (recoveryCodes: string[]) => void;
	} = $props();

	let code = $derived.by(() => {
		void enrollment;
		return '';
	});
	let error = $derived.by<string | null>(() => {
		void enrollment;
		return null;
	});
	const validation = $derived(totpCodeSchema.safeParse(code));
	let busy = $state(false);

	async function finish(event: SubmitEvent) {
		event.preventDefault();
		if (!validation.success) return;

		busy = true;
		error = null;
		const finished = await tryCatch(passkeyService.finishTOTPEnrollment(enrollment.ceremonyId, validation.data));
		busy = false;
		if (finished.error !== null) {
			error = normalizeAuthenticationError(finished.error, m.account_passkey_request_failed_description()).message;
			return;
		}
		onEnrolled(finished.data.codes);
	}
</script>

<ResponsiveDialog bind:open description={m.account_totp_setup_description()} contentClass="sm:max-w-md">
	{#snippet title()}
		<span class="flex items-center gap-2">
			<ShieldCheckIcon class="size-5 text-primary" />
			{m.account_totp_add()}
		</span>
	{/snippet}

	<form id="totp-setup-form" class="space-y-4 pb-1" onsubmit={finish}>
		<!-- Allowed on purpose: instances without HTTPS cannot use passkeys, so this is their only second factor. -->
		{#if !window.isSecureContext}
			<Alert.Root variant="warning-subtle" size="sm" icon={AlertIcon} description={m.account_totp_insecure()} />
		{/if}

		<img
			src="data:image/png;base64,{enrollment.qrCode}"
			alt={m.account_totp_qr_alt()}
			class="mx-auto size-56 rounded-xl bg-white p-3"
		/>

		<div class="space-y-1">
			<p class="text-xs text-muted-foreground">{m.account_totp_secret()}</p>
			<div class="flex items-center gap-2 rounded-xl border bg-background px-3 py-1">
				<code class="min-w-0 flex-1 text-sm break-all select-all">{enrollment.secret}</code>
				{#if window.isSecureContext}
					<CopyButton text={enrollment.secret} tabindex={0} />
				{/if}
			</div>
		</div>

		{#if error}
			<Alert.Root variant="destructive" icon={AlertIcon} heading={m.account_totp_add_failed()} description={error} />
		{/if}

		<div class="space-y-3">
			<Label for="totp-setup-code">{m.auth_mfa_totp_code()}</Label>
			<InputGroup.Root role={undefined}>
				<InputGroup.Input
					id="totp-setup-code"
					name="code"
					inputmode="numeric"
					autocomplete="one-time-code"
					placeholder={m.auth_mfa_totp_code_placeholder()}
					bind:value={code}
					disabled={busy}
				/>
			</InputGroup.Root>
		</div>
	</form>

	{#snippet footer()}
		<ArcaneButton action="cancel" tone="outline" disabled={busy} onclick={() => (open = false)} />
		<ArcaneButton
			action="confirm"
			type="submit"
			form="totp-setup-form"
			customLabel={m.auth_mfa_verify_code()}
			loading={busy}
			disabled={busy || !validation.success}
		/>
	{/snippet}
</ResponsiveDialog>
