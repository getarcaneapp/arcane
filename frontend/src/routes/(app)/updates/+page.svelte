<script lang="ts">
	import { createMutation, createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { watch } from 'runed';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import EmptyState from '#lib/components/states/empty-state.svelte';
	import { TabBar, type TabItem } from '#lib/components/tab-bar/index.js';
	import Spinner from '#lib/components/ui/spinner/spinner.svelte';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import { ActivityIcon, ContainersIcon, ProjectsIcon } from '#lib/icons/index.js';
	import { ResourcePageLayout, type ActionButton } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { containerListQuery, invalidateContainerUpdateQueries } from '#lib/query/containers.js';
	import { updaterOverviewQuery } from '#lib/query/images.js';
	import { projectListQuery } from '#lib/query/projects.js';
	import { imageService } from '#lib/services/image-service.js';
	import { activityStore } from '#lib/stores/activity.store.svelte.js';
	import { environmentStore, type EnvironmentRef } from '#lib/stores/environment.store.svelte.js';
	import type { ContainerListRequestOptions } from '#lib/types/ui/container.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { createContainerUpdateActivityTracker } from '#lib/utils/container-update-activities.js';
	import { ensureStandaloneContainerUpdatesFilter, ensureUpdatesFilter } from '#lib/utils/docker.js';
	import {
		actAcrossEnvironments,
		actionEnvironments,
		hasShownPermission,
		listScopes,
		readableEnvironments
	} from '#lib/utils/environments.js';
	import { scopedQueryOptions } from '#lib/utils/resource-list-page.svelte.js';
	import { confirmAndApplyAllUpdates } from '#lib/utils/update-actions.js';

	import ContainerUpdatesTable from './components/container-updates-table.svelte';
	import ProjectUpdatesTable from './components/project-updates-table.svelte';
	import UpdatesOverview from './components/updates-overview.svelte';

	let { data } = $props();
	const queryClient = useQueryClient();

	let containerRequestOptions = $state<ContainerListRequestOptions>(untrack(() => data.containerRequestOptions));
	let projectRequestOptions = $state<SearchPaginationSortRequest>(untrack(() => data.projectRequestOptions));
	const scope = $derived(environmentStore.shownKey);

	// The page loader already populated these keys, so no initialData is needed.
	// Previous rows are kept only within the same environment, and results are
	// tagged with their environment so a switch never shows another's rows.
	const containersQuery = createQuery(() =>
		scopedQueryOptions(scope, {
			...containerListQuery(
				scope,
				readableEnvironments('containers:list'),
				ensureStandaloneContainerUpdatesFilter(containerRequestOptions)
			),
			refetchOnMount: false
		})
	);

	const projectsQuery = createQuery(() =>
		scopedQueryOptions(scope, {
			...projectListQuery(scope, readableEnvironments('projects:list'), ensureUpdatesFilter(projectRequestOptions)),
			refetchOnMount: false
		})
	);

	const containers = $derived(containersQuery.data?.envId === scope ? containersQuery.data.value : null);
	const projects = $derived(projectsQuery.data?.envId === scope ? projectsQuery.data.value : null);

	const updateActivities = createContainerUpdateActivityTracker(
		() => environmentStore.shown.map((env) => env.id),
		() => void invalidateContainerUpdateQueries(queryClient, 'updates')
	);
	watch(
		() => scope,
		() => activityStore.subscribeActivities(updateActivities.observe)
	);

	// Ignoring a container changes its `autoUpdateEnabled` on every container
	// response for this environment. The table refetches its own rows afterwards,
	// so other cached lists are only marked stale here.
	async function invalidateContainerQueries() {
		const environmentIds = environmentStore.shown.map((env) => env.id);
		const ids = new Set(environmentIds);
		const scopes = new Set(listScopes(environmentIds));
		await Promise.all([
			queryClient.invalidateQueries({
				predicate: ({ queryKey: [domain, scope] }) =>
					domain === 'containers' && typeof scope === 'string' && scopes.has(scope),
				refetchType: 'none'
			}),
			queryClient.invalidateQueries({
				predicate: ({ queryKey: [domain, scope] }) =>
					domain === 'container' && typeof scope === 'string' && ids.has(scope)
			})
		]);
	}

	const checkUpdatesMutation = createMutation(() => ({
		mutationKey: ['updates', 'check-all', scope],
		mutationFn: (environments: EnvironmentRef[]) =>
			actAcrossEnvironments(environments, (scope, config) => imageService.checkAllImages(scope, config)),
		onSuccess: async (_result, environments) => {
			toast.success(m.images_update_check_completed());
			const environmentIds = environments.map((env) => env.id);
			const ids = new Set(environmentIds);
			const scopes = new Set(listScopes(environmentIds));
			await queryClient.invalidateQueries({
				predicate: ({ queryKey: [domain, scope] }) => {
					if (typeof scope !== 'string') return false;
					if (domain === 'containers' || domain === 'projects' || domain === 'images') return scopes.has(scope);
					return (domain === 'container' || domain === 'project' || domain === 'image') && ids.has(scope);
				}
			});
		},
		onError: (error) => {
			toast.error(m.images_update_check_failed(), { description: extractApiErrorMessage(error) });
		}
	}));

	const isChecking = $derived(checkUpdatesMutation.isPending);
	const containerCount = $derived(containers?.pagination?.totalItems ?? 0);
	const projectCount = $derived(projects?.pagination?.totalItems ?? 0);
	const totalAffectedResources = $derived(containerCount + projectCount);
	const canViewOverview = $derived(hasShownPermission('image-updates:list'));
	const tabItems: TabItem[] = $derived([
		...(canViewOverview ? [{ value: 'overview', label: m.common_overview(), icon: ActivityIcon }] : []),
		{
			value: 'containers',
			label: m.standalone_containers(),
			icon: ContainersIcon
		},
		{
			value: 'projects',
			label: m.projects_title(),
			icon: ProjectsIcon
		}
	]);
	type UpdateTab = 'overview' | 'containers' | 'projects';
	const urlTab = useUrlTab<UpdateTab>({
		validTabs: () => {
			const overviewTab: UpdateTab[] = canViewOverview ? ['overview'] : [];
			if (containerCount === 0 && projectCount > 0) return [...overviewTab, 'projects'];
			if (projectCount === 0 && containerCount > 0) return [...overviewTab, 'containers'];
			return [...overviewTab, 'containers', 'projects'];
		},
		// Pending updates come first; with nothing pending the page lands on the overview.
		defaultTab: () => {
			if (containerCount > 0) return 'containers';
			if (projectCount > 0) return 'projects';
			return canViewOverview ? 'overview' : 'containers';
		}
	});
	const effectiveTab = $derived(urlTab.value);

	let overviewDays = $state(30);
	const overviewQuery = createQuery(() => {
		const queryScope = scope;
		return {
			...updaterOverviewQuery(queryScope, readableEnvironments('image-updates:list'), overviewDays),
			placeholderData: (previous, query) => (query?.queryKey[1] === queryScope ? previous : undefined),
			enabled: effectiveTab === 'overview'
		};
	});

	const isRefreshing = $derived(
		(containersQuery.isFetching && !containersQuery.isPending) ||
			(projectsQuery.isFetching && !projectsQuery.isPending) ||
			(overviewQuery.isFetching && !overviewQuery.isPending)
	);

	async function refresh() {
		await Promise.all([
			containersQuery.refetch(),
			projectsQuery.refetch(),
			...(effectiveTab === 'overview' ? [overviewQuery.refetch()] : [])
		]);
	}

	// The run is synchronous server-side (bounded by the updater apply timeout),
	// so the button holds its spinner while the Activity Center streams progress.
	let isUpdatingAll = $state(false);

	function updateAll() {
		confirmAndApplyAllUpdates({
			setLoading: (loading) => (isUpdatingAll = loading),
			onRefresh: refresh
		});
	}

	function handleTabChange(value: string) {
		urlTab.select(value);
	}

	const actionButtons: ActionButton[] = $derived.by(() => {
		const buttons: ActionButton[] = [];
		if (hasShownPermission('image-updates:check')) {
			buttons.push({
				id: 'check-updates',
				action: 'inspect',
				label: m.images_check_updates(),
				loadingLabel: m.common_action_checking(),
				onclick: () => checkUpdatesMutation.mutate(actionEnvironments('image-updates:check')),
				loading: isChecking,
				disabled: isChecking
			});
		}
		if (hasShownPermission('image-updates:apply')) {
			buttons.push({
				id: 'update-all',
				action: 'update',
				placement: 'primary',
				label: m.update_all(),
				loadingLabel: m.common_action_updating(),
				onclick: updateAll,
				loading: isUpdatingAll,
				disabled: isUpdatingAll || totalAffectedResources === 0
			});
		}
		buttons.push({
			id: 'refresh',
			action: 'refresh',
			placement: 'secondary',
			iconOnly: true,
			label: m.common_refresh(),
			onclick: refresh,
			loading: isRefreshing,
			disabled: isRefreshing
		});
		return buttons;
	});
</script>

{#snippet loadingState()}
	<div
		class="flex items-center justify-center gap-2 py-12 text-sm text-muted-foreground"
		role="status"
		aria-live="polite"
	>
		<Spinner tone="muted" />
		<span>{m.common_loading()}</span>
	</div>
{/snippet}

<ResourcePageLayout title={m.updates()} {actionButtons}>
	{#snippet mainContent()}
		<div class="space-y-6">
			<Tabs.Root value={effectiveTab}>
				<TabBar items={tabItems} onValueChange={handleTabChange} />

				<Tabs.Content value="overview" class="mt-4">
					{#if overviewQuery.data}
						<UpdatesOverview
							overview={overviewQuery.data}
							days={overviewDays}
							onDaysChange={(days) => (overviewDays = days)}
							onRetry={async () => {
								await overviewQuery.refetch();
							}}
						/>
					{:else if overviewQuery.isError}
						<EmptyState
							icon={ActivityIcon}
							title={m.common_load_failed({ resource: m.common_overview() })}
							description={extractApiErrorMessage(overviewQuery.error)}
							actionLabel={m.common_retry()}
							onAction={() => overviewQuery.refetch()}
						/>
					{:else}
						{@render loadingState()}
					{/if}
				</Tabs.Content>

				<Tabs.Content value="containers" class="mt-4">
					{#key `${scope}-containers`}
						{#if containersQuery.isError}
							<EmptyState
								icon={ContainersIcon}
								title={m.common_load_failed({ resource: m.standalone_containers() })}
								description={extractApiErrorMessage(containersQuery.error)}
								actionLabel={m.common_retry()}
								onAction={() => containersQuery.refetch()}
							/>
						{:else if containers}
							<ContainerUpdatesTable
								{containers}
								bind:requestOptions={containerRequestOptions}
								onAutoUpdateChanged={invalidateContainerQueries}
								onActivityAccepted={updateActivities.accept}
								onRetry={() => containersQuery.refetch()}
							/>
						{:else}
							{@render loadingState()}
						{/if}
					{/key}
				</Tabs.Content>

				<Tabs.Content value="projects" class="mt-4">
					{#key `${scope}-projects`}
						{#if projectsQuery.isError}
							<EmptyState
								icon={ProjectsIcon}
								title={m.common_load_failed({ resource: m.projects_title() })}
								description={extractApiErrorMessage(projectsQuery.error)}
								actionLabel={m.common_retry()}
								onAction={() => projectsQuery.refetch()}
							/>
						{:else if projects}
							<ProjectUpdatesTable
								{projects}
								bind:requestOptions={projectRequestOptions}
								onRetry={() => projectsQuery.refetch()}
							/>
						{:else}
							{@render loadingState()}
						{/if}
					{/key}
				</Tabs.Content>
			</Tabs.Root>
		</div>
	{/snippet}
</ResourcePageLayout>
