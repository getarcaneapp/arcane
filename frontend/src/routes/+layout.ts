import { invalidate } from '$app/navigation';
import { page } from '$app/state';
import type { PermissionsManifest, PodmanStatus, SwarmRuntimeStatus } from '@getarcaneapp/types';
import { redirect } from '@sveltejs/kit';
import type { QueryExecuteOptions, QueryKey } from '@tanstack/svelte-query';

import { autoLoginConfigQuery, sessionBootstrapQuery } from '#lib/query/auth.js';
import { queryClient } from '#lib/query/client.js';
import { environmentListQuery } from '#lib/query/environments.js';
import { podmanStatusQuery } from '#lib/query/podman.js';
import { queryKeys } from '#lib/query/query-keys.js';
import { permissionsManifestQuery } from '#lib/query/roles.js';
import { mergedSettingsQuery, publicSettingsQuery } from '#lib/query/settings.js';
import { swarmStatusQuery } from '#lib/query/swarm.js';
import { appVersionQuery } from '#lib/query/system.js';
import { isSessionCancelledError } from '#lib/services/api-service.js';
import { toAppVersionInformation } from '#lib/services/version-service.js';
import settingsStore from '#lib/stores/config-store.svelte.js';
import {
	ALL_ENVIRONMENTS_REQUEST,
	environmentStore,
	LOCAL_DOCKER_ENVIRONMENT_ID
} from '#lib/stores/environment.store.svelte.js';
import { featureStore } from '#lib/stores/features.store.svelte.js';
import userStore from '#lib/stores/user-store.svelte.js';
import { versionStore } from '#lib/stores/version.store.svelte.js';
import { PODMAN_STATUS_DEPENDENCY } from '#lib/types/ui/podman.js';
import { SWARM_STATUS_DEPENDENCY } from '#lib/types/ui/swarm.js';
import { isAuthRejectionError } from '#lib/utils/api.js';
import { getAuthRedirectPath } from '#lib/utils/auth.js';
import { isEnvironmentOnline } from '#lib/utils/docker.js';
import { readableEnvironments, type EnvironmentSum } from '#lib/utils/environments.js';
import { getEffectiveLandingPage } from '#lib/utils/navigation.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import type { LayoutLoad } from './$types';

export const ssr = false;

// Navigations reuse root data for this long; a refresh of the page on screen always refetches.
const ROOT_STALE_TIME = 30_000;
const ROOT_DEPENDENCY = 'app:root';
const SECONDARY_DISCOVERY_TIMEOUT = 1_500;
let knownPodmanStatuses: Record<string, PodmanStatus> = {};
let knownSwarmEnabled: boolean | undefined;
let knownSwarmScope = '';
let rootRevalidated = false;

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

function swarmNavigationState(status: EnvironmentSum<SwarmRuntimeStatus> | null): boolean | undefined {
	if (!status || status.byEnvironment.length === 0) return undefined;
	return status.enabled || (status.locked ? undefined : false);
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
			autoLoginEnabled: false,
			passwordChangePending: false,
			swarmEnabled: undefined,
			podmanStatuses: {},
			podmanUnavailableReasons: {}
		};
	}

	// Explicit refreshes (refreshAll, invalidateAll) re-run this load for the page on screen; navigations change the URL.
	const navigating = url.href !== page.url.href;
	const rootQuery = { staleTime: navigating || rootRevalidated ? ROOT_STALE_TIME : 0, retry: false as const };
	if (!navigating) rootRevalidated = false;
	const signedIn = userStore.current !== null;
	const session = await tryCatch(
		rootData(
			{ ...sessionBootstrapQuery(), ...rootQuery, staleTime: signedIn ? rootQuery.staleTime : 0 },
			navigating && signedIn
		)
	);
	const user = userStore.current;
	const versionInformation =
		session.data?.version ??
		(await dataOrNull(queryClient.query({ ...appVersionQuery(), ...rootQuery }))) ??
		versionStore.current ??
		toAppVersionInformation({});
	let autoLoginConfig = null;
	if (versionInformation.enabledFeatures?.includes('autologin')) {
		autoLoginConfig = await dataOrNull(queryClient.query(autoLoginConfigQuery()));
	}

	// Only the auto-login account may keep its default password. The backend applies the same rule.
	const usesAutoLogin =
		autoLoginConfig?.enabled === true && user?.username.toLowerCase() === autoLoginConfig.username.toLowerCase();
	const passwordChangePending = user?.requiresPasswordChange === true && !usesAutoLogin;

	let settings = null;
	let swarmEnabled: boolean | undefined;
	let podmanStatuses: Record<string, PodmanStatus> = {};
	let podmanUnavailableReasons: Record<string, string> = {};
	let permissionsManifest: PermissionsManifest | null = null;
	let permissionsManifestLoadFailed = false;
	if (user) {
		let environmentsRequest;
		if (session.error !== null || !queryClient.getQueryData(queryKeys.environments.list(ALL_ENVIRONMENTS_REQUEST))) {
			environmentsRequest = tryCatch(
				queryClient.query({ ...environmentListQuery(ALL_ENVIRONMENTS_REQUEST), ...rootQuery })
			);
		}
		const permissionsManifestRequest = dataOrNull(
			queryClient.query({ ...permissionsManifestQuery(), retry: false, staleTime: Infinity })
		);
		await environmentsRequest;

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
				const enabled = swarmNavigationState(status);
				if (swarmScope !== knownSwarmScope || enabled === knownSwarmEnabled) return;
				knownSwarmEnabled = enabled;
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
			swarmEnabled = swarmNavigationState(discoveredSwarmStatus);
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
		settings = await dataOrNull(queryClient.query(publicSettingsQuery(LOCAL_DOCKER_ENVIRONMENT_ID)));
	}

	const redirectPath = getAuthRedirectPath(
		url.pathname,
		user,
		permissionsManifest,
		permissionsManifestLoadFailed,
		getEffectiveLandingPage()
	);
	if (redirectPath && redirectPath !== url.pathname) {
		redirect(302, redirectPath);
	}

	return {
		user: userStore.current,
		settings: settings?.values ?? null,
		permissionsManifest,
		permissionsManifestLoadFailed,
		versionInformation,
		queryClient,
		autoLoginEnabled: autoLoginConfig?.enabled === true,
		passwordChangePending,
		swarmEnabled,
		podmanStatuses,
		podmanUnavailableReasons
	};
};
