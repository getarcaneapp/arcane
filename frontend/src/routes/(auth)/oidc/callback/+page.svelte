<script lang="ts">
	import { goto, refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import type { ResolvedPathname } from '$app/types';
	import { createMutation, useQueryClient } from '@tanstack/svelte-query';
	import { onMount } from 'svelte';
	import { toast } from 'svelte-sonner';

	import MFAChallenge from '#lib/components/auth/mfa-challenge.svelte';
	import OidcStatusPanel from '#lib/components/oidc-status-panel.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { mergedSettingsQuery } from '#lib/query/settings.js';
	import { authService } from '#lib/services/auth-service.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import { LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
	import type { AuthenticationResponse, MFAChallenge as MFAChallengeData } from '#lib/types/auth.js';
	import type { User } from '#lib/types/user.js';
	import { getAuthRedirectPath, isInAppPath, normalizeAuthenticationError } from '#lib/utils/auth.js';
	import { getEffectiveLandingPage } from '#lib/utils/navigation.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let error = $state('');
	let mfaChallenge = $state.raw<MFAChallengeData | null>(null);
	let pendingRedirect: ResolvedPathname | null = null;
	let redirectTimer: ReturnType<typeof setTimeout> | undefined;
	let destroyed = false;
	const queryClient = useQueryClient();

	const buildLoginQuery = (errorCode: string, message?: string) =>
		new URLSearchParams({ error: errorCode, ...(message ? { message } : {}) }).toString();

	const getStoredRedirect = () => {
		const storedRedirect = localStorage.getItem('oidc_redirect');
		return isInAppPath(storedRedirect) ? storedRedirect : null;
	};

	type CallbackFailure = {
		code: string;
		userMessage: string;
	};

	function failure(code: string, userMessage: string): CallbackFailure {
		return { code, userMessage };
	}

	async function finalizeAuthentication(user: User, redirectTo: ResolvedPathname | null) {
		await refreshAll();
		const settings = await tryCatch(queryClient.query(mergedSettingsQuery(LOCAL_DOCKER_ENVIRONMENT_ID)));
		if (settings.error !== null) {
			console.warn('Skipping post-login settings fetch:', settings.error);
		} else {
			settingsStore.set(settings.data);
		}
		toast.success(m.auth_login_success());
		const landingUser = page.data['user'] ?? user;
		const landingPage = getEffectiveLandingPage();
		const requestedTarget = redirectTo ?? landingPage;
		const target =
			getAuthRedirectPath(
				requestedTarget,
				landingUser,
				page.data['permissionsManifest'],
				page.data['permissionsManifestLoadFailed'] ?? false,
				landingPage
			) ?? requestedTarget;
		// oxvelte-disable-next-line svelte/no-navigation-without-resolve -- Preserve the resolved auth redirect.
		await goto(target, { replace: true });
	}

	async function completeMFA(response: AuthenticationResponse) {
		const user = await authService.completeAuthentication(response);
		await finalizeAuthentication(user, pendingRedirect);
	}

	const callbackMutation = createMutation(() => ({
		mutationFn: async () => {
			const code = page.url.searchParams.get('code');
			const stateFromUrl = page.url.searchParams.get('state');
			const errorParam = page.url.searchParams.get('error');
			const errorDescription = page.url.searchParams.get('error_description');

			const redirectTo = getStoredRedirect();
			localStorage.removeItem('oidc_redirect');

			if (errorParam) {
				let userMessage = m.auth_oidc_provider_error();
				let redirectCode = 'oidc_provider_error';
				if (errorParam === 'access_denied') {
					userMessage = m.auth_oidc_access_denied();
					redirectCode = 'oidc_access_denied';
				} else if (errorParam === 'invalid_request') {
					userMessage = m.auth_oidc_invalid_request();
					redirectCode = 'oidc_invalid_request';
				}

				throw failure(redirectCode, errorDescription || userMessage);
			}

			if (!code || !stateFromUrl) {
				throw failure('oidc_invalid_response', m.auth_oidc_invalid_response());
			}

			const authResult = await authService.handleCallback(code, stateFromUrl);

			if (!authResult.success) {
				throw failure('oidc_auth_failed', m.auth_oidc_auth_failed());
			}

			if (authResult.status === 'mfa_required') {
				if (!authResult.mfa) {
					throw failure('oidc_mfa_missing', m.auth_oidc_auth_failed());
				}
				return {
					authResult,
					redirectTo
				};
			}

			if (!authResult.user) {
				throw failure('oidc_user_info_missing', m.auth_oidc_user_info_missing());
			}

			return {
				authResult,
				redirectTo
			};
		},
		onSuccess: async ({ authResult, redirectTo }) => {
			if (authResult.status === 'mfa_required' && authResult.mfa) {
				pendingRedirect = redirectTo;
				mfaChallenge = authResult.mfa;
				return;
			}
			const user = await authService.completeAuthentication(authResult);
			await finalizeAuthentication(user, redirectTo);
		},
		onError: (err: unknown) => {
			console.error('OIDC callback error:', err);

			let redirectCode = 'oidc_callback_error';
			let userMessage: string = String(m.auth_oidc_callback_error());

			if (err && typeof err === 'object' && 'code' in err && 'userMessage' in err) {
				redirectCode = String((err as CallbackFailure).code);
				userMessage = String((err as CallbackFailure).userMessage);
			} else {
				const normalized = normalizeAuthenticationError(err, m.auth_oidc_callback_error());
				const unknownError = err as { message?: string };
				if (normalized.kind === 'proxy') {
					userMessage = normalized.message;
					redirectCode = 'proxy_authentication_failed';
				} else if (unknownError?.message?.includes('network') || unknownError?.message?.includes('timeout')) {
					userMessage = String(m.auth_oidc_network_error());
					redirectCode = 'oidc_network_error';
				} else if (normalized.message && !normalized.message.includes('Request failed')) {
					userMessage = normalized.message;
				}
			}

			error = userMessage;
			if (destroyed) return;
			redirectTimer = setTimeout(
				() => goto(resolve(`/(auth)/login/[[mode]]?${buildLoginQuery(redirectCode, userMessage)}`, {})),
				3000
			);
		}
	}));

	const isProcessing = $derived(callbackMutation.isPending);

	onMount(() => {
		callbackMutation.mutate();
		return () => {
			destroyed = true;
			clearTimeout(redirectTimer);
		};
	});
</script>

{#if mfaChallenge}
	<div class="flex min-h-dvh items-center justify-center p-6">
		<div class="w-full max-w-md">
			<MFAChallenge
				challenge={mfaChallenge}
				onComplete={completeMFA}
				onCancel={() => goto(resolve('/(auth)/login/[[mode]]', {}), { replace: true })}
			/>
		</div>
	</div>
{:else}
	<OidcStatusPanel
		busy={isProcessing}
		busyTitle={m.auth_processing_login()}
		busyDescription={m.auth_processing_login_description()}
		{error}
	>
		<p class="text-sm text-muted-foreground">{m.auth_processing_login()}</p>
		<a href={resolve('/(auth)/logout')} class="mt-6 text-xs text-primary-text underline">{m.common_logout()}</a>
	</OidcStatusPanel>
{/if}
