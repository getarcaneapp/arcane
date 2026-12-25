import type { ClientInit, HandleClientError } from '@sveltejs/kit/hooks';

import { m } from '#lib/paraglide/messages.js';
import { getLocale } from '#lib/paraglide/runtime.js';
import { authService } from '#lib/services/auth-service.js';
import { extractApiErrorMessage } from '#lib/utils/api.js';
import { loadCatalog } from '#lib/utils/message-catalog.js';
import { recordError } from '#lib/utils/telemetry.js';
import { tryCatch } from '#lib/utils/try-catch.js';

export const init: ClientInit = async () => {
	const locale = getLocale();
	document.documentElement.lang = locale;
	const catalog = await tryCatch(loadCatalog(locale));
	if (catalog.error !== null) {
		document.body.textContent = 'Arcane could not load its language file. Reload the page to try again.';
		throw catalog.error;
	}
	if (!('Temporal' in globalThis)) {
		await import('temporal-polyfill/global');
	}
	authService.resumeTokenRefresh();
};

export const handleError: HandleClientError = async ({ kind, error }) => {
	if (kind !== 'unknown') {
		return;
	}

	recordError(error, 'sveltekit.handleError');
	if (error && typeof error === 'object' && 'response' in error) {
		const responseStatus = (error as { response?: { status?: number } }).response?.status;
		const apiErrorMessage = extractApiErrorMessage(error);
		const requestUrl =
			(error as { request?: { url?: string } }).request?.url ||
			(error as { config?: { url?: string } }).config?.url ||
			'unknown';
		console.error(`API error: ${requestUrl} - ${apiErrorMessage}`);

		return {
			message: apiErrorMessage || m.internal_error(),
			status: responseStatus ?? 500
		};
	}

	console.error(error);
};
