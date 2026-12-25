import { browser } from '$app/env';
import { resolve } from '$app/paths';
import { error as httpError, redirect } from '@sveltejs/kit';

import { passkeyService } from '#lib/services/passkey-service.js';
import { isInAppPath } from '#lib/utils/auth.js';
import { getEffectiveLandingPage } from '#lib/utils/navigation.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import type { PageLoad } from './$types';

export const load: PageLoad = async ({ parent, url, params }) => {
	if (params.mode !== undefined && params.mode !== 'backup') {
		httpError(404);
	}

	const passkeyAvailabilityRequest = tryCatch(passkeyService.getLoginAvailability());
	const data = await parent();

	// Only an explicit `redirect` param produces a target here. The account-level
	// landing page is a per-user preference, so it can only be resolved once the
	// user is signed in — the post-login handlers fall back to it themselves.
	const rawRedirect = url.searchParams.get('redirect');
	// Guard against open redirects — only allow same-origin relative paths
	const redirectTo = isInAppPath(rawRedirect) ? rawRedirect : null;

	if (data.user) {
		throw redirect(302, redirectTo ?? getEffectiveLandingPage());
	}

	const error = url.searchParams.get('error');
	const autoRedirect = data.settings?.oidcEnabled === true && data.settings.oidcAutoRedirectToProvider === true;
	if (autoRedirect && !error && params.mode !== 'backup') {
		const query = redirectTo ? `?redirect=${encodeURIComponent(redirectTo)}` : '';
		redirect(302, `${resolve('/(auth)/oidc/login')}${query}`);
	}

	const passkeyAvailability = (await passkeyAvailabilityRequest).data;

	const storedErrorMessage = browser ? sessionStorage.getItem('oidc_login_error') : null;
	if (storedErrorMessage) sessionStorage.removeItem('oidc_login_error');
	const errorMessage =
		url.searchParams.get('message') ||
		url.searchParams.get('error_message') ||
		url.searchParams.get('errorMessage') ||
		storedErrorMessage;

	return {
		passkeyLoginAvailable: passkeyAvailability?.available === true,
		settings: data.settings,
		redirectTo,
		error,
		errorMessage,
		versionInformation: data.versionInformation
	};
};
