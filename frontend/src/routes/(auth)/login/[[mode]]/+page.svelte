<script lang="ts">
	import { goto, refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import {
		browserSupportsWebAuthn,
		startAuthentication,
		type PublicKeyCredentialRequestOptionsJSON
	} from '@simplewebauthn/browser';
	import { createMutation, useQueryClient } from '@tanstack/svelte-query';
	import { mode } from 'mode-watcher';
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import AuthAmbient from '#lib/components/auth/auth-ambient.svelte';
	import MFAChallenge from '#lib/components/auth/mfa-challenge.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import * as Card from '#lib/components/ui/card/index.js';
	import * as InputGroup from '#lib/components/ui/input-group/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { AlertIcon, ApiKeyIcon, LockIcon, UserIcon, GithubIcon, OpenIdIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { authService, MFARequiredError } from '#lib/services/auth-service.js';
	import { passkeyService } from '#lib/services/passkey-service.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import type { AuthenticationResponse, AuthLogin, MFAChallenge as MFAChallengeData } from '#lib/types/auth.js';
	import { cn } from '#lib/utils.js';
	import { normalizeAuthenticationError } from '#lib/utils/auth.js';
	import { logoBranding } from '#lib/utils/branding.js';
	import { getApplicationLogo } from '#lib/utils/docker.js';
	import { getEffectiveLandingPage } from '#lib/utils/navigation.js';
	import { resolveLogoColor } from '#lib/utils/theme.svelte.js';

	import type { PageProps } from './$types';

	let { data }: PageProps = $props();

	let error = $state<string | null>(null);
	// Both are matched exactly as typed, so neither is trimmed. Not a createForm, which trims every value.
	const loginSchema = z.object({
		username: z.string().min(1, { error: () => m.common_field_required({ field: m.username_or_email() }) }),
		password: z.string().min(1, { error: () => m.common_field_required({ field: m.common_password() }) })
	});
	let credentials = $state<AuthLogin>({ username: '', password: '' });
	let showFieldErrors = $state(false);
	const validation = $derived(loginSchema.safeParse(credentials));
	const fieldErrors = $derived(
		showFieldErrors && validation.error ? z.flattenError(validation.error).fieldErrors : undefined
	);
	let mfaChallenge = $state.raw<MFAChallengeData | null>(null);
	const showPasskeyLoginButton = $derived(browserSupportsWebAuthn() && data.passkeyLoginAvailable === true);
	const queryClient = useQueryClient();

	const logoColor = $derived(resolveLogoColor(mode.current === 'dark'));
	const animationsEnabled = $derived(userStore.current?.preferences?.animationsEnabled ?? true);
	const branding = $derived(logoBranding());
	const markUrl = $derived(
		getApplicationLogo(false, logoColor, logoColor, {
			animated: animationsEnabled,
			...branding
		})
	);

	const oidcEnabledBySettings = $derived(data.settings?.oidcEnabled === true);
	const showOidcLoginButton = $derived(oidcEnabledBySettings);

	const localAuthEnabledBySettings = $derived(data.settings?.authLocalEnabled !== false);
	const showLocalLoginForm = $derived(localAuthEnabledBySettings || data.settings?.ldapEnabled === true);

	const oidcProviderName = $derived(data.settings?.oidcProviderName || '');
	const oidcProviderLogoUrl = $derived(data.settings?.oidcProviderLogoUrl || '');
	const oidcButtonLabel = $derived(oidcProviderName || m.common_oidc());

	// Only an explicit redirect goes to OIDC so the saved landing preference still wins.
	function startOidcLogin() {
		if (!data.redirectTo) return goto(resolve('/(auth)/oidc/login'));
		return goto(resolve(`/(auth)/oidc/login?redirect=${encodeURIComponent(data.redirectTo)}`));
	}

	async function finishLogin() {
		await queryClient.invalidateQueries({ queryKey: queryKeys.auth.all });
		// oxvelte-disable-next-line svelte/no-navigation-without-resolve -- Both destinations are already resolved.
		await goto(data.redirectTo ?? getEffectiveLandingPage(), { replace: true });
	}

	const oidcLoginMutation = createMutation(() => ({
		mutationFn: async () => {
			error = null;
			await startOidcLogin();
		}
	}));

	const loginMutation = createMutation(() => ({
		mutationFn: (login: AuthLogin) => authService.login(login),
		onSuccess: async (user) => {
			await userStore.setUser(user);
			await finishLogin();
		},
		onError: (err) => {
			if (err instanceof MFARequiredError) {
				mfaChallenge = err.challenge;
				error = null;
				return;
			}
			error = normalizeAuthenticationError(err, m.auth_unexpected_error()).message;
		}
	}));

	const passkeyLoginMutation = createMutation(() => ({
		mutationFn: async (): Promise<AuthenticationResponse> => {
			const challenge = await passkeyService.beginLogin();
			const credential = await startAuthentication({
				optionsJSON: challenge.options as unknown as PublicKeyCredentialRequestOptionsJSON
			});
			return passkeyService.finishLogin(challenge.ceremonyId, credential);
		},
		onSuccess: async (response) => {
			if (response.status === 'mfa_required' && response.mfa) {
				mfaChallenge = response.mfa;
				return;
			}
			await completeAuthentication(response);
		},
		onError: (err) => {
			if (err instanceof Error && err.name === 'NotAllowedError') {
				error = m.auth_passkey_cancelled();
				return;
			}
			error = normalizeAuthenticationError(err, m.auth_passkey_failed()).message;
		}
	}));

	const isLocalLoading = $derived(loginMutation.isPending);
	const isOidcLoading = $derived(oidcLoginMutation.isPending);
	const isPasskeyLoading = $derived(passkeyLoginMutation.isPending);
	const isAnyLoading = $derived(isLocalLoading || isOidcLoading || isPasskeyLoading);

	function handleOidcLogin() {
		oidcLoginMutation.mutate(undefined, {
			onError: () => {
				void startOidcLogin();
			}
		});
	}

	function handleLogin(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
		event.preventDefault();

		error = null;
		showFieldErrors = !validation.success;
		if (!validation.success) {
			event.currentTarget.querySelector<HTMLInputElement>(`#${String(validation.error.issues[0]?.path[0])}`)?.focus();
			return;
		}

		loginMutation.mutate(validation.data);
	}

	async function completeAuthentication(response: AuthenticationResponse) {
		await authService.completeAuthentication(response);
		await refreshAll();
		await finishLogin();
	}

	const showProviderRow = $derived(showOidcLoginButton || showPasskeyLoginButton);
	const showDivider = $derived(showProviderRow && showLocalLoginForm);
</script>

<svelte:head>
	<title>{m.layout_title()}</title>
</svelte:head>

<AuthAmbient />

<div class="relative z-(--arcane-z-raised) flex min-h-dvh items-center justify-center p-6">
	<div class="w-full max-w-sm md:max-w-3xl">
		<Card.Root variant="glass">
			<div
				class={cn(
					'pointer-events-none border-beam absolute inset-0 z-1 rounded-xl',
					animationsEnabled && 'animate-border-beam'
				)}
			></div>
			<div class="grid md:grid-cols-2">
				<div class="p-6 md:p-8">
					<div class="mb-7 flex flex-col items-start text-left">
						<img
							class={cn('mb-4 object-contain md:hidden', branding.development ? 'size-14' : 'size-10')}
							src={markUrl}
							alt={m.layout_title()}
						/>
						<h1 class="text-2xl font-semibold tracking-tight">
							{m.auth_signin_button()}
						</h1>
						<p class="mt-1.5 text-sm text-balance text-muted-foreground">
							{m.auth_login_subtitle()}
						</p>
					</div>

					<div class="space-y-4">
						{#if data.error}
							<Alert.Root variant="destructive">
								<AlertIcon class="size-4" />
								<Alert.Title>{m.auth_login_problem_title()}</Alert.Title>
								<Alert.Description>
									{#if data.errorMessage}
										{data.errorMessage}
									{:else if data.error === 'oidc_invalid_response'}
										{m.auth_oidc_invalid_response()}
									{:else if data.error === 'oidc_misconfigured'}
										{m.auth_oidc_misconfigured()}
									{:else if data.error === 'oidc_userinfo_failed'}
										{m.auth_oidc_userinfo_failed()}
									{:else if data.error === 'oidc_missing_sub'}
										{m.auth_oidc_missing_sub()}
									{:else if data.error === 'oidc_email_collision'}
										{m.auth_oidc_email_collision()}
									{:else if data.error === 'oidc_token_error'}
										{m.auth_oidc_token_error()}
									{:else if data.error === 'user_processing_failed'}
										{m.auth_user_processing_failed()}
									{:else if data.error === 'oidc_init_failed'}
										{m.auth_oidc_init_failed()}
									{:else if data.error === 'oidc_url_generation_failed'}
										{m.auth_oidc_url_generation_failed()}
									{:else if data.error === 'oidc_network_error'}
										{m.auth_oidc_network_error()}
									{:else}
										{m.auth_unexpected_error()}
									{/if}
								</Alert.Description>
							</Alert.Root>
						{/if}

						{#if data.errorMessage && !data.error}
							<Alert.Root
								variant="destructive"
								icon={AlertIcon}
								heading={m.auth_login_problem_title()}
								description={data.errorMessage}
							/>
						{/if}

						{#if error}
							<Alert.Root variant="destructive" icon={AlertIcon} heading={m.auth_failed_title()} description={error} />
						{/if}

						{#if mfaChallenge}
							<MFAChallenge
								challenge={mfaChallenge}
								onComplete={completeAuthentication}
								onCancel={() => {
									mfaChallenge = null;
									error = null;
								}}
							/>
						{:else}
							{#if !showLocalLoginForm && !showOidcLoginButton && !showPasskeyLoginButton}
								<Alert.Root
									variant="destructive"
									icon={AlertIcon}
									heading={m.auth_no_login_methods_title()}
									description={m.auth_no_login_methods_description()}
								/>
							{/if}

							{#if showLocalLoginForm}
								<form
									id="login-form"
									name="login"
									action=""
									method="post"
									onsubmit={handleLogin}
									class="space-y-4"
									autocomplete="on"
									novalidate
								>
									<div class="space-y-2">
										<Label for="username">{m.username_or_email()}</Label>
										<InputGroup.Root role={undefined}>
											<InputGroup.Addon role={undefined}>
												<UserIcon />
											</InputGroup.Addon>
											<InputGroup.Input
												id="username"
												name="username"
												type="text"
												autocomplete="username"
												aria-label={m.username_or_email()}
												required
												bind:value={credentials.username}
												placeholder={m.auth_username_placeholder()}
												disabled={isAnyLoading}
												aria-invalid={!!fieldErrors?.username}
												aria-describedby={fieldErrors?.username ? 'username-error' : undefined}
											/>
										</InputGroup.Root>
										{#if fieldErrors?.username}
											<p id="username-error" class="text-xs font-medium text-destructive">{fieldErrors.username[0]}</p>
										{/if}
									</div>
									<div class="space-y-2">
										<Label for="password">{m.common_password()}</Label>
										<InputGroup.Root role={undefined}>
											<InputGroup.Addon role={undefined}>
												<LockIcon />
											</InputGroup.Addon>
											<InputGroup.Input
												id="password"
												name="password"
												type="password"
												autocomplete="current-password"
												aria-label={m.common_password()}
												required
												bind:value={credentials.password}
												placeholder={m.auth_password_placeholder()}
												disabled={isAnyLoading}
												aria-invalid={!!fieldErrors?.password}
												aria-describedby={fieldErrors?.password ? 'password-error' : undefined}
											/>
										</InputGroup.Root>
										{#if fieldErrors?.password}
											<p id="password-error" class="text-xs font-medium text-destructive">{fieldErrors.password[0]}</p>
										{/if}
									</div>
									<ArcaneButton
										type="submit"
										action="login"
										loading={isLocalLoading}
										disabled={isAnyLoading}
										hoverEffect="none"
									/>
								</form>
							{/if}

							{#if showDivider}
								<div class="flex items-center gap-3 py-1 text-xs text-muted-foreground">
									<div class="h-px flex-1 bg-border/60"></div>
									<span>{m.auth_or_continue()}</span>
									<div class="h-px flex-1 bg-border/60"></div>
								</div>
							{/if}

							{#if showProviderRow}
								<div class="flex flex-wrap items-center gap-2">
									{#if showOidcLoginButton}
										<ArcaneButton
											action="oidc_login"
											hoverEffect="none"
											class="min-w-0 flex-1"
											onclick={() => handleOidcLogin()}
											loading={isOidcLoading}
											disabled={isAnyLoading}
											icon={null}
											customLabel=""
										>
											{#if oidcProviderLogoUrl}
												<img src={oidcProviderLogoUrl} alt="" class="size-4 object-contain" />
											{:else}
												<OpenIdIcon class="size-4" />
											{/if}
											<span class="truncate">{oidcButtonLabel}</span>
										</ArcaneButton>
									{/if}

									{#if showPasskeyLoginButton}
										<ArcaneButton
											action="login"
											tone="outline"
											icon={ApiKeyIcon}
											customLabel={m.common_passkey()}
											hoverEffect="none"
											class="min-w-0 flex-1"
											loading={isPasskeyLoading}
											disabled={isAnyLoading}
											onclick={() => {
												error = null;
												passkeyLoginMutation.mutate();
											}}
										/>
									{/if}
								</div>
							{/if}
						{/if}
					</div>
				</div>

				<div
					class="relative hidden flex-col items-center justify-center gap-3 border-l border-border/60 bg-muted/20 md:flex"
				>
					<img class="size-32 object-contain" src={markUrl} alt={m.layout_title()} />
					{#if data.versionInformation?.displayVersion}
						<span class="font-mono text-xs text-muted-foreground">{data.versionInformation.displayVersion}</span>
					{/if}
				</div>
			</div>
		</Card.Root>

		<div class="mt-6 flex justify-center">
			<a
				href="https://github.com/getarcaneapp/arcane"
				target="_blank"
				rel="noopener noreferrer"
				class="inline-flex items-center gap-1.5 text-xs text-muted-foreground transition-colors hover:text-foreground"
			>
				<GithubIcon class="size-3.5" />
				{m.common_view_on_github()}
			</a>
		</div>
	</div>
</div>
