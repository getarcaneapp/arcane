import { browser } from '$app/env';
import { invalidate } from '$app/navigation';
import { page } from '$app/state';
import { redirect } from '@sveltejs/kit';
import { QueryClient, type QueryExecuteOptions, type QueryKey } from '@tanstack/svelte-query';

import { autoLoginAttemptQuery, autoLoginConfigQuery, sessionBootstrapQuery } from '#lib/query/auth.js';
import { environmentListQuery } from '#lib/query/environments.js';
import { podmanStatusQuery } from '#lib/query/podman.js';
import { queryKeys } from '#lib/query/query-keys.js';
import { permissionsManifestQuery } from '#lib/query/roles.js';
import { mergedSettingsQuery, publicSettingsQuery } from '#lib/query/settings.js';
import { swarmStatusQuery } from '#lib/query/swarm.js';
import { appVersionQuery } from '#lib/query/system.js';
import { isSessionCancelledError } from '#lib/services/api-service.js';
import { authService } from '#lib/services/auth-service.js';
import { toAppVersionInformation } from '#lib/services/version-service.js';
import { clientStream } from '#lib/stores/client-stream.js';
import settingsStore from '#lib/stores/config-store.svelte.js';
import { environmentStore, LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
import { featureStore } from '#lib/stores/features.store.svelte.js';
import userStore from '#lib/stores/user-store.svelte.js';
import { versionStore } from '#lib/stores/version.store.svelte.js';
import type { SessionBootstrap } from '#lib/types/auth.js';
import type { Environment } from '#lib/types/environment.js';
import { type PodmanStatus } from '#lib/types/podman.js';
import type { PermissionsManifest } from '#lib/types/role.js';
import { PODMAN_STATUS_DEPENDENCY } from '#lib/types/ui/podman.js';
import type { ResolvedSettings } from '#lib/types/ui/settings.js';
import { SWARM_STATUS_DEPENDENCY } from '#lib/types/ui/swarm.js';
import type { User } from '#lib/types/user.js';
import type { VersionInfo } from '#lib/types/version.js';
import { extractApiErrorStatus, isAuthRejectionError } from '#lib/utils/api.js';
import { getAuthRedirectPath } from '#lib/utils/auth.js';
import { isEnvironmentOnline } from '#lib/utils/docker.js';
import { readableEnvironments } from '#lib/utils/environments.js';
import { getEffectiveLandingPage } from '#lib/utils/navigation.js';
import { tryCatch } from '#lib/utils/try-catch.js';
import { migrateLegacyLocalStoragePreferences, registerUserCacheSync } from '#lib/utils/user-preferences.js';

import type { LayoutLoad } from './$types';

export const ssr = false;

const DEFAULT_CACHE_MINUTES = 10;

const queryClient = new QueryClient({
	defaultOptions: {
		queries: {
			enabled: browser,
			staleTime: 15_000,
			gcTime: DEFAULT_CACHE_MINUTES * 60_000,
			refetchOnMount: true,
			refetchOnWindowFocus: true,
			refetchOnReconnect: 'always',
			retry: (failureCount, error) => {
				const status = extractApiErrorStatus(error, 0);
				return (status < 400 || status >= 500) && failureCount < 2;
			}
		}
	}
});

let authenticatedUserId: string | null | undefined;

// Navigations reuse root data for this long; a refresh of the page on screen always refetches.
const ROOT_STALE_TIME = 30_000;
const ROOT_DEPENDENCY = 'app:root';
const SECONDARY_DISCOVERY_TIMEOUT = 1_500;
const ENVIRONMENT_LIST_OPTIONS = { pagination: { page: 1, limit: -1 } };
let knownPodmanStatuses: Record<string, PodmanStatus> = {};
let knownSwarmEnabled: boolean | undefined;
let knownSwarmScope = '';
// Query results last pushed into the stores, so a cached repeat never overwrites newer local or streamed state.
let appliedUser: User | undefined;
let appliedEnvironments: Environment[] | undefined;
let appliedSettings: ResolvedSettings | undefined;
let appliedVersion: VersionInfo | undefined;
let seededBootstrap: SessionBootstrap | undefined;
let rootRevalidated = false;

registerUserCacheSync((updatedUser) => {
	appliedUser = updatedUser;
	queryClient.setQueryData(queryKeys.auth.currentUser(), updatedUser);
	queryClient.setQueryData<SessionBootstrap>(queryKeys.auth.sessionBootstrap(), (previous) =>
		previous ? { ...previous, user: updatedUser } : previous
	);
});

function rootData<T, TKey extends QueryKey>(
	options: QueryExecuteOptions<T, Error, T, T, TKey>,
	navigating: boolean
): Promise<T> {
	const cached = navigating ? queryClient.getQueryData<T>(options.queryKey) : undefined;
	if (cached === undefined) return queryClient.query(options);
	void tryCatch(queryClient.query(options)).then((result) => {
		const rejected =
			result.error !== null && (isAuthRejectionError(result.error) || isSessionCancelledError(result.error));
		if (!rejected && (result.error !== null || queryClient.getQueryData<T>(options.queryKey) === cached)) return;
		rootRevalidated = true;
		void invalidate(ROOT_DEPENDENCY);
	});
	return Promise.resolve(cached);
}

function dataOrNull<T>(promise: Promise<T>): Promise<T | null> {
	return tryCatch(promise).then((result) => (result.error ? null : result.data));
}

function afterDiscoveryTimeout(): Promise<undefined> {
	return new Promise((resolve) => setTimeout(() => resolve(undefined), SECONDARY_DISCOVERY_TIMEOUT));
}

export const load: LayoutLoad = async ({ url, depends }) => {
	depends(PODMAN_STATUS_DEPENDENCY);
	depends(SWARM_STATUS_DEPENDENCY);
	depends(ROOT_DEPENDENCY);
	// Logout must not wait on, or be triggered by, authenticated requests; preloading runs this too.
	if (url.pathname === '/logout') {
		return {
			user: null,
			settings: settingsStore.current ?? null,
			permissionsManifest: null,
			permissionsManifestLoadFailed: false,
			versionInformation: versionStore.current ?? toAppVersionInformation({}),
			queryClient,
			swarmEnabled: undefined,
			podmanStatuses: {},
			podmanUnavailableReasons: {}
		};
	}

	// Explicit refreshes (refreshAll, invalidateAll) re-run this load for the page on screen; navigations change the URL.
	const navigating = url.href !== page.url.href;
	const rootQuery = { staleTime: navigating || rootRevalidated ? ROOT_STALE_TIME : 0, retry: false as const };
	if (!navigating) rootRevalidated = false;
	const sessionResult = await tryCatch(rootData({ ...sessionBootstrapQuery(), ...rootQuery }, navigating));
	// Only an explicit rejection signs the user out; transient check failures keep the known user.
	const sessionRejected =
		sessionResult.error !== null &&
		(isAuthRejectionError(sessionResult.error) || isSessionCancelledError(sessionResult.error));
	let signedOutSettingsRequest;
	if (sessionRejected) {
		// A rejected session must not be served from the cache by the next load.
		queryClient.removeQueries({ queryKey: queryKeys.auth.sessionBootstrap() });
		signedOutSettingsRequest = dataOrNull(
			queryClient.query({ ...publicSettingsQuery(LOCAL_DOCKER_ENVIRONMENT_ID), ...rootQuery })
		);
	}
	const bootstrap = sessionResult.data;
	let user: User | null = bootstrap?.user ?? (sessionRejected ? null : userStore.current);
	const versionInformation =
		bootstrap?.version ??
		(await dataOrNull(queryClient.query({ ...appVersionQuery(), ...rootQuery }))) ??
		versionStore.current ??
		toAppVersionInformation({});
	let autoLoginConfig = null;
	if (browser && versionInformation.enabledFeatures?.includes('autologin')) {
		autoLoginConfig = await dataOrNull(queryClient.query(autoLoginConfigQuery()));
	}

	settingsStore.autoLoginEnabled.set(autoLoginConfig?.enabled === true);
	if (browser && !user && versionInformation.signInProvider) {
		user = await authService.attemptSignIn('plugins');
	} else if (autoLoginConfig?.enabled && !user) {
		user = await dataOrNull(queryClient.query(autoLoginAttemptQuery()));
	}
	if (sessionRejected && user)
		queryClient.removeQueries({ queryKey: queryKeys.settings.public(LOCAL_DOCKER_ENVIRONMENT_ID) });

	const nextAuthenticatedUserId = user?.id ?? null;
	if (authenticatedUserId !== undefined && authenticatedUserId !== nextAuthenticatedUserId) {
		authService.resetAuthenticatedState(queryClient, { restartMountedStores: user !== null });
	}
	authenticatedUserId = nextAuthenticatedUserId;
	if (!user) {
		userStore.clearUser();
	} else if (user !== appliedUser || !userStore.current) {
		await userStore.setUser(user);
		migrateLegacyLocalStoragePreferences(user);
	}
	appliedUser = user ?? undefined;
	if (bootstrap && bootstrap !== seededBootstrap) {
		queryClient.setQueryData(queryKeys.auth.currentUser(), bootstrap.user);
		queryClient.setQueryData(queryKeys.system.appVersion(), bootstrap.version);
		queryClient.setQueryData(queryKeys.environments.list(ENVIRONMENT_LIST_OPTIONS), bootstrap.environments);
	}
	seededBootstrap = bootstrap ?? undefined;

	// Only the auto-login account may keep its default password. The backend applies the same rule.
	const usesAutoLogin =
		autoLoginConfig?.enabled === true && user?.username.toLowerCase() === autoLoginConfig.username.toLowerCase();
	const passwordChangePending = user?.requiresPasswordChange === true && !usesAutoLogin;
	settingsStore.passwordChangePending.set(passwordChangePending);

	let settings = null;
	let swarmEnabled: boolean | undefined;
	let podmanStatuses: Record<string, PodmanStatus> = {};
	let podmanUnavailableReasons: Record<string, string> = {};
	let permissionsManifest: PermissionsManifest | null = null;
	let permissionsManifestLoadFailed = false;
	if (user) {
		let environmentsRequest;
		if (bootstrap) {
			environmentsRequest = tryCatch(Promise.resolve(bootstrap.environments));
		} else {
			environmentsRequest = tryCatch(
				queryClient.query({ ...environmentListQuery(ENVIRONMENT_LIST_OPTIONS), ...rootQuery })
			);
		}
		const permissionsManifestRequest = dataOrNull(
			queryClient.query({ ...permissionsManifestQuery(), retry: false, staleTime: Infinity })
		);
		const environments = await environmentsRequest;
		if (!environments.error) {
			// The live environment stream keeps the store newer than a cached list.
			if (environments.data.data !== appliedEnvironments) await environmentStore.initialize(environments.data.data);
			appliedEnvironments = environments.data.data;
		} else {
			await environmentStore.initialize(environmentStore.available);
		}

		if (!passwordChangePending) {
			featureStore.connect(queryClient);
			clientStream.connect(queryClient);
		}
		let settingsRequest;
		if (passwordChangePending) {
			settingsRequest = Promise.resolve(null);
		} else {
			settingsRequest = dataOrNull(
				rootData({ ...mergedSettingsQuery(LOCAL_DOCKER_ENVIRONMENT_ID), ...rootQuery }, navigating)
			);
		}
		const featureEnvironments = environmentStore.available.filter((env) => env.enabled && !passwordChangePending);
		const featuresRequest = Promise.race([
			Promise.all([
				featureStore.load(
					featureEnvironments.filter(isEnvironmentOnline).map((env) => env.id),
					rootQuery.staleTime === 0
				),
				featureStore.markUnavailable(
					featureEnvironments.filter((env) => !isEnvironmentOnline(env)).map((env) => env.id)
				)
			]),
			afterDiscoveryTimeout()
		]);
		const swarmEnvironments = passwordChangePending ? [] : readableEnvironments('swarm:read');
		let swarmStatusRequest;
		if (swarmEnvironments.length > 0) {
			swarmStatusRequest = dataOrNull(rootData({ ...swarmStatusQuery(swarmEnvironments), ...rootQuery }, navigating));
		} else {
			swarmStatusRequest = Promise.resolve(null);
		}
		const swarmScope = `${user.id}:${swarmEnvironments.map((env) => env.id).join(',')}`;
		if (swarmScope !== knownSwarmScope) {
			knownSwarmScope = swarmScope;
			knownSwarmEnabled = undefined;
		}
		const swarmStatusDiscovery = Promise.race([swarmStatusRequest, afterDiscoveryTimeout()]);
		const podmanEnvironments = passwordChangePending ? [] : readableEnvironments('podman:read');
		let podmanStatusLoad;
		if (podmanEnvironments.length > 0) {
			podmanStatusLoad = dataOrNull(rootData({ ...podmanStatusQuery(podmanEnvironments), ...rootQuery }, navigating));
		} else {
			podmanStatusLoad = Promise.resolve(null);
		}
		const podmanStatusRequest = podmanStatusLoad.then((loaded) =>
			Object.fromEntries(
				(loaded?.byEnvironment ?? []).flatMap(({ environment, data }) =>
					data.detected || data.reason ? [[environment.id, data] as const] : []
				)
			)
		);
		// Podman lists need discovery before they can distinguish an empty host from a slow one.
		const podmanStatusDiscovery = url.pathname.startsWith('/podman/')
			? podmanStatusRequest
			: Promise.race([podmanStatusRequest, afterDiscoveryTimeout()]);
		const [loadedSettings, discoveredSwarmStatus, discoveredPodmanStatuses, loadedPermissionsManifest] =
			await Promise.all([settingsRequest, swarmStatusDiscovery, podmanStatusDiscovery, permissionsManifestRequest]);
		if (discoveredSwarmStatus === undefined) {
			void swarmStatusRequest.then((status) => {
				if (swarmScope !== knownSwarmScope || status?.enabled === knownSwarmEnabled) return;
				knownSwarmEnabled = status?.enabled;
				void invalidate(SWARM_STATUS_DEPENDENCY);
			});
		}
		if (discoveredPodmanStatuses === undefined) {
			void podmanStatusRequest.then((statuses) => {
				if (JSON.stringify(statuses) === JSON.stringify(knownPodmanStatuses)) return;
				knownPodmanStatuses = statuses;
				void invalidate(PODMAN_STATUS_DEPENDENCY);
			});
		}
		settings =
			loadedSettings ??
			(await dataOrNull(queryClient.query({ ...publicSettingsQuery(LOCAL_DOCKER_ENVIRONMENT_ID), ...rootQuery })));
		await featuresRequest;
		if (discoveredSwarmStatus === undefined) {
			swarmEnabled = swarmScope === knownSwarmScope ? knownSwarmEnabled : undefined;
		} else {
			swarmEnabled = discoveredSwarmStatus?.enabled;
			if (swarmScope === knownSwarmScope) {
				knownSwarmEnabled = swarmEnabled;
			}
		}
		knownPodmanStatuses = discoveredPodmanStatuses ?? knownPodmanStatuses;
		podmanStatuses = Object.fromEntries(Object.entries(knownPodmanStatuses).filter(([, status]) => status.detected));
		podmanUnavailableReasons = Object.fromEntries(
			Object.entries(knownPodmanStatuses).flatMap(([id, status]) =>
				!status.detected && status.reason ? [[id, status.reason] as const] : []
			)
		);
		permissionsManifest = loadedPermissionsManifest;
		permissionsManifestLoadFailed = loadedPermissionsManifest === null;
	} else {
		await environmentStore.initialize([]);

		settings =
			(await signedOutSettingsRequest) ??
			(await dataOrNull(queryClient.query({ ...publicSettingsQuery(LOCAL_DOCKER_ENVIRONMENT_ID), ...rootQuery })));
	}

	// Settings saves and the version stream update the stores directly, so only new results replace them.
	if (settings && settings !== appliedSettings) {
		settingsStore.set(settings);
		appliedSettings = settings;
	}
	queryClient.setDefaultOptions({
		queries: {
			...queryClient.getDefaultOptions().queries,
			gcTime: (Number(settingsStore.current?.frontendCacheMinutes) || DEFAULT_CACHE_MINUTES) * 60_000
		}
	});
	if (versionInformation !== appliedVersion) {
		versionStore.seed(versionInformation);
		appliedVersion = versionInformation;
	}

	const redirectPath = getAuthRedirectPath(
		url.pathname,
		user,
		permissionsManifest,
		permissionsManifestLoadFailed,
		getEffectiveLandingPage()
	);
	if (redirectPath && redirectPath !== url.pathname) {
		throw redirect(302, redirectPath);
	}

	return {
		// The store holds local account edits made since the cached user was fetched.
		user: user && userStore.current,
		settings: settings?.values ?? null,
		permissionsManifest,
		permissionsManifestLoadFailed,
		versionInformation,
		queryClient,
		swarmEnabled,
		podmanStatuses,
		podmanUnavailableReasons
	};
};
