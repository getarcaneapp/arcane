<script lang="ts">
	import { startAuthentication, type PublicKeyCredentialRequestOptionsJSON } from '@simplewebauthn/browser';
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as InputGroup from '#lib/components/ui/input-group/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { ApiKeyIcon, AlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { passkeyService } from '#lib/services/passkey-service.js';
	import type { AuthenticationResponse, MFAChallenge } from '#lib/types/auth.js';
	import { normalizeAuthenticationError } from '#lib/utils/auth.js';
	import { createForm } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		challenge,
		onComplete,
		onCancel
	}: {
		challenge: MFAChallenge;
		onComplete: (response: AuthenticationResponse) => Promise<void>;
		onCancel?: () => void;
	} = $props();

	const recoverySchema = z.object({ recoveryCode: z.string().trim().min(1) });
	const recoveryForm = createForm(recoverySchema, { recoveryCode: '' });
	const recoveryValid = $derived(recoverySchema.safeParse(recoveryForm.data()).success);
	let busy = $state(false);
	let error = $state<string | null>(null);

	function isCancelledError(value: unknown): boolean {
		return value instanceof Error && value.name === 'NotAllowedError';
	}

	async function completeWithPasskey() {
		busy = true;
		error = null;
		try {
			const credential = await tryCatch(
				startAuthentication({
					optionsJSON: $state.snapshot(challenge.options) as PublicKeyCredentialRequestOptionsJSON
				})
			);
			if (credential.error !== null) {
				if (!isCancelledError(credential.error)) {
					error = normalizeAuthenticationError(credential.error, m.auth_mfa_failed()).message;
				}
				return;
			}
			const response = await tryCatch(passkeyService.finishMFA(challenge.transactionId, credential.data));
			if (response.error !== null) {
				if (!isCancelledError(response.error)) {
					error = normalizeAuthenticationError(response.error, m.auth_mfa_failed()).message;
				}
				return;
			}
			const completed = await tryCatch(onComplete(response.data));
			if (completed.error !== null && !isCancelledError(completed.error)) {
				error = normalizeAuthenticationError(completed.error, m.auth_mfa_failed()).message;
			}
		} finally {
			busy = false;
		}
	}

	async function completeWithRecoveryCode(event: SubmitEvent) {
		event.preventDefault();
		const data = recoveryForm.validate();
		if (!data) return;

		busy = true;
		error = null;
		try {
			const response = await tryCatch(passkeyService.finishRecovery(challenge.transactionId, data.recoveryCode));
			if (response.error !== null) {
				error = normalizeAuthenticationError(response.error, m.auth_mfa_failed()).message;
				return;
			}
			const completed = await tryCatch(onComplete(response.data));
			if (completed.error !== null) {
				error = normalizeAuthenticationError(completed.error, m.auth_mfa_failed()).message;
			}
		} finally {
			busy = false;
		}
	}
</script>

<div class="space-y-5 rounded-xl border border-border/70 bg-card/10 p-5">
	<div class="space-y-2">
		<div class="flex items-center gap-2">
			<ApiKeyIcon class="size-5 text-primary" />
			<h2 class="text-lg font-semibold">{m.auth_mfa_title()}</h2>
		</div>
		<p class="text-sm text-muted-foreground">{m.auth_mfa_description()}</p>
	</div>

	{#if error}
		<Alert.Root variant="destructive" icon={AlertIcon} heading={m.auth_failed_title()} description={error} />
	{/if}

	<ArcaneButton
		action="login"
		icon={ApiKeyIcon}
		customLabel={m.auth_mfa_use_passkey()}
		hoverEffect="none"
		loading={busy}
		disabled={busy}
		onclick={() => void completeWithPasskey()}
	/>

	<div class="relative flex items-center">
		<div class="w-full border-t border-border/60"></div>
		<span
			class="absolute left-1/2 -translate-x-1/2 rounded-full border bg-card px-3 py-1 text-xs text-muted-foreground"
		>
			{m.auth_or_continue()}
		</span>
	</div>

	<form class="space-y-3" onsubmit={completeWithRecoveryCode}>
		<Label for="mfa-recovery-code">{m.auth_mfa_recovery_code()}</Label>
		<InputGroup.Root role={undefined}>
			<InputGroup.Input
				id="mfa-recovery-code"
				name="recoveryCode"
				autocomplete="one-time-code"
				placeholder={m.auth_mfa_recovery_code_placeholder()}
				bind:value={recoveryForm.inputs.recoveryCode.value}
				disabled={busy}
			/>
		</InputGroup.Root>
		<Button type="submit" variant="outline" class="w-full" disabled={busy || !recoveryValid}>
			{m.auth_mfa_use_recovery_code()}
		</Button>
	</form>

	{#if onCancel}
		<Button type="button" variant="ghost" class="w-full" disabled={busy} onclick={() => onCancel?.()}>
			{m.auth_mfa_cancel()}
		</Button>
	{/if}
</div>
