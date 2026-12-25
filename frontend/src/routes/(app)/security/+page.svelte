<script lang="ts">
	import { createQueries, createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { watch } from 'runed';
	import { onMount, onDestroy, untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { SvelteMap } from 'svelte/reactivity';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import FeatureDisabled from '#lib/components/features/feature-disabled.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { TabBar, type TabItem } from '#lib/components/tab-bar/index.js';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import { BULK_FETCH_MAX_ITEMS, BULK_FETCH_PAGE_SIZE } from '#lib/constants/table-pagination.js';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import {
		ActivityIcon,
		AlertIcon,
		ImagesIcon,
		InspectIcon,
		LayersIcon,
		SearchIcon,
		ShieldAlertIcon,
		ShieldCheckIcon
	} from '#lib/icons/index.js';
	import { ResourcePageLayout, type ActionButton } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { publicSettingsQuery } from '#lib/query/settings.js';
	import { dockerInfoQuery } from '#lib/query/system.js';
	import {
		patchTargetListQuery,
		vulnerabilityListQuery,
		vulnerabilityOverviewQuery
	} from '#lib/query/vulnerabilities.js';
	import { runWithActivityBatchId } from '#lib/services/api-service.js';
	import { imageService } from '#lib/services/image-service.js';
	import { vulnerabilityService } from '#lib/services/vulnerability-service.js';
	import { activityStore } from '#lib/stores/activity.store.svelte.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import { featureStore } from '#lib/stores/features.store.svelte.js';
	import type { DockerInfo } from '#lib/types/dockerinfo.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { extractApiErrorMessage, parallelRefresh } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import {
		destinationEnvironmentId,
		ENVIRONMENT_FILTER,
		environmentFilterIds,
		fetchAcrossEnvironments,
		hasShownPermission,
		withFailedEnvironments
	} from '#lib/utils/environments.js';
	import { streamCacheBuster } from '#lib/utils/streaming.js';
	import { tryCatch } from '#lib/utils/try-catch.js';
	import {
		getSeveritySegments,
		mapVulnerabilityRequest,
		vulnerabilityEnvironments,
		withVulnerabilityToggles,
		type MergedRiskOverview
	} from '#lib/utils/vulnerability.js';

	import PatchDeployments from './components/patch-deployments.svelte';
	import SecurityOverview from './components/security-overview.svelte';
	import SecurityPatchTable from './components/security-patch-table.svelte';
	import SecurityVulnerabilityTable from './components/security-vulnerability-table.svelte';

	let { data } = $props();
	const queryClient = useQueryClient();
	const scope = $derived(environmentStore.shownKey);
	const emptyPage = () => ({
		data: [],
		pagination: { totalPages: 0, totalItems: 0, currentPage: 1, itemsPerPage: 20 }
	});

	const vulnerabilityManagementEnabled = $derived(vulnerabilityEnvironments().length > 0);
	const overviewQuery = createQuery(() => ({
		...vulnerabilityOverviewQuery(scope),
		enabled: vulnerabilityManagementEnabled
	}));
	const overview = $derived<MergedRiskOverview | null>(overviewQuery.data ?? null);

	let requestOptions = $state<SearchPaginationSortRequest>(untrack(() => data.vulnerabilityRequestOptions));
	let selectedVulnerabilityIds = $state<string[]>([]);
	let vulnerabilitySession = $state(0);
	let showIgnored = $state(false);
	let fixAvailable = $state(false);
	const ignoreUnfixed = createQueries(() => ({
		queries: vulnerabilityEnvironments().map((env) => ({
			...publicSettingsQuery(env.id),
			refetchOnMount: false,
			refetchOnWindowFocus: false,
			refetchOnReconnect: false
		})),
		combine: (results) => ({
			everywhere: results.length > 0 && results.every((result) => result.data?.values.trivyIgnoreUnfixed === true)
		})
	}));

	function vulnerabilityRequest(options: SearchPaginationSortRequest): SearchPaginationSortRequest {
		return mapVulnerabilityRequest(withVulnerabilityToggles(options, { showIgnored, fixAvailable }));
	}

	const vulnerabilitiesQuery = createQuery(() => {
		const queryScope = scope;
		return {
			...vulnerabilityListQuery(queryScope, vulnerabilityEnvironments(), vulnerabilityRequest(requestOptions)),
			placeholderData: (previous, query) => (query?.queryKey[1] === queryScope ? previous : undefined),
			enabled: vulnerabilityManagementEnabled
		};
	});
	const vulnerabilities = $derived(vulnerabilitiesQuery.data ?? emptyPage());

	function toggleIgnored(next: boolean) {
		showIgnored = next;
	}

	function toggleFixAvailable(next: boolean) {
		fixAvailable = next;
	}
	const isLoading = $state({ refreshing: false, scanningAll: false });
	let scanProgress = $state({ current: 0, total: 0 });
	const deploymentEnvironments = $derived(
		vulnerabilityEnvironments().filter((env) => hasPermission('image-updates:read', env.id))
	);
	const securityTabItems = $derived<TabItem[]>([
		{ value: 'overview', label: m.common_overview(), icon: ActivityIcon },
		{ value: 'vulnerabilities', label: m.vuln_title(), icon: ShieldAlertIcon },
		{ value: 'patches', label: m.patches(), icon: ShieldCheckIcon },
		...(deploymentEnvironments.length ? [{ value: 'deployments', label: m.deployments(), icon: LayersIcon }] : [])
	]);
	const urlTab = useUrlTab({
		validTabs: () => securityTabItems.map((tab) => tab.value),
		defaultTab: () => 'overview',
		aliases: () => ({ ignored: 'vulnerabilities' })
	});
	const activeTab = $derived(urlTab.value);
	let destroyed = false;

	let patchRequestOptions = $state<SearchPaginationSortRequest>(untrack(() => data.patchRequestOptions));
	const patchTargetsQuery = createQuery(() => {
		const queryScope = scope;
		return {
			...patchTargetListQuery(queryScope, vulnerabilityEnvironments(), patchRequestOptions),
			placeholderData: (previous, query) => (query?.queryKey[1] === queryScope ? previous : undefined),
			enabled: vulnerabilityManagementEnabled
		};
	});
	const patchTargets = $derived(patchTargetsQuery.data ?? emptyPage());

	function lacksContainerdImageStore(info: DockerInfo | undefined): boolean {
		if (!info || !Array.isArray(info.DriverStatus)) return false;
		return !info.DriverStatus.some(([key, value]) => key === 'driver-type' && value === 'io.containerd.snapshotter.v1');
	}

	const patchEnvironments = $derived.by(() => {
		const all = vulnerabilityEnvironments();
		const filteredIds = environmentFilterIds(patchRequestOptions.filters?.[ENVIRONMENT_FILTER], all);
		return filteredIds.length > 0 ? all.filter((env) => filteredIds.includes(env.id)) : all;
	});

	const containerdStoreCheck = createQueries(() => {
		const environments = patchEnvironments.filter((env) => hasPermission('system:read', env.id));
		return {
			queries: environments.map((env) => ({
				...dockerInfoQuery(env.id),
				enabled: vulnerabilityManagementEnabled && activeTab === 'patches',
				retry: false,
				refetchOnWindowFocus: false,
				refetchOnReconnect: false
			})),
			combine: (results) => ({
				missingEnvironments: environments.filter((_, index) => lacksContainerdImageStore(results[index]?.data))
			})
		};
	});

	async function loadPatches() {
		if (!vulnerabilityManagementEnabled) return;
		const result = await patchTargetsQuery.refetch();
		if (result.error) {
			console.error('Failed to load image patch targets:', result.error);
			toast.error(m.common_refresh_failed({ resource: m.patches() }), {
				description: extractApiErrorMessage(result.error)
			});
		}
	}

	const severityItems = $derived(getSeveritySegments(overview?.summary));

	async function refreshOverview() {
		if (!vulnerabilityManagementEnabled) return;
		const result = await overviewQuery.refetch();
		if (result.error) {
			toast.error(m.common_refresh_failed({ resource: m.security() }), {
				description: extractApiErrorMessage(result.error)
			});
		}
	}

	function showVulnerability(vulnerabilityId: string) {
		vulnerabilitySession += 1;
		selectedVulnerabilityIds = [];
		showIgnored = false;
		fixAvailable = false;
		requestOptions = {
			...requestOptions,
			search: vulnerabilityId,
			pagination: { ...(requestOptions.pagination ?? { limit: 20 }), page: 1 }
		};
		urlTab.select('vulnerabilities');
	}

	// reset drops retained data first so a failed reload leaves the page empty rather than stale.
	async function refreshAll(reset = false) {
		const requestedScope = scopeKey();
		selectedVulnerabilityIds = [];
		await featureStore.refresh(environmentStore.shown.map((env) => env.id));
		if (destroyed || !vulnerabilityManagementEnabled || requestedScope !== scopeKey()) return;
		if (activeTab === 'deployments') {
			await Promise.all(
				deploymentEnvironments.map(({ id }) =>
					queryClient.invalidateQueries({ queryKey: queryKeys.images.patchDeployments(id) })
				)
			);
		}
		const overviewRefresh = refreshOverview();
		await parallelRefresh(
			{
				vulnerabilities: {
					fetch: () => {
						if (!reset) {
							return vulnerabilitiesQuery.refetch({ throwOnError: true });
						}
						return queryClient.resetQueries(
							{
								queryKey: queryKeys.vulnerabilities.allByEnvironment(
									requestedScope,
									vulnerabilityRequest(requestOptions)
								),
								exact: true
							},
							{ throwOnError: true }
						);
					},
					onSuccess: () => {},
					errorMessage: m.common_refresh_failed({ resource: m.vuln_title() })
				},
				patches: {
					fetch: () => {
						if (!reset) {
							return patchTargetsQuery.refetch({ throwOnError: true });
						}
						return queryClient.resetQueries(
							{ queryKey: queryKeys.images.patchTargets(requestedScope, patchRequestOptions), exact: true },
							{ throwOnError: true }
						);
					},
					onSuccess: () => {},
					errorMessage: m.common_refresh_failed({ resource: m.patches() })
				}
			},
			(v) => (isLoading.refreshing = v)
		);
		await overviewRefresh;
	}

	function handleTabChange(value: string) {
		urlTab.select(value);
		if (value === 'overview') void refreshOverview();
	}

	onMount(() => {
		let activeActivities = new Map<string, string>();
		let observedScope: string | undefined;
		return activityStore.subscribeActivities((activities) => {
			const environmentIds = environmentStore.shown.map((env) => env.id);
			const active = new Map(
				activities
					.filter(
						(activity) =>
							environmentIds.includes(activity.sourceEnvironmentId || activity.environmentId) &&
							(activity.type === 'image_patch' || activity.type === 'vulnerability_scan') &&
							(activity.status === 'queued' || activity.status === 'running')
					)
					.map((activity) => [activity.id, activity.type] as const)
			);
			const scope = environmentStore.shownKey;
			const finished = observedScope === scope ? [...activeActivities].filter(([id]) => !active.has(id)) : [];
			observedScope = scope;
			activeActivities = active;
			if (finished.some(([, type]) => type === 'vulnerability_scan')) void refreshAll();
			else if (finished.length > 0 && environmentIds.some((id) => hasPermission('images:read', id))) void loadPatches();
		});
	});

	onDestroy(() => {
		destroyed = true;
	});

	async function scanImagesInScope(requestedScope: string) {
		const environments = vulnerabilityEnvironments().filter(
			(env) => hasPermission('vulnerabilities:scan', env.id) && hasPermission('images:list', env.id)
		);
		const fetchImagesPage = (page: number) =>
			fetchAcrossEnvironments(
				environments,
				{ pagination: { page, limit: BULK_FETCH_PAGE_SIZE } },
				(id, request, config) => imageService.getImagesForEnvironment(id, request, config)
			);
		const firstPage = await fetchImagesPage(1);
		const imagePages = [firstPage];
		for (
			let page = 2;
			page <= firstPage.pagination.totalPages && imagePages.length * BULK_FETCH_PAGE_SIZE < BULK_FETCH_MAX_ITEMS;
			page++
		) {
			imagePages.push(await fetchImagesPage(page));
		}
		const images = imagePages.flatMap((imagePage) => imagePage.data ?? []);
		// Environments whose images could not be listed were not scanned.
		const skipped =
			withFailedEnvironments(firstPage, ...imagePages.slice(1).map((imagePage) => imagePage.failedEnvironments))
				.failedEnvironments ?? [];
		for (const { environment, message } of skipped) {
			toast.error(m.all_environments_request_failed({ environment: environment.name }), {
				id: `environment-request-failed-${environment.id}`,
				description: message
			});
		}

		if (firstPage.pagination.totalItems > images.length) {
			toast.warning(m.security_scan_all_capped({ count: images.length, total: firstPage.pagination.totalItems }));
		}

		if (images.length === 0) {
			toast.info(m.security_no_images_to_scan());
			isLoading.scanningAll = false;
			return;
		}

		scanProgress = { current: 0, total: images.length };

		const batchIds = new SvelteMap<string, string>();
		const BATCH_SIZE = 3;
		let succeeded = 0;
		let failed = 0;

		for (let i = 0; i < images.length; i += BATCH_SIZE) {
			if (destroyed || !vulnerabilityManagementEnabled || requestedScope !== scopeKey()) return;
			const batch = images.slice(i, i + BATCH_SIZE);

			await Promise.all(
				batch.map(async (image) => {
					const batchId = batchIds.get(image.environmentId) ?? streamCacheBuster();
					batchIds.set(image.environmentId, batchId);
					const scanned = await tryCatch(
						runWithActivityBatchId(batchId, () => vulnerabilityService.scanImage(image.id, image.environmentId))
					);
					if (scanned.error !== null) {
						console.error(`Failed to scan image ${image.id}:`, scanned.error);
						failed++;
					} else if (
						scanned.data.status === 'completed' ||
						scanned.data.status === 'scanning' ||
						scanned.data.status === 'pending'
					) {
						succeeded++;
					} else {
						failed++;
					}
					scanProgress.current++;
				})
			);
		}

		if (failed === 0 && skipped.length > 0) {
			toast.warning(m.security_scan_all_success({ count: succeeded }));
		} else if (failed === 0) {
			toast.success(m.security_scan_all_success({ count: succeeded }));
		} else if (succeeded === 0) {
			toast.error(m.security_scan_all_failed({ count: failed }));
		} else {
			toast.warning(m.security_scan_all_partial({ succeeded, failed }));
		}

		await refreshAll();
	}

	async function scanAllImages() {
		if (!vulnerabilityManagementEnabled || isLoading.scanningAll) return;

		const requestedScope = scopeKey();
		isLoading.scanningAll = true;
		scanProgress = { current: 0, total: 0 };

		try {
			const scanned = await tryCatch(scanImagesInScope(requestedScope));
			if (scanned.error !== null) {
				console.error('Error during scan all:', scanned.error);
				toast.error(m.security_scan_all_error(), { description: extractApiErrorMessage(scanned.error) });
			}
		} finally {
			isLoading.scanningAll = false;
			scanProgress = { current: 0, total: 0 };
		}
	}

	const scopeKey = () => environmentStore.shownKey;
	// A pick must not carry over to environments the list no longer shows.
	watch(
		scopeKey,
		() => {
			selectedVulnerabilityIds = [];
		},
		{ lazy: true }
	);
	watch(
		() => vulnerabilityManagementEnabled,
		(enabled, wasEnabled) => {
			if (enabled && wasEnabled === false) void refreshAll(true);
		}
	);
	const canScanVuln = $derived(
		vulnerabilityManagementEnabled &&
			vulnerabilityEnvironments().some(
				(env) => hasPermission('vulnerabilities:scan', env.id) && hasPermission('images:list', env.id)
			)
	);

	const actionButtons: ActionButton[] = $derived.by(() => {
		const buttons: ActionButton[] = [];
		if (canScanVuln) {
			buttons.push({
				id: 'scan-all',
				action: 'inspect',
				placement: 'primary',
				label: m.security_scan_all(),
				loadingLabel: `${m.scanning()} (${scanProgress.current}/${scanProgress.total})`,
				onclick: scanAllImages,
				loading: isLoading.scanningAll,
				disabled: isLoading.scanningAll || isLoading.refreshing,
				icon: InspectIcon
			});
		}
		buttons.push({
			id: 'refresh',
			action: 'refresh',
			placement: 'secondary',
			iconOnly: true,
			label: m.common_refresh(),
			onclick: () => refreshAll(),
			loading: isLoading.refreshing,
			disabled: isLoading.refreshing || isLoading.scanningAll
		});
		return buttons;
	});
</script>

{#snippet vulnerabilitiesEmptyState()}
	{#if overview?.drivers.imagesTotal === 0}
		<EmptyState
			icon={ImagesIcon}
			title={m.security_no_images_to_scan()}
			description={m.security_no_images_description()}
			actionLabel={hasShownPermission('images:pull') ? m.images_pull_image() : undefined}
			actionHref="/images"
		/>
	{:else if overview?.drivers.imagesScanned === 0}
		<EmptyState
			icon={SearchIcon}
			title={m.security_not_scanned_title()}
			description={m.security_not_scanned_description()}
		/>
	{:else if !showIgnored && !fixAvailable && vulnerabilities.pagination.totalItems === 0}
		<EmptyState
			icon={ShieldCheckIcon}
			title={m.vuln_no_vulnerabilities()}
			description={m.security_no_findings_description()}
		/>
	{:else}
		<EmptyState title={m.common_no_results_found()} description={m.common_no_results_hint()} />
	{/if}
{/snippet}

<ResourcePageLayout title={m.security()} actionButtons={vulnerabilityManagementEnabled ? actionButtons : []}>
	{#snippet mainContent()}
		{#if !vulnerabilityManagementEnabled}
			<FeatureDisabled environmentId={destinationEnvironmentId('', 'vulnerabilities:list')} />
		{:else}
			<Tabs.Root value={activeTab}>
				<div class="flex flex-wrap items-center justify-between gap-2">
					<TabBar items={securityTabItems} onValueChange={handleTabChange} />
				</div>
				<Tabs.Content value="overview" class="mt-4">
					{#if overview}
						<SecurityOverview {overview} onRetry={refreshOverview} onSelectVulnerability={showVulnerability} />
					{:else if overviewQuery.error}
						<Alert.Root variant="warning-subtle" size="sm" icon={AlertIcon}>
							<div class="flex flex-wrap items-center justify-between gap-2">
								<Alert.Description>{extractApiErrorMessage(overviewQuery.error)}</Alert.Description>
								<ArcaneButton action="refresh" customLabel={m.common_retry()} onClickPromise={refreshOverview} />
							</div>
						</Alert.Root>
					{/if}
				</Tabs.Content>
				<Tabs.Content value="vulnerabilities" class="mt-4">
					{#if overview}
						<div class="mb-3 flex flex-wrap items-center gap-x-5 gap-y-1.5 text-xs text-muted-foreground">
							<span>
								{m.security_images_scanned()}:
								<span class="font-medium text-foreground tabular-nums">
									{overview.drivers.imagesScanned}/{overview.drivers.imagesTotal}
								</span>
							</span>
							{#each severityItems as item (item.key)}
								<span class="flex items-center gap-1.5">
									<span class="{item.barClass} size-1.5 shrink-0 rounded-full" aria-hidden="true"></span>
									<span class="font-semibold text-foreground tabular-nums">{item.count}</span>
									{item.label}
								</span>
							{/each}
						</div>
					{/if}
					{#key vulnerabilitySession}
						<SecurityVulnerabilityTable
							emptyState={vulnerabilitiesEmptyState}
							{vulnerabilities}
							bind:requestOptions
							bind:selectedIds={selectedVulnerabilityIds}
							{showIgnored}
							onToggleIgnored={toggleIgnored}
							{fixAvailable}
							onToggleFixAvailable={ignoreUnfixed.everywhere ? undefined : toggleFixAvailable}
							onRetry={() => vulnerabilitiesQuery.refetch()}
						/>
					{/key}
				</Tabs.Content>
				<Tabs.Content value="patches" class="mt-4">
					{#if containerdStoreCheck.missingEnvironments.length > 0}
						<Alert.Root
							variant="warning-subtle"
							icon={AlertIcon}
							heading={m.containerd_image_store_required()}
							description={m.image_patching_requires_containerd_environments_description({
								environments: containerdStoreCheck.missingEnvironments.map((env) => env.name).join(', ')
							})}
							class="mb-3"
						/>
					{/if}
					{#if patchTargetsQuery.error}
						<Alert.Root variant="warning-subtle" size="sm" icon={AlertIcon} class="mb-3">
							<div class="flex flex-wrap items-center justify-between gap-2">
								<Alert.Description>{extractApiErrorMessage(patchTargetsQuery.error)}</Alert.Description>
								<ArcaneButton action="refresh" customLabel={m.common_retry()} onClickPromise={loadPatches} />
							</div>
						</Alert.Root>
					{/if}
					<SecurityPatchTable
						targets={patchTargets}
						bind:requestOptions={patchRequestOptions}
						onRetry={() => patchTargetsQuery.refetch()}
					/>
				</Tabs.Content>
				<Tabs.Content value="deployments" class="mt-4">
					{#key scope}
						<PatchDeployments environments={deploymentEnvironments} />
					{/key}
				</Tabs.Content>
			</Tabs.Root>
		{/if}
	{/snippet}
</ResourcePageLayout>
