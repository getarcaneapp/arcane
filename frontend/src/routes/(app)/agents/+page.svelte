<script lang="ts">
	import { dev } from '$app/env';
	import { afterNavigate } from '$app/navigation';
	import { page } from '$app/state';
	import * as Tabs from '@getarcaneapp/ui/tabs';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { SvelteSet } from 'svelte/reactivity';

	import UpdateAllDialog from '#lib/components/dialogs/update-all-dialog.svelte';
	import NewEnvironmentSheet from '#lib/components/sheets/new-environment-sheet.svelte';
	import { TabBar } from '#lib/components/tab-bar/index.js';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import { ApiKeyIcon, DownloadIcon, EnvironmentsIcon, MonitorIcon, UpdateIcon } from '#lib/icons/index.js';
	import { ResourcePageLayout, type ActionButton } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { environmentListQuery } from '#lib/query/environments.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { environmentManagementService } from '#lib/services/env-mgmt-service.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import { GLOBAL_SCOPE } from '#lib/types/ui/role.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { downloadFromUrl } from '#lib/utils/browser-download.js';
	import { bulkConfirmAndRun } from '#lib/utils/bulk-actions.js';
	import { hasShownPermission } from '#lib/utils/environments.js';
	import { ResourceListPageState } from '#lib/utils/resource-list-page.svelte.js';

	import EnrollmentTokensTab from './components/enrollment-tokens-tab.svelte';
	import EnvironmentTable from './components/environment-table.svelte';
	import ManagersTab from './components/managers-tab.svelte';

	let { data } = $props();
	const queryClient = useQueryClient();

	const pageState = new ResourceListPageState(untrack(() => data.environmentRequestOptions));
	const environmentsQuery = createQuery(() => ({
		...environmentListQuery(pageState.requestOptions),
		placeholderData: (previous) => previous
	}));
	const loadedEnvironments = $derived(environmentsQuery.data ?? data.environments);
	const liveEnvironments = $derived(
		new Map(environmentStore.available.map((environment) => [environment.id, environment]))
	);
	const environments = $derived({
		...loadedEnvironments,
		data: loadedEnvironments.data.map((environment) => liveEnvironments.get(environment.id) ?? environment)
	});
	let environmentSession = $state(0);
	let showUpdateAllDialog = $state(false);
	let isDeleting = $state(false);
	const isRefreshing = $derived(environmentsQuery.isFetching && !environmentsQuery.isPending);

	async function refresh() {
		const result = await environmentsQuery.refetch();
		if (result.isError) {
			toast.error(m.common_refresh_failed({ resource: m.environments_title() }), {
				description: extractApiErrorMessage(result.error)
			});
		}
	}

	const canCreateEnvironment = $derived(hasPermission('environments:create', GLOBAL_SCOPE));
	const canDeleteEnvironment = $derived(hasPermission('environments:delete', GLOBAL_SCOPE));
	const canManageManagers = $derived(userStore.isGlobalAdmin());
	const canUpdateEnvironments = $derived(hasShownPermission('system:upgrade'));

	const urlTab = useUrlTab({
		tabs: () => [
			{
				value: 'environments',
				label: m.environments_title(),
				icon: EnvironmentsIcon
			},
			{
				value: 'enrollment-tokens',
				label: m.enrollment_tokens(),
				icon: ApiKeyIcon,
				visible: canCreateEnvironment
			},
			{
				value: 'managers',
				label: m.managers(),
				icon: MonitorIcon,
				visible: canManageManagers
			}
		],
		defaultTab: () => 'environments'
	});

	function handleBulkDelete(ids: string[] = pageState.selectedIds) {
		if (ids.length === 0) return;
		const environmentIds = [...ids];
		const removedIds = new SvelteSet<string>();

		const message =
			environmentIds.length === 1
				? m.environments_remove_selected_message_one()
				: m.environments_remove_selected_message();
		const title =
			environmentIds.length === 1
				? m.common_remove_title({ resource: m.resource_environment_cap() })
				: m.environments_remove_selected_title({ count: environmentIds.length });
		const success =
			environmentIds.length === 1
				? m.common_remove_success({ resource: m.resource_environment_cap() })
				: m.common_bulk_remove_success({ count: environmentIds.length, resource: m.environments_title() });
		const failure =
			environmentIds.length === 1
				? m.common_remove_failed({ resource: m.resource_environment() })
				: m.common_bulk_remove_failed({ count: environmentIds.length, resource: m.environments_title() });
		bulkConfirmAndRun({
			ids: environmentIds,
			title,
			message,
			confirmLabel: m.common_remove(),
			destructive: true,
			run: async (id) => {
				await environmentManagementService.delete(id);
				removedIds.add(id);
			},
			messages: {
				success: () => success,
				partial: (success, total, failed) =>
					m.common_bulk_remove_partial({ success, total, failed, resource: m.environments_title() }),
				failure: () => failure
			},
			setLoading: (loading) => (isDeleting = loading),
			onComplete: async ({ success }) => {
				if (success === 0) return;
				environmentStore.setAvailable(
					environmentStore.available.filter((environment) => !removedIds.has(environment.id))
				);
				await queryClient.invalidateQueries({ queryKey: queryKeys.environments.all });
			},
			clearSelection: () => (pageState.selectedIds = []),
			sequential: true
		});
	}

	// Dev-only: `?updateAllDemo=1` opens the update-all dialog against a scripted fake
	// set of environments, so its progress and result states can be reviewed under `just dev` without
	// updating anything. `dev` is compiled out of production builds.
	const updateAllDemo = $derived(dev && page.url.searchParams.get('updateAllDemo') === '1');
	afterNavigate(() => {
		if (updateAllDemo) showUpdateAllDialog = true;
	});

	function onEnvironmentCreated() {
		pageState.isCreateDialogOpen = false;
		toast.success(m.common_create_success({ resource: m.resource_environment() }));
	}

	const actionButtons: ActionButton[] = $derived.by(() => {
		const buttons: ActionButton[] = [];
		if (pageState.selectedIds.length > 0 && canDeleteEnvironment) {
			buttons.push({
				id: 'remove-selected',
				action: 'remove',
				group: 'danger',
				destructive: true,
				label: m.common_remove_selected(),
				onclick: handleBulkDelete,
				loading: isDeleting,
				disabled: isDeleting
			});
		}
		if (canCreateEnvironment) {
			buttons.push({
				id: 'create',
				action: 'create',
				placement: 'primary',
				label: m.common_add_button({ resource: m.resource_environment_cap() }),
				onclick: () => {
					environmentSession += 1;
					pageState.isCreateDialogOpen = true;
				}
			});
		}
		if (canCreateEnvironment && settingsStore.runtime.agentMTLSManagerCAAvailable) {
			buttons.push({
				id: 'download-agent-ca',
				action: 'save',
				label: m.environments_download_agent_ca(),
				onclick: () => downloadFromUrl('/api/agent/mtls/ca'),
				icon: DownloadIcon
			});
		}
		if (canUpdateEnvironments) {
			buttons.push({
				id: 'update-all',
				action: 'update',
				label: m.update_all(),
				icon: UpdateIcon,
				onclick: () => (showUpdateAllDialog = true)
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
			disabled: environmentsQuery.isFetching
		});
		return buttons;
	});
</script>

<ResourcePageLayout title={m.environments_title()} {actionButtons}>
	{#snippet mainContent()}
		<Tabs.Root value={urlTab.value}>
			<div class="pb-6">
				<TabBar items={urlTab.items} onValueChange={urlTab.select} />
			</div>

			<Tabs.Content value="environments">
				<EnvironmentTable
					{environments}
					bind:selectedIds={pageState.selectedIds}
					bind:requestOptions={pageState.requestOptions}
					onRetry={() => environmentsQuery.refetch()}
					onDeleteSelected={handleBulkDelete}
					bulkDeleteLoading={isDeleting}
				/>
			</Tabs.Content>

			{#if canCreateEnvironment}
				<Tabs.Content value="enrollment-tokens">
					<EnrollmentTokensTab />
				</Tabs.Content>
			{/if}

			{#if canManageManagers}
				<Tabs.Content value="managers">
					<ManagersTab />
				</Tabs.Content>
			{/if}
		</Tabs.Root>
	{/snippet}

	{#snippet additionalContent()}
		{#if environmentSession > 0}
			{#key environmentSession}
				<NewEnvironmentSheet bind:open={pageState.isCreateDialogOpen} {onEnvironmentCreated} />
			{/key}
		{/if}
		<UpdateAllDialog bind:open={showUpdateAllDialog} debugDemo={updateAllDemo} onFinished={refresh} />
	{/snippet}
</ResourcePageLayout>
