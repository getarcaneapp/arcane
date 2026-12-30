<script lang="ts">
	import type { StepUpGrant } from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as Dialog from '@getarcaneapp/ui/dialog';
	import * as InputGroup from '@getarcaneapp/ui/input-group';
	import { Label } from '@getarcaneapp/ui/label';
	import { startAuthentication } from '@simplewebauthn/browser';
	import { z } from 'zod/v4';

	import { AlertIcon, ApiKeyIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { passkeyService } from '#lib/services/passkey-service.js';
	import { totpCodeSchema } from '#lib/utils/auth.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		open = $bindable(false),
		passkeySupported = true,
		hasLocalPassword,
		totpEnabled,
		onResolved,
		onCancel
	}: {
		open: boolean;
		passkeySupported?: boolean;
		hasLocalPassword: boolean;
		totpEnabled: boolean;
		onResolved: (grant: StepUpGrant) => Promise<void> | void;
		onCancel?: () => void;
	} = $props();

	const passwordSchema = z.string().min(1);

	let password = $derived.by(() => {
		void open;
		return '';
	});
	const validation = $derived(passwordSchema.safeParse(password));
	let code = $derived.by(() => {
		void open;
		return '';
	});
	const codeValidation = $derived(totpCodeSchema.safeParse(code));
	let busy = $state(false);
	let error = $derived.by<string | null>(() => {
		void open;
		return null;
	});

	function handleOpenChange(nextOpen: boolean) {
		open = nextOpen;
		if (!nextOpen) {
			busy = false;
			onCancel?.();
		}
	}

	// The control that opened this dialog can be gone by now, such as a saved rename form.
	function keepFocusInOpenDialog() {
		requestAnimationFrame(() => {
			const dialog = document.querySelector<HTMLElement>('[role="dialog"][data-state="open"]');
			if (!dialog?.contains(document.activeElement)) dialog?.focus();
		});
	}

	async function stepUpWithPasskey() {
		const challenge = await passkeyService.beginStepUp();
		if (!challenge.transactionId) throw new Error(m.account_passkey_step_up_failed());
		const credential = await startAuthentication({ optionsJSON: challenge.options });
		const grant = await passkeyService.finishStepUp(challenge.transactionId, credential);
		await onResolved(grant);
		open = false;
	}

	async function resolveWithPasskey() {
		busy = true;
		error = null;
		try {
			const steppedUp = await tryCatch(stepUpWithPasskey());
			if (
				steppedUp.error !== null &&
				!(steppedUp.error instanceof Error && steppedUp.error.name === 'NotAllowedError')
			) {
				error = steppedUp.error instanceof Error ? steppedUp.error.message : m.account_passkey_step_up_failed();
			}
		} finally {
			busy = false;
		}
	}

	function submitPassword(event: SubmitEvent) {
		event.preventDefault();
		if (validation.success) void resolveWithGrant(passkeyService.passwordStepUp(validation.data));
	}

	function submitCode(event: SubmitEvent) {
		event.preventDefault();
		if (codeValidation.success) void resolveWithGrant(passkeyService.totpStepUp(codeValidation.data));
	}

	async function resolveWithGrant(request: Promise<StepUpGrant>) {
		busy = true;
		error = null;
		try {
			const grant = await tryCatch(request);
			if (grant.error !== null) {
				error = grant.error instanceof Error ? grant.error.message : m.account_passkey_step_up_failed();
				return;
			}
			const resolved = await tryCatch(Promise.resolve(onResolved(grant.data)));
			if (resolved.error !== null) {
				error = resolved.error instanceof Error ? resolved.error.message : m.account_passkey_step_up_failed();
				return;
			}
			open = false;
		} finally {
			busy = false;
		}
	}
</script>

{#snippet divider()}
	<div class="relative flex items-center">
		<div class="w-full border-t border-border/60"></div>
		<span
			class="absolute left-1/2 -translate-x-1/2 rounded-full border bg-card px-3 py-1 text-xs text-muted-foreground"
		>
			{m.auth_or_continue()}
		</span>
	</div>
{/snippet}

<Dialog.Root {open} onOpenChange={handleOpenChange}>
	<Dialog.Content class="sm:max-w-md" onCloseAutoFocus={keepFocusInOpenDialog}>
		<Dialog.Header>
			<Dialog.Title>
				<span class="flex items-center gap-2">
					<ApiKeyIcon class="size-5 text-primary" />
					{m.account_passkey_step_up_title()}
				</span>
			</Dialog.Title>
			<Dialog.Description>{m.account_passkey_step_up_description()}</Dialog.Description>
		</Dialog.Header>

		{#if error}
			<Alert.Root variant="destructive" icon={AlertIcon} heading={m.auth_failed_title()} description={error} />
		{/if}

		<div class="space-y-4">
			{#if !passkeySupported && !hasLocalPassword && !totpEnabled}
				<Alert.Root variant="destructive">
					<AlertIcon class="size-4" />
					<Alert.Description>{m.account_passkey_step_up_unavailable()}</Alert.Description>
				</Alert.Root>
			{/if}

			{#if passkeySupported}
				<ArcaneButton
					action="confirm"
					icon={ApiKeyIcon}
					class="w-full"
					customLabel={m.account_passkey_step_up_passkey()}
					disabled={busy}
					onclick={() => void resolveWithPasskey()}
				/>
			{/if}

			{#if hasLocalPassword}
				{#if passkeySupported}
					{@render divider()}
				{/if}
				<form class="space-y-3" onsubmit={submitPassword}>
					<Label for="step-up-password">{m.common_password()}</Label>
					<InputGroup.Root role={undefined}>
						<InputGroup.Input
							id="step-up-password"
							name="password"
							type="password"
							autocomplete="current-password"
							placeholder={m.account_passkey_step_up_password_placeholder()}
							bind:value={password}
							disabled={busy}
						/>
					</InputGroup.Root>
					<ArcaneButton
						action="base"
						type="submit"
						class="w-full"
						customLabel={m.account_passkey_step_up_password()}
						disabled={busy || !validation.success}
					/>
				</form>
			{/if}

			{#if totpEnabled}
				{#if passkeySupported || hasLocalPassword}
					{@render divider()}
				{/if}
				<form class="space-y-3" onsubmit={submitCode}>
					<Label for="step-up-code">{m.auth_mfa_totp_code()}</Label>
					<InputGroup.Root role={undefined}>
						<InputGroup.Input
							id="step-up-code"
							name="code"
							inputmode="numeric"
							autocomplete="one-time-code"
							placeholder={m.auth_mfa_totp_code_placeholder()}
							bind:value={code}
							disabled={busy}
						/>
					</InputGroup.Root>
					<ArcaneButton
						action="base"
						type="submit"
						class="w-full"
						customLabel={m.auth_mfa_verify_code()}
						disabled={busy || !codeValidation.success}
					/>
					{#if !passkeySupported && !hasLocalPassword}
						<p class="text-xs text-muted-foreground">{m.account_totp_lost()}</p>
					{/if}
				</form>
			{/if}
		</div>
	</Dialog.Content>
</Dialog.Root>
