<script lang="ts">
	import type { AuthenticationResponse, MFAChallenge } from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Button } from '@getarcaneapp/ui/button';
	import * as InputGroup from '@getarcaneapp/ui/input-group';
	import { Label } from '@getarcaneapp/ui/label';
	import {
		browserSupportsWebAuthn,
		startAuthentication,
		type PublicKeyCredentialRequestOptionsJSON
	} from '@simplewebauthn/browser';
	import { z } from 'zod/v4';

	import { ApiKeyIcon, AlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { passkeyService } from '#lib/services/passkey-service.js';
	import { normalizeAuthenticationError, totpCodeSchema } from '#lib/utils/auth.js';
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

	const recoveryCodeSchema = z.string().trim().min(1);
	const passkeyOffered = $derived(challenge.methods.includes('passkey') && browserSupportsWebAuthn());
	const totpOffered = $derived(challenge.methods.includes('totp'));
	let recoveryChosen = $state(false);
	const usesTotp = $derived(totpOffered && !recoveryChosen);
	let code = $state('');
	const validation = $derived((usesTotp ? totpCodeSchema : recoveryCodeSchema).safeParse(code));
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

	function switchCodeType() {
		recoveryChosen = !recoveryChosen;
		code = '';
		error = null;
	}

	async function completeWithCode(event: SubmitEvent) {
		event.preventDefault();
		if (!validation.success) return;

		busy = true;
		error = null;
		try {
			const response = await tryCatch(
				usesTotp
					? passkeyService.finishTOTP(challenge.transactionId, validation.data)
					: passkeyService.finishRecovery(challenge.transactionId, validation.data)
			);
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

	{#if passkeyOffered}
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
	{/if}

	<form class="space-y-3" onsubmit={completeWithCode}>
		<Label for="mfa-code">{usesTotp ? m.auth_mfa_totp_code() : m.auth_mfa_recovery_code()}</Label>
		<InputGroup.Root role={undefined}>
			<InputGroup.Input
				id="mfa-code"
				name="code"
				autocomplete="one-time-code"
				inputmode={usesTotp ? 'numeric' : 'text'}
				placeholder={usesTotp ? m.auth_mfa_totp_code_placeholder() : m.auth_mfa_recovery_code_placeholder()}
				bind:value={code}
				disabled={busy}
			/>
		</InputGroup.Root>
		<Button type="submit" variant="outline" class="w-full" disabled={busy || !validation.success}>
			{usesTotp ? m.auth_mfa_verify_code() : m.auth_mfa_use_recovery_code()}
		</Button>
		{#if totpOffered}
			<Button type="button" variant="link" size="sm" class="w-full" disabled={busy} onclick={switchCodeType}>
				{usesTotp ? m.auth_mfa_use_recovery_code() : m.auth_mfa_use_totp()}
			</Button>
		{/if}
	</form>

	{#if onCancel}
		<Button type="button" variant="ghost" class="w-full" disabled={busy} onclick={() => onCancel?.()}>
			{m.auth_mfa_cancel()}
		</Button>
	{/if}
</div>
