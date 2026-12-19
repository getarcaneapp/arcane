<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { createMutation, createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import VariableFormSheet from '#lib/components/sheets/variable-form-sheet.svelte';
	import { TabBar } from '#lib/components/tab-bar/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import { ApiKeyIcon, LockIcon, VariableIcon } from '#lib/icons/index.js';
	import { ResourcePageLayout, type ActionButton } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { providerListQuery } from '#lib/query/providers.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { variableListQuery } from '#lib/query/variables.js';
	import { providerService } from '#lib/services/provider-service.js';
	import { variableService } from '#lib/services/variable-service.js';
	import type { GlobalVariable, EnvironmentSyncStatus } from '#lib/types/env.js';
	import type { Provider } from '#lib/types/provider.js';
	import { GLOBAL_SCOPE } from '#lib/types/role.js';
	import type { GlobalVariableCreate, GlobalVariableUpdate } from '#lib/types/ui/env.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import SecretTable from './components/secret-table.svelte';
	import VariableTable from './components/variable-table.svelte';

	type VariableFormPayload =
		| { mode: 'create'; variable: GlobalVariableCreate }
		| { mode: 'edit'; id: string; variable: GlobalVariableUpdate }
		| { mode: 'bulk'; variables: GlobalVariableCreate[] };

	let { data } = $props();

	const queryClient = useQueryClient();

	const variablesQuery = createQuery(() => ({ ...variableListQuery(), enabled: data.showVariables }));
	const variables = $derived(variablesQuery.data ?? data.variables);
	const plainVariables = $derived(variables.filter((variable) => !variable.isSecret));
	let isSheetOpen = $state(false);
	let variableSession = $state(0);
	let variableToEdit = $state<GlobalVariable | null>(null);
	let defaultSecret = $state(false);

	const providersQuery = createQuery(() => ({ ...providerListQuery(), enabled: data.showProviders }));
	const providers = $derived(providersQuery.data ?? data.providers);
	const refreshingIds = $state<Record<string, boolean>>({});

	const showSecrets = $derived(data.showVariables || data.showProviders);
	const showTabs = $derived(data.showVariables && showSecrets);
	const urlTab = useUrlTab({
		tabs: () => [
			{ value: 'variables', label: m.variables_title(), icon: VariableIcon, visible: data.showVariables },
			{ value: 'secrets', label: m.secrets(), icon: LockIcon, visible: showSecrets }
		],
		defaultTab: () => (data.showVariables ? 'variables' : 'secrets'),
		ready: () => showTabs
	});

	const canCreateVariables = $derived(hasPermission('variables:create', GLOBAL_SCOPE));

	function reportSyncResults(results?: EnvironmentSyncStatus[]) {
		const failed = results?.filter((result) => result.status === 'error') ?? [];
		if (failed.length > 0) {
			toast.warning(
				m.sync_failed_environments({
					envs: failed.map((result) => result.environmentName || result.environmentId).join(', ')
				})
			);
		}
	}

	function openCreateSheet(asSecret = false) {
		variableToEdit = null;
		defaultSecret = asSecret;
		variableSession += 1;
		isSheetOpen = true;
	}

	function openEditSheet(variable: GlobalVariable) {
		variableToEdit = variable;
		defaultSecret = variable.isSecret;
		variableSession += 1;
		isSheetOpen = true;
	}

	function openProviderSettings(provider: Provider) {
		void goto(`${resolve('/(app)/variables/providers')}?edit=${encodeURIComponent(provider.id)}`);
	}

	const saveVariableMutation = createMutation(() => ({
		mutationFn: (payload: VariableFormPayload) => {
			switch (payload.mode) {
				case 'edit':
					return variableService.update(payload.id, payload.variable);
				case 'bulk':
					return variableService.createMany(payload.variables);
				default:
					return variableService.create(payload.variable);
			}
		},
		onSuccess: async (response, payload) => {
			await queryClient.invalidateQueries({ queryKey: queryKeys.variables.all });
			if (payload.mode === 'bulk') {
				toast.success(m.count_variables_created({ count: payload.variables.length }));
			} else if (payload.mode === 'edit') {
				toast.success(m.common_update_success({ resource: m.variable() }));
			} else {
				toast.success(m.common_create_success({ resource: m.variable() }));
			}
			reportSyncResults(response?.syncResults);
			isSheetOpen = false;
		},
		onError: async (error, payload) => {
			let headline = m.common_create_failed({ resource: m.variable() });
			if (payload.mode === 'edit') {
				headline = m.common_update_failed({ resource: m.variable() });
			}
			toast.error(headline, { description: extractApiErrorMessage(error) });
			await queryClient.invalidateQueries({ queryKey: queryKeys.variables.all });
		}
	}));

	const deleteVariableMutation = createMutation(() => ({
		mutationFn: (variable: GlobalVariable) => variableService.delete(variable.id),
		onSuccess: async (response) => {
			await queryClient.invalidateQueries({ queryKey: queryKeys.variables.all });
			toast.success(m.common_delete_success({ resource: m.variable() }));
			reportSyncResults(response?.syncResults);
		},
		onError: async (error) => {
			toast.error(m.common_delete_failed({ resource: m.variable() }), { description: extractApiErrorMessage(error) });
			await queryClient.invalidateQueries({ queryKey: queryKeys.variables.all });
		}
	}));

	async function handleSheetSubmit(payload: VariableFormPayload): Promise<Error | null> {
		const result = await tryCatch(saveVariableMutation.mutateAsync(payload));
		return result.error;
	}

	function handleDelete(variable: GlobalVariable) {
		openConfirmDialog({
			title: m.common_delete_title({ resource: m.variable() }),
			message: m.common_delete_confirm({ resource: variable.key }),
			confirm: {
				label: m.common_delete(),
				destructive: true,
				action: async () => {
					await tryCatch(deleteVariableMutation.mutateAsync(variable));
				}
			}
		});
	}

	async function refreshProvider(provider: Provider) {
		if (refreshingIds[provider.id]) return;
		refreshingIds[provider.id] = true;
		const result = await tryCatch(providerService.refresh(provider.id));
		refreshingIds[provider.id] = false;
		await handleApiResultWithCallbacks({
			result,
			message: m.common_refresh_failed({ resource: provider.name }),
			onSuccess: (response) => {
				toast.success(m.common_refresh_success({ resource: provider.name }));
				reportSyncResults(response.syncResults);
			}
		});
	}

	async function refreshProviders(targets: Provider[]) {
		await Promise.all(targets.map(refreshProvider));
		await queryClient.invalidateQueries({ queryKey: queryKeys.providers.all });
	}

	const actionButtons = $derived.by<ActionButton[]>(() => {
		const buttons: ActionButton[] = [];
		const isSecretsTab = !showTabs || urlTab.value === 'secrets';
		if (canCreateVariables) {
			buttons.push({
				id: 'create',
				action: 'create',
				placement: 'primary',
				label: m.common_add_button({ resource: isSecretsTab ? m.secret() : m.variable() }),
				onclick: () => openCreateSheet(isSecretsTab)
			});
		}
		if (data.showProviders && isSecretsTab && hasPermission('variables:providers:refresh', GLOBAL_SCOPE)) {
			const enabled = providers.filter((provider) => provider.enabled);
			if (enabled.length > 0) {
				const refreshing = enabled.some((provider) => refreshingIds[provider.id]);
				buttons.push({
					id: 'refresh-providers',
					action: 'refresh',
					label: enabled.length === 1 ? m.refresh_provider() : m.refresh_providers(),
					loading: refreshing,
					disabled: refreshing,
					onclick: () => refreshProviders(enabled)
				});
			}
		}
		if (data.showProviders) {
			buttons.push({
				id: 'manage-providers',
				action: 'edit',
				label: m.providers(),
				icon: ApiKeyIcon,
				onclick: () => goto(resolve('/(app)/variables/providers'))
			});
		}
		return buttons;
	});
</script>

{#snippet variablesContent()}
	<VariableTable variables={plainVariables} environments={data.environments} onEdit={openEditSheet} onDelete={handleDelete} />
{/snippet}

{#snippet secretsContent()}
	<SecretTable
		{variables}
		{providers}
		environments={data.environments}
		{refreshingIds}
		onEditVariable={openEditSheet}
		onDeleteVariable={handleDelete}
		onEditProvider={openProviderSettings}
		onRefreshProvider={(provider) => refreshProviders([provider])}
	/>
{/snippet}

<ResourcePageLayout title={m.variables_and_secrets()} {actionButtons}>
	{#snippet mainContent()}
		{#if showTabs}
			<Tabs.Root value={urlTab.value}>
				<div class="pb-6">
					<TabBar items={urlTab.items} onValueChange={urlTab.select} />
				</div>

				<Tabs.Content value="variables">
					{@render variablesContent()}
				</Tabs.Content>

				<Tabs.Content value="secrets">
					{@render secretsContent()}
				</Tabs.Content>
			</Tabs.Root>
		{:else}
			{@render secretsContent()}
		{/if}
	{/snippet}

	{#snippet additionalContent()}
		{#if variableSession > 0}
			{#key variableSession}
				<VariableFormSheet
					bind:open={isSheetOpen}
					bind:variableToEdit
					environments={data.environments}
					existingVariables={variables}
					{defaultSecret}
					isLoading={saveVariableMutation.isPending}
					onSubmit={handleSheetSubmit}
				/>
			{/key}
		{/if}
	{/snippet}
</ResourcePageLayout>
