import type { User } from '@getarcaneapp/types';
import { hashKey, queryOptions, type QueryClient } from '@tanstack/svelte-query';

import { queryKeys } from '#lib/query/query-keys.js';
import { publicSettingsQuery } from '#lib/query/settings.js';
import { appVersionQuery } from '#lib/query/system.js';
import { isSessionCancelledError } from '#lib/services/api-service.js';
import { authService } from '#lib/services/auth-service.js';
import { passkeyService } from '#lib/services/passkey-service.js';
import { toAppVersionInformation } from '#lib/services/version-service.js';
import { ALL_ENVIRONMENTS_REQUEST, LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
import userStore from '#lib/stores/user-store.svelte.js';
import { versionStore } from '#lib/stores/version.store.svelte.js';
import type { Session } from '#lib/types/ui/auth.js';
import { isAuthRejectionError } from '#lib/utils/api.js';
import { tryCatch } from '#lib/utils/try-catch.js';
import { migrateLegacyLocalStoragePreferences } from '#lib/utils/user-preferences.js';

async function adoptUser(client: QueryClient, user: User | null) {
	const previous = client.getQueryData<Session>(queryKeys.auth.sessionBootstrap());
	if (previous && previous.user?.id !== user?.id) {
		authService.resetAuthenticatedState(client, { restartMountedStores: user !== null });
	}
	if (!user) {
		userStore.clearUser();
		return;
	}
	if (hashKey([user]) !== hashKey([userStore.current])) await userStore.setUser(user);
	migrateLegacyLocalStoragePreferences(user);
}

async function openSession({ client, signal }: { client: QueryClient; signal: AbortSignal }): Promise<Session> {
	let loaded = await tryCatch(authService.getSessionBootstrap());
	signal.throwIfAborted();
	if (loaded.error !== null) {
		// Only an explicit rejection signs the user out; transient check failures keep the known user.
		const rejected = isAuthRejectionError(loaded.error) || isSessionCancelledError(loaded.error);
		if (!rejected && userStore.current) throw loaded.error;

		void client.prefetchQuery(publicSettingsQuery(LOCAL_DOCKER_ENVIRONMENT_ID));
		const version = await client
			.query({ ...appVersionQuery(), retry: false })
			.catch(() => versionStore.current ?? toAppVersionInformation({}));
		let user: User | null = null;
		if (version.signInProvider) {
			user = await authService.attemptSignIn('plugins').catch(() => null);
		} else if (version.enabledFeatures?.includes('autologin')) {
			const config = await client.query(autoLoginConfigQuery()).catch(() => null);
			if (config?.enabled) user = await client.query({ ...autoLoginAttemptQuery(), retry: false }).catch(() => null);
		}
		// The sign-in response leaves out the permissions, so the session is read again.
		if (user) loaded = await tryCatch(authService.getSessionBootstrap());
		signal.throwIfAborted();
		if (loaded.error !== null) {
			await adoptUser(client, null);
			return { user: null, version };
		}
	}

	const { user, environments } = loaded.data;
	const version = toAppVersionInformation(loaded.data.version);
	await adoptUser(client, user);
	client.setQueryData(queryKeys.system.appVersion(), version);
	client.setQueryData(queryKeys.environments.list(ALL_ENVIRONMENTS_REQUEST), environments);
	return { user, version };
}

export function sessionBootstrapQuery() {
	return queryOptions({
		queryKey: queryKeys.auth.sessionBootstrap(),
		queryFn: openSession,
		gcTime: Infinity
	});
}

export function autoLoginConfigQuery() {
	return queryOptions({
		queryKey: queryKeys.auth.autoLoginConfig(),
		queryFn: () => authService.getAutoLoginConfig()
	});
}

export function autoLoginAttemptQuery() {
	return queryOptions({
		queryKey: queryKeys.auth.autoLoginAttempt(),
		queryFn: () => authService.attemptSignIn('autologin')
	});
}

export function passkeysQuery() {
	return queryOptions({
		queryKey: queryKeys.auth.passkeys(),
		queryFn: () => passkeyService.listMine()
	});
}

export function passkeyCapabilitiesQuery() {
	return queryOptions({
		queryKey: queryKeys.auth.passkeyCapabilities(),
		queryFn: () => passkeyService.getCapabilities()
	});
}

export function mfaStatusQuery() {
	return queryOptions({
		queryKey: queryKeys.auth.mfaStatus(),
		queryFn: () => passkeyService.getMFAStatus()
	});
}
