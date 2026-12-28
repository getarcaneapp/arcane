<script lang="ts">
	import { afterNavigate, goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import type { Provider, ProviderInput } from '@getarcaneapp/types';
	import * as Tabs from '@getarcaneapp/ui/tabs';
	import { createMutation, createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import ProviderFormSheet from '#lib/components/sheets/provider-form-sheet.svelte';
	import { TabBar } from '#lib/components/tab-bar/index.js';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import { ApiKeyIcon, CalendarIcon } from '#lib/icons/index.js';
	import { ResourcePageLayout, type ActionButton } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { providerListQuery } from '#lib/query/providers.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { providerService } from '#lib/services/provider-service.js';
	import { GLOBAL_SCOPE } from '#lib/types/ui/role.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import ProviderRefreshSettings from '../components/provider-refresh-settings.svelte';
	import ProviderTable from '../components/provider-table.svelte';
	import { refreshProvider, reportSyncResults } from '../provider-sync.js';

	type ProviderFormPayload =
		| { mode: 'create'; provider: ProviderInput }
		| { mode: 'edit'; id: string; provider: ProviderInput };

	let { data } = $props();

	const queryClient = useQueryClient();

	const providersQuery = createQuery(() => providerListQuery());
	const providers = $derived(providersQuery.data ?? data.providers);
	const isRefreshing = $derived(providersQuery.isFetching && !providersQuery.isPending);

	let isProviderSheetOpen = $state(false);
	let providerSession = $state(0);
	let providerToEdit = $state.raw<Provider | null>(null);
	const refreshingIds = $state<Record<string, boolean>>({});

	const canCreateProviders = $derived(hasPermission('variables:providers:create', GLOBAL_SCOPE));
	const showSchedule = $derived(providers.length > 0 || hasPermission('settings:read', GLOBAL_SCOPE));
	const urlTab = useUrlTab({
		tabs: () => [
			{ value: 'providers', label: m.providers(), icon: ApiKeyIcon },
			{ value: 'schedule', label: m.jobs_schedule(), icon: CalendarIcon, visible: showSchedule }
		],
		defaultTab: () => 'providers',
		ready: () => showSchedule
	});

	function openCreateProviderSheet() {
		providerToEdit = null;
		providerSession += 1;
		isProviderSheetOpen = true;
	}

	function openEditProviderSheet(provider: Provider) {
		providerToEdit = provider;
		providerSession += 1;
		isProviderSheetOpen = true;
	}

	afterNavigate(() => {
		const editId = page.url.searchParams.get('edit');
		if (!editId) return;
		const target = providers.find((provider) => provider.id === editId);
		if (target) {
			openEditProviderSheet(target);
		}
		void goto(resolve('/(app)/variables/providers'), { replace: true, reset: false });
	});

	const saveProviderMutation = createMutation(() => ({
		mutationFn: (payload: ProviderFormPayload) => {
			if (payload.mode === 'edit') {
				return providerService.update(payload.id, payload.provider);
			}
			return providerService.create(payload.provider);
		},
		onSuccess: async (response, payload) => {
			await queryClient.invalidateQueries({ queryKey: queryKeys.providers.all });
			if (payload.mode === 'edit') {
				toast.success(m.common_update_success({ resource: m.provider() }));
			} else {
				toast.success(m.common_create_success({ resource: m.provider() }));
			}
			reportSyncResults(response?.syncResults);
			isProviderSheetOpen = false;
		},
		onError: async (error, payload) => {
			let headline = m.common_create_failed({ resource: m.provider() });
			if (payload.mode === 'edit') {
				headline = m.common_update_failed({ resource: m.provider() });
			}
			toast.error(headline, { description: extractApiErrorMessage(error) });
			await queryClient.invalidateQueries({ queryKey: queryKeys.providers.all });
		}
	}));

	const deleteProviderMutation = createMutation(() => ({
		mutationFn: (provider: Provider) => providerService.delete(provider.id),
		onSuccess: async (response) => {
			await queryClient.invalidateQueries({ queryKey: queryKeys.providers.all });
			toast.success(m.common_delete_success({ resource: m.provider() }));
			reportSyncResults(response?.syncResults);
		},
		onError: async (error) => {
			toast.error(m.common_delete_failed({ resource: m.provider() }), { description: extractApiErrorMessage(error) });
			await queryClient.invalidateQueries({ queryKey: queryKeys.providers.all });
		}
	}));

	async function handleProviderSheetSubmit(payload: ProviderFormPayload): Promise<Error | null> {
		const result = await tryCatch(saveProviderMutation.mutateAsync(payload));
		return result.error;
	}

	function handleProviderDelete(provider: Provider) {
		openConfirmDialog({
			title: m.common_delete_title({ resource: m.provider() }),
			message: m.common_delete_confirm({ resource: provider.name }),
			confirm: {
				label: m.common_delete(),
				destructive: true,
				action: async () => {
					await tryCatch(deleteProviderMutation.mutateAsync(provider));
				}
			}
		});
	}

	async function handleProviderRefresh(provider: Provider) {
		await refreshProvider(provider, refreshingIds);
		await queryClient.invalidateQueries({ queryKey: queryKeys.providers.all });
	}

	const actionButtons = $derived.by<ActionButton[]>(() => {
		const buttons: ActionButton[] = [];
		if (urlTab.value === 'schedule') return buttons;
		if (canCreateProviders) {
			buttons.push({
				id: 'create',
				action: 'create',
				placement: 'primary',
				label: m.common_add_button({ resource: m.provider() }),
				onclick: openCreateProviderSheet
			});
		}
		buttons.push({
			id: 'refresh',
			action: 'refresh',
			placement: 'secondary',
			iconOnly: true,
			label: m.common_refresh(),
			onclick: () => providersQuery.refetch(),
			loading: isRefreshing,
			disabled: providersQuery.isFetching
		});
		return buttons;
	});
</script>

<ResourcePageLayout title={m.providers()} {actionButtons}>
	{#snippet mainContent()}
		<Tabs.Root value={urlTab.value}>
			{#if showSchedule}
				<div class="pb-6">
					<TabBar items={urlTab.items} onValueChange={urlTab.select} />
				</div>
			{/if}
			<Tabs.Content value="providers">
				<ProviderTable
					{providers}
					environments={data.environments}
					{refreshingIds}
					onEdit={openEditProviderSheet}
					onRefresh={handleProviderRefresh}
					onDelete={handleProviderDelete}
				/>
			</Tabs.Content>
			<Tabs.Content value="schedule"><ProviderRefreshSettings {providers} /></Tabs.Content>
		</Tabs.Root>
	{/snippet}

	{#snippet additionalContent()}
		{#if providerSession > 0}
			{#key providerSession}
				<ProviderFormSheet
					bind:open={isProviderSheetOpen}
					{providerToEdit}
					environments={data.environments}
					isLoading={saveProviderMutation.isPending}
					onSubmit={handleProviderSheetSubmit}
				/>
			{/key}
		{/if}
	{/snippet}
</ResourcePageLayout>
