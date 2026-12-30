<script lang="ts">
	import { page } from '$app/state';
	import type {
		MFAStatus,
		PasskeyCapabilities,
		PasskeySummary,
		StepUpGrant,
		TOTPEnrollment
	} from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Spinner } from '@getarcaneapp/ui/spinner';
	import { browserSupportsWebAuthn, startRegistration } from '@simplewebauthn/browser';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import {
		AlertIcon,
		ApiKeyIcon,
		CopyIcon,
		FileTextIcon,
		LockIcon,
		ShieldCheckIcon,
		SuccessIcon,
		UsersIcon
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { getLocale } from '#lib/paraglide/runtime.js';
	import { mfaStatusQuery, passkeyCapabilitiesQuery, passkeysQuery } from '#lib/query/auth.js';
	import { passkeyService } from '#lib/services/passkey-service.js';
	import { userService } from '#lib/services/user-service.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import { parseInstant } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import ChangePasswordDialog from './change-password-dialog.svelte';
	import MFADialog from './mfa-dialog.svelte';
	import OidcProviderIcon from './oidc-provider-icon.svelte';
	import PasskeysDialog from './passkeys-dialog.svelte';
	import StepUpDialog from './step-up-dialog.svelte';
	import TotpSetupDialog from './totp-setup-dialog.svelte';

	const queryClient = useQueryClient();
	const accountQueryOptions = {
		staleTime: 0,
		retry: false,
		refetchOnWindowFocus: false,
		refetchOnReconnect: false
	} as const;
	const passkeysListQuery = createQuery(() => ({ ...passkeysQuery(), ...accountQueryOptions }));
	const capabilitiesQuery = createQuery(() => ({ ...passkeyCapabilitiesQuery(), ...accountQueryOptions }));
	const mfaQuery = createQuery(() => ({ ...mfaStatusQuery(), ...accountQueryOptions }));
	const passkeys = $derived<PasskeySummary[]>(passkeysListQuery.data ?? []);
	const capabilities = $derived<PasskeyCapabilities | null>(capabilitiesQuery.data ?? null);
	const mfaStatus = $derived<MFAStatus | null>(mfaQuery.data ?? null);
	const queries = $derived([passkeysListQuery, capabilitiesQuery, mfaQuery]);
	// These read every query: svelte-query does not report a change to a field that was never read.
	const loading = $derived(queries.map((query) => query.isFetchedAfterMount).includes(false));
	const refreshing = $derived(queries.map((query) => query.isFetching).includes(true));
	const loadError = $derived.by(() => {
		const failed = queries.find((query) => query.isError);
		return failed ? passkeyErrorDescription(failed.error, m.account_passkey_load_failed_description()) : '';
	});
	const passkeySupported = browserSupportsWebAuthn();
	// After a failed request the path says it does not know, instead of showing old data as fact.
	const shownMFA = $derived(mfaQuery.isSuccess ? mfaStatus : null);
	const passkeyWorks = $derived(passkeysListQuery.isSuccess && passkeySupported && passkeys.length > 0);
	const settings = $derived(settingsStore.current);
	const providerName = $derived(settings?.oidcProviderName || m.common_oidc());
	const usesLdap = $derived(Boolean(userStore.current?.ldapId) && settings?.ldapEnabled === true);
	// Only what the server accepts for this account. A leftover password or a provider that is off is not a way in.
	const methods = $derived([
		...(capabilities?.hasOidcFallback ? [{ id: 'provider', name: providerName, phrase: providerName }] : []),
		...(usesLdap ? [{ id: 'ldap', name: m.ldap(), phrase: m.account_your_ldap_password() }] : []),
		...(capabilities?.hasLocalPassword && settings?.authLocalEnabled !== false && !usesLdap
			? [{ id: 'password', name: m.common_password(), phrase: m.account_your_password() }]
			: [])
	]);
	const methodsKnown = $derived(capabilitiesQuery.isSuccess && settings !== null && settings !== undefined);
	const passkeyOnly = $derived(methodsKnown && methods.length === 0);
	const passwordMethod = $derived(methods.find((method) => method.id !== 'provider'));
	const summary = $derived.by(() => {
		if (loading || !shownMFA || !methodsKnown || !passkeysListQuery.isSuccess) return '';
		if (passkeyOnly) return passkeyWorks ? m.account_sign_in_path_passkey_only() : '';
		if (shownMFA.enabled) {
			const list = new Intl.ListFormat(getLocale(), { type: 'disjunction' }).format(
				methods.map((method) => method.phrase)
			);
			return passkeyWorks
				? m.account_sign_in_path_mfa_on_passkey({ methods: list })
				: m.account_sign_in_path_mfa_on({ methods: list });
		}
		if (passwordMethod) return m.account_sign_in_path_mfa_off({ method: passwordMethod.phrase });
		return m.account_sign_in_path_mfa_off_provider({ provider: providerName });
	});
	const autoLoginEnabled = $derived(page.data['autoLoginEnabled'] === true);
	let passkeysOpen = $state(false);
	let passwordOpen = $state(false);
	let signingOutOthers = $state(false);
	let replacingCodes = $state(false);
	let adding = $state(false);
	let editingId = $state<string | null>(null);
	let recoveryCodes = $state.raw<string[]>([]);
	let stepUpOpen = $state(false);
	let mfaDialogOpen = $state(false);
	let totpEnrollment = $state.raw<TOTPEnrollment | null>(null);
	let totpSetupOpen = $state(false);
	let pendingAction: ((token: string) => Promise<void>) | null = null;
	// One step-up covers every management action until the grant expires, so a
	// run of changes (add passkey, enable MFA, regenerate codes) prompts once.
	let grantToken = '';
	let grantExpiresAt: Temporal.Instant | null = null;

	function passkeyErrorDescription(value: unknown, fallback: string): string {
		if (!(value instanceof Error) || !value.message.trim()) return fallback;
		const message = value.message.trim();
		if (
			['authentication failed', 'internal server error', 'invalid or expired authentication attempt'].includes(
				message.toLowerCase()
			)
		) {
			return fallback;
		}
		return message;
	}

	function showPasskeyError(title: string, value: unknown, fallback: string) {
		// The grant may have been the reason the call failed; drop it so the next
		// attempt re-authenticates instead of replaying a dead token.
		clearStepUpGrant();
		toast.error(title, { description: passkeyErrorDescription(value, fallback) });
	}

	function clearStepUpGrant() {
		grantToken = '';
		grantExpiresAt = null;
	}

	function activeStepUpToken(): string {
		// Small margin so a grant does not expire between check and request.
		if (!grantToken || !grantExpiresAt) return '';
		if (Temporal.Instant.compare(grantExpiresAt.subtract({ seconds: 5 }), Temporal.Now.instant()) <= 0) return '';
		return grantToken;
	}

	async function loadAccountData() {
		await Promise.all([passkeysListQuery.refetch(), capabilitiesQuery.refetch(), mfaQuery.refetch()]);
	}

	async function refreshCapabilities(): Promise<PasskeyCapabilities | null> {
		const result = await capabilitiesQuery.refetch();
		return result.data ?? null;
	}

	async function runWithStepUp(action: (token: string) => Promise<void>, confirmPassword = false) {
		const currentCapabilities = capabilities ?? (await refreshCapabilities());
		if (!currentCapabilities) {
			if (passkeys.length === 0 && !mfaStatus?.enabled) {
				await action('');
				return;
			}
			pendingAction = action;
			stepUpOpen = true;
			return;
		}

		if (!currentCapabilities.requiresStepUp && !(confirmPassword && currentCapabilities.hasLocalPassword)) {
			await action('');
			return;
		}

		const token = activeStepUpToken();
		if (token) {
			await action(token);
			return;
		}

		pendingAction = action;
		stepUpOpen = true;
	}

	async function handleStepUpResolved(grant: StepUpGrant) {
		grantToken = grant.token;
		grantExpiresAt = parseInstant(grant.expiresAt);
		const action = pendingAction;
		pendingAction = null;
		if (!action) return;

		const actionResult = await tryCatch(action(grant.token));
		if (actionResult.error !== null) {
			showPasskeyError(
				m.account_passkey_step_up_failed(),
				actionResult.error,
				m.account_passkey_request_failed_description()
			);
		}
	}

	function handleStepUpCancel() {
		pendingAction = null;
	}

	async function registerPasskey(stepUpToken: string) {
		const challenge = await passkeyService.beginRegistration(stepUpToken || undefined);
		const credential = await startRegistration({ optionsJSON: challenge.options });
		const created = await passkeyService.finishRegistration(challenge.ceremonyId, credential);
		queryClient.setQueryData(passkeysQuery().queryKey, (current = []) => [...current, created]);
		toast.success(m.account_passkey_added());
		await loadAccountData();
	}

	async function addPasskey() {
		await runWithStepUp(async (stepUpToken) => {
			adding = true;
			try {
				const registered = await tryCatch(registerPasskey(stepUpToken));
				if (
					registered.error !== null &&
					!(registered.error instanceof Error && registered.error.name === 'NotAllowedError')
				) {
					showPasskeyError(
						m.account_passkey_add_failed(),
						registered.error,
						m.account_passkey_add_failed_description()
					);
				}
			} finally {
				adding = false;
			}
		});
	}

	async function renamePasskey(passkey: PasskeySummary, name: string) {
		await runWithStepUp(async (stepUpToken) => {
			const renameResult = await tryCatch(passkeyService.rename(passkey.id, name, stepUpToken));
			if (renameResult.error !== null) {
				showPasskeyError(
					m.account_passkey_rename_failed(),
					renameResult.error,
					m.account_passkey_request_failed_description()
				);
				return;
			}
			const updated = renameResult.data;
			queryClient.setQueryData(passkeysQuery().queryKey, (current = []) =>
				current.map((item) => (item.id === updated.id ? updated : item))
			);
			editingId = null;
			toast.success(m.account_passkey_renamed());
		});
	}

	function confirmDelete(passkey: PasskeySummary) {
		openConfirmDialog({
			title: m.account_passkey_delete_title(),
			message: m.account_passkey_delete_description({ name: passkey.name }),
			confirm: {
				label: m.account_passkey_delete(),
				destructive: true,
				action: () => {
					void runWithStepUp(async (stepUpToken) => {
						const deleted = await tryCatch(passkeyService.deleteMine(passkey.id, stepUpToken));
						if (deleted.error !== null) {
							showPasskeyError(
								m.account_passkey_delete_failed(),
								deleted.error,
								m.account_passkey_request_failed_description()
							);
							return;
						}
						queryClient.setQueryData(passkeysQuery().queryKey, (current = []) =>
							current.filter((item) => item.id !== passkey.id)
						);
						toast.success(m.account_passkey_deleted());
						const reloaded = await tryCatch(loadAccountData());
						if (reloaded.error !== null) {
							showPasskeyError(
								m.account_passkey_delete_failed(),
								reloaded.error,
								m.account_passkey_request_failed_description()
							);
						}
					});
				}
			}
		});
	}

	async function enableMFA() {
		await runWithStepUp(async (stepUpToken) => {
			const generated = await tryCatch(passkeyService.enableMFA(stepUpToken));
			if (generated.error !== null) {
				showPasskeyError(
					m.account_passkey_mfa_enable_failed(),
					generated.error,
					m.account_passkey_request_failed_description()
				);
				return;
			}
			recoveryCodes = generated.data.codes;
			toast.success(m.account_passkey_mfa_enabled());
			const reloaded = await tryCatch(loadAccountData());
			if (reloaded.error !== null) {
				showPasskeyError(
					m.account_passkey_mfa_enable_failed(),
					reloaded.error,
					m.account_passkey_request_failed_description()
				);
			}
		});
	}

	async function disableMFA() {
		await runWithStepUp(async (stepUpToken) => {
			const disabled = await tryCatch(passkeyService.disableMFA(stepUpToken));
			if (disabled.error !== null) {
				showPasskeyError(
					m.account_passkey_mfa_disable_failed(),
					disabled.error,
					m.account_passkey_request_failed_description()
				);
				return;
			}
			recoveryCodes = [];
			toast.success(m.account_passkey_mfa_disabled());
			const reloaded = await tryCatch(loadAccountData());
			if (reloaded.error !== null) {
				showPasskeyError(
					m.account_passkey_mfa_disable_failed(),
					reloaded.error,
					m.account_passkey_request_failed_description()
				);
			}
		});
	}

	async function regenerateRecoveryCodes() {
		await runWithStepUp(async (stepUpToken) => {
			replacingCodes = true;
			const generated = await tryCatch(passkeyService.regenerateRecoveryCodes(stepUpToken));
			replacingCodes = false;
			if (generated.error !== null) {
				showPasskeyError(
					m.account_passkey_mfa_regenerate_failed(),
					generated.error,
					m.account_passkey_request_failed_description()
				);
				return;
			}
			recoveryCodes = generated.data.codes;
			const reloaded = await tryCatch(loadAccountData());
			if (reloaded.error !== null) {
				showPasskeyError(
					m.account_passkey_mfa_regenerate_failed(),
					reloaded.error,
					m.account_passkey_request_failed_description()
				);
			}
		});
	}

	function confirmReplaceRecoveryCodes() {
		openConfirmDialog({
			title: m.account_recovery_codes_replace(),
			message: m.account_recovery_codes_replace_description(),
			confirm: {
				label: m.replace(),
				destructive: true,
				action: () => void regenerateRecoveryCodes()
			}
		});
	}

	async function addTotp() {
		await runWithStepUp(async (stepUpToken) => {
			const begun = await tryCatch(passkeyService.beginTOTPEnrollment(stepUpToken));
			if (begun.error !== null) {
				showPasskeyError(m.account_totp_add_failed(), begun.error, m.account_passkey_request_failed_description());
				return;
			}
			totpEnrollment = begun.data;
			totpSetupOpen = true;
		}, true);
	}

	function handleTotpEnrolled(codes: string[]) {
		totpSetupOpen = false;
		if (codes.length > 0) recoveryCodes = codes;
		toast.success(m.account_totp_added());
		void loadAccountData();
	}

	function confirmRemoveTotp() {
		// The last second factor can only go together with MFA itself.
		if (mfaStatus?.passkeyCount === 0) {
			mfaDialogOpen = true;
			return;
		}
		openConfirmDialog({
			title: m.account_totp_remove(),
			message: m.account_totp_remove_description(),
			confirm: {
				label: m.common_remove(),
				destructive: true,
				action: () => {
					void runWithStepUp(async (stepUpToken) => {
						const removed = await tryCatch(passkeyService.removeTOTP(stepUpToken));
						if (removed.error !== null) {
							showPasskeyError(
								m.account_totp_remove_failed(),
								removed.error,
								m.account_passkey_request_failed_description()
							);
							return;
						}
						toast.success(m.account_totp_removed());
						await loadAccountData();
					});
				}
			}
		});
	}

	async function copyRecoveryCodes() {
		const copyResult = await tryCatch(
			Promise.resolve().then(() => navigator.clipboard.writeText(recoveryCodes.join('\n')))
		);
		if (copyResult.error !== null) {
			toast.error(m.common_copy_failed());
			return;
		}
		toast.success(m.account_passkey_mfa_codes_copied());
	}

	function dismissRecoveryCodes() {
		recoveryCodes = [];
	}

	async function signOutOthers() {
		if (signingOutOthers) return;
		signingOutOthers = true;
		try {
			const signedOut = await tryCatch(userService.logoutAllOtherSessions());
			if (signedOut.error !== null) {
				toast.error(signedOut.error.message || m.common_action_failed());
				return;
			}
			toast.success(m.account_sessions_signed_out());
		} finally {
			signingOutOthers = false;
		}
	}
</script>

{#snippet passkeyCard()}
	<div
		class={[
			'min-w-0 rounded-xl border px-3.5 py-3 @2xl:col-start-1 @2xl:row-start-2',
			passkeyWorks ? 'border-primary inset-ring inset-ring-primary' : 'border-dashed'
		]}
	>
		<h3 class="flex items-center gap-2 text-sm font-semibold">
			<ApiKeyIcon class={['size-4.5 shrink-0', passkeyWorks ? 'text-primary-text' : 'text-muted-foreground']} />
			{m.common_passkey()}
		</h3>
		{#if !passkeysListQuery.isSuccess}
			<p class="mt-1 text-xs-plus text-muted-foreground">{m.common_unknown()}</p>
		{:else}
			{#if passkeys.length > 0}
				<p class="mt-1 line-clamp-2 text-xs-plus break-words text-muted-foreground">
					{passkeys.map((passkey) => passkey.name).join(', ')}
				</p>
			{/if}
			{#if !passkeySupported}
				<p class="mt-1 text-xs-plus text-pretty text-muted-foreground">{m.account_passkey_unsupported()}</p>
			{:else if passkeys.length === 0}
				<p class="mt-1 text-xs-plus text-pretty text-muted-foreground">{m.account_passkeys_description()}</p>
				<ArcaneButton
					action="create"
					tone="outline"
					size="sm"
					class="mt-2.5"
					customLabel={m.account_passkey_add()}
					loading={adding}
					disabled={adding}
					onclick={() => void addPasskey()}
				/>
			{/if}
			{#if passkeys.length > 0}
				<ArcaneButton
					action="base"
					size="sm"
					class="mt-2.5"
					customLabel={m.manage()}
					aria-label={m.account_passkeys_manage()}
					onclick={() => {
						editingId = null;
						passkeysOpen = true;
					}}
				/>
			{/if}
		{/if}
	</div>
{/snippet}

{#snippet methodsCard()}
	<div class="mt-3.5 min-w-0 rounded-xl border px-3.5 py-3 @2xl:col-start-1 @2xl:row-start-3 @2xl:self-center">
		{#if !methodsKnown}
			<h3 class="text-sm font-semibold">{m.common_unknown()}</h3>
		{:else}
			{const several = $derived(methods.length > 1)}
			<ul class={several ? '-my-1 divide-y' : ''}>
				{#each methods as method (method.id)}
					<li class={several ? 'flex items-center gap-2 py-2' : ''}>
						<div class="min-w-0 flex-1">
							<h3 class="flex items-center gap-2 text-sm font-semibold">
								{#if method.id === 'provider'}
									<OidcProviderIcon logoUrl={settings?.oidcProviderLogoUrl} class="size-4.5 shrink-0" />
								{:else if method.id === 'ldap'}
									<UsersIcon class="size-4.5 shrink-0" />
								{:else}
									<LockIcon class="size-4.5 shrink-0" />
								{/if}
								<span class="line-clamp-2 min-w-0 break-words">{method.name}</span>
							</h3>
							{#if shownMFA}
								<p class="mt-1 text-xs-plus text-muted-foreground">
									{#if shownMFA.enabled}
										{m.account_second_step_needed()}
									{:else if method.id === 'provider'}
										{m.account_second_step_not_asked()}
									{:else}
										{m.account_second_step_not_needed()}
									{/if}
								</p>
							{/if}
						</div>
						{#if method.id === 'password'}
							<ArcaneButton
								action="base"
								size="sm"
								class={several ? '' : 'mt-2.5'}
								customLabel={m.account_change()}
								aria-label={m.first_login_submit()}
								onclick={() => (passwordOpen = true)}
							/>
						{/if}
					</li>
				{/each}
			</ul>
		{/if}
	</div>
{/snippet}

{#snippet secondStepCard()}
	<div
		class={[
			'min-w-0 rounded-xl border px-3.5 py-3 @2xl:col-start-3 @2xl:row-start-3 @2xl:mt-3.5 @2xl:self-center',
			!shownMFA?.enabled && 'border-dashed'
		]}
	>
		{#if !shownMFA}
			<h3 class="text-sm font-semibold">{m.account_second_step()}</h3>
			<p class="mt-1 text-xs-plus text-muted-foreground">{m.common_unknown()}</p>
		{:else if shownMFA.enabled}
			<h3 class="sr-only">{m.account_second_step()}</h3>
			<ul class="-my-1 divide-y text-sm font-medium">
				<li class="flex min-h-11 items-center gap-2 py-1">
					<ShieldCheckIcon class="size-4.5 shrink-0 text-muted-foreground" />
					<span class="min-w-0 flex-1">{m.account_totp_title()}</span>
					{#if shownMFA.totpEnabled}
						<ArcaneButton
							action="remove"
							tone="ghost"
							size="sm"
							icon={null}
							class="-mr-2 text-muted-foreground! hover:text-destructive!"
							aria-label={m.account_totp_remove()}
							onclick={confirmRemoveTotp}
						/>
					{:else}
						<ArcaneButton
							action="base"
							tone="ghost"
							size="sm"
							class="-mr-2 text-muted-foreground! hover:text-foreground!"
							customLabel={m.common_add()}
							aria-label={m.account_totp_add()}
							onclick={() => void addTotp()}
						/>
					{/if}
				</li>
				{#if passkeyWorks}
					<li class="flex min-h-11 items-center gap-2 py-1">
						<ApiKeyIcon class="size-4.5 shrink-0 text-muted-foreground" />
						{m.common_passkey()}
					</li>
				{/if}
				<li class="flex min-h-11 items-center gap-2 py-1">
					<FileTextIcon class="size-4.5 shrink-0 text-muted-foreground" />
					<div class="min-w-0 flex-1 leading-tight">
						{m.account_passkey_mfa_recovery_codes()}
						<div class="text-xs font-normal text-muted-foreground">
							{m.account_recovery_codes_left({ count: shownMFA.recoveryCodesRemaining })}
						</div>
					</div>
					<ArcaneButton
						action="base"
						tone="ghost"
						size="sm"
						class="-mr-2 text-muted-foreground! hover:text-foreground!"
						customLabel={m.replace()}
						aria-label={m.account_recovery_codes_replace()}
						loading={replacingCodes}
						disabled={replacingCodes}
						onclick={confirmReplaceRecoveryCodes}
					/>
				</li>
			</ul>
		{:else}
			<h3 class="text-sm font-semibold">
				{passwordMethod ? m.account_second_step_none() : m.account_second_step_none_in_arcane()}
			</h3>
			<p class="mt-1 text-xs-plus text-pretty text-muted-foreground">{m.account_totp_description()}</p>
			<div class="mt-2.5 flex flex-wrap gap-2">
				<ArcaneButton
					action="create"
					tone={passwordMethod ? 'outline-primary' : 'outline'}
					size="sm"
					class="h-auto min-h-8 max-w-full py-1.5 whitespace-normal"
					customLabel={m.account_totp_add()}
					onclick={() => void addTotp()}
				/>
				{#if passkeys.length > 0}
					<ArcaneButton
						action="base"
						size="sm"
						class="h-auto min-h-8 max-w-full py-1.5 whitespace-normal"
						customLabel={m.account_passkey_mfa_enable()}
						onclick={() => (mfaDialogOpen = true)}
					/>
				{/if}
			</div>
		{/if}
	</div>
{/snippet}

<section class="space-y-5">
	<div>
		<h2 class="text-base font-semibold sm:text-lg">{m.account_sign_in_path_title()}</h2>
		{#if summary}
			<p class="mt-1 max-w-prose text-xs text-pretty break-words text-muted-foreground sm:text-sm">{summary}</p>
		{/if}
	</div>

	{#if recoveryCodes.length > 0}
		<Alert.Root variant="primary-subtle">
			<AlertIcon class="size-4 text-primary" />
			<Alert.Title level={3}>{m.account_passkey_mfa_recovery_codes()}</Alert.Title>
			<Alert.Description>
				<p>{m.account_passkey_mfa_recovery_codes_description()}</p>
				<p class="mt-2 font-medium">{m.account_passkey_mfa_codes_warning()}</p>
				<ul class="mt-3 grid gap-1 rounded-xl border bg-background p-3 font-mono text-xs leading-6 sm:grid-cols-2">
					{#each recoveryCodes as code (code)}
						<li>{code}</li>
					{/each}
				</ul>
				<div class="mt-3 flex flex-wrap justify-end gap-2">
					<!-- Browsers block clipboard access over plain HTTP. -->
					{#if window.isSecureContext}
						<ArcaneButton
							action="base"
							tone="outline"
							customLabel={m.account_passkey_mfa_copy_codes()}
							icon={CopyIcon}
							onclick={() => void copyRecoveryCodes()}
						/>
					{/if}
					<ArcaneButton
						action="cancel"
						tone="ghost"
						customLabel={m.common_ive_saved_it()}
						onclick={dismissRecoveryCodes}
					/>
				</div>
			</Alert.Description>
		</Alert.Root>
	{/if}

	{#if loadError}
		<Alert.Root variant="destructive">
			<AlertIcon class="size-4" />
			<Alert.Title level={3}>{m.account_passkey_load_failed()}</Alert.Title>
			<Alert.Description>
				<div class="space-y-3">
					<p>{loadError}</p>
					<ArcaneButton
						action="refresh"
						tone="outline"
						customLabel={m.common_retry()}
						onclick={() => void loadAccountData()}
					/>
				</div>
			</Alert.Description>
		</Alert.Root>
	{/if}

	{#if loading}
		<div class="flex items-center justify-center gap-2 p-6 text-sm text-muted-foreground">
			<Spinner />
			{m.common_loading()}
		</div>
	{:else}
		{const line = $derived(passkeyWorks ? 'border-primary' : 'border-border')}
		<div class={['@container transition-opacity', refreshing && 'opacity-60']} aria-busy={refreshing}>
			<div class="@2xl:grid @2xl:grid-cols-sign-in-path">
				{#if !passkeyOnly}
					<!-- These captions repeat what the cards say, so screen readers skip them. -->
					<div aria-hidden="true" class="hidden pb-2 text-xs-plus font-medium text-muted-foreground @2xl:block">
						{m.account_sign_in_path_first()}
					</div>
					<div
						aria-hidden="true"
						class="hidden pb-2 text-xs-plus font-medium text-muted-foreground @2xl:col-start-3 @2xl:block"
					>
						{m.account_sign_in_path_then()}
					</div>
				{/if}

				{@render passkeyCard()}
				<div
					class={[
						'@2xl:col-start-2 @2xl:row-start-2 @2xl:flex @2xl:items-center @2xl:gap-2.5',
						passkeyOnly ? '@2xl:col-span-3' : '@2xl:col-span-2',
						passkeyWorks && 'mb-6 ml-5.5 border-l-2 border-primary pt-2 pb-1 pl-3.5 @2xl:m-0 @2xl:border-l-0 @2xl:p-0'
					]}
				>
					<div
						aria-hidden="true"
						class={['hidden flex-1 border-t-2 @2xl:block', line, !passkeyWorks && 'border-dashed']}
					></div>
					{#if passkeyWorks}
						<p class="text-xs-plus font-medium text-primary-text">{m.account_sign_in_path_nothing_else()}</p>
						<div aria-hidden="true" class="hidden flex-1 border-t-2 border-primary @2xl:block"></div>
					{/if}
				</div>

				{#if !passkeyOnly}
					<div aria-hidden="true" class="relative hidden @2xl:col-start-4 @2xl:row-start-2 @2xl:block">
						<div
							class={[
								'absolute inset-x-0 top-1/2 bottom-0 -mt-px rounded-tr-xl border-t-2 border-r-2',
								line,
								!passkeyWorks && 'border-dashed'
							]}
						></div>
					</div>

					{@render methodsCard()}
					<div
						aria-hidden="true"
						class="ml-5.5 h-4.5 border-l-2 @2xl:col-start-2 @2xl:row-start-3 @2xl:mt-3.5 @2xl:ml-0 @2xl:h-auto @2xl:self-center @2xl:border-t-2 @2xl:border-l-0"
					></div>
					{@render secondStepCard()}
					<div aria-hidden="true" class="relative hidden @2xl:col-start-4 @2xl:row-start-3 @2xl:mt-3.5 @2xl:block">
						<div class="absolute inset-x-0 -top-3.5 bottom-1/2 -mb-px rounded-br-xl border-r-2 border-b-2"></div>
					</div>
				{/if}

				<div class="mt-3 @2xl:col-start-5 @2xl:row-span-2 @2xl:row-start-2 @2xl:mt-0 @2xl:grid @2xl:grid-rows-subgrid">
					<h3
						class={[
							'flex h-10 items-center gap-2 text-sm font-semibold',
							passkeyOnly ? '@2xl:self-center' : '@2xl:self-end'
						]}
					>
						<span aria-hidden="true" class={['hidden w-2.5 shrink-0 border-t-2 @2xl:block', line]}></span>
						<SuccessIcon class="size-4.5 shrink-0 text-primary-text" />
						{m.account_sign_in_path_signed_in()}
					</h3>
					{#if !autoLoginEnabled}
						<ArcaneButton
							action="base"
							size="sm"
							class={[
								'h-auto min-h-8 py-1.5 text-left whitespace-normal @2xl:ml-4.5 @2xl:self-start',
								passkeyOnly && '@2xl:-mt-7'
							]}
							customLabel={m.account_signout_other()}
							loading={signingOutOthers}
							disabled={signingOutOthers}
							onclick={() => void signOutOthers()}
						/>
					{/if}
				</div>
			</div>
			{#if shownMFA?.enabled}
				<div class="mt-3 flex justify-end">
					<ArcaneButton
						action="remove"
						tone="ghost"
						size="sm"
						icon={null}
						class="text-muted-foreground! hover:text-destructive!"
						customLabel={m.account_passkey_mfa_disable()}
						onclick={() => (mfaDialogOpen = true)}
					/>
				</div>
			{/if}
		</div>
	{/if}
</section>

<PasskeysDialog
	bind:open={passkeysOpen}
	bind:editingId
	{passkeys}
	{passkeySupported}
	onlyWayIn={passkeyOnly && passkeys.length === 1}
	{adding}
	onAdd={() => void addPasskey()}
	onRename={(passkey, name) => void renamePasskey(passkey, name)}
	onDelete={confirmDelete}
/>
<ChangePasswordDialog bind:open={passwordOpen} />

{#if mfaStatus}
	<MFADialog
		bind:open={mfaDialogOpen}
		enabled={mfaStatus.enabled}
		totpEnabled={mfaStatus.totpEnabled}
		onEnable={() => void enableMFA()}
		onDisable={() => void disableMFA()}
	/>
{/if}

{#if totpEnrollment}
	<TotpSetupDialog bind:open={totpSetupOpen} enrollment={totpEnrollment} onEnrolled={handleTotpEnrolled} />
{/if}

<StepUpDialog
	bind:open={stepUpOpen}
	passkeySupported={passkeySupported && passkeys.length > 0}
	hasLocalPassword={capabilities?.hasLocalPassword ?? false}
	totpEnabled={mfaStatus?.totpEnabled ?? false}
	onResolved={handleStepUpResolved}
	onCancel={handleStepUpCancel}
/>
