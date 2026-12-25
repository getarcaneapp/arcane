<script lang="ts">
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';

	import PodmanSecretFormSheet from '#lib/components/sheets/podman-secret-form-sheet.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import SwarmKvTable from '#lib/components/swarm/swarm-kv-table.svelte';
	import { LockIcon } from '#lib/icons/index.js';
	import { ResourcePageLayout, type ActionButton, type StatCardConfig } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { podmanSecretListQuery } from '#lib/query/podman.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { podmanService } from '#lib/services/podman-service.js';
	import type { PodmanSecret } from '#lib/types/podman.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import type { EnvironmentRow } from '#lib/utils/environments.js';
	import { shownPodmanEnvironments } from '#lib/utils/podman.js';
	import { ResourceListPageState, scopedQueryOptions } from '#lib/utils/resource-list-page.svelte.js';
	import type { KvTableResource } from '#lib/utils/swarm-kv.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let { data } = $props();
	const queryClient = useQueryClient();

	const pageState = new ResourceListPageState(untrack(() => data.requestOptions));
	const podmanEnvironments = $derived(shownPodmanEnvironments(data.podmanStatuses, 'podman-secrets:list'));
	const canCreate = $derived(podmanEnvironments.some((env) => hasPermission('podman-secrets:create', env.id)));
	let isSheetOpen = $state(false);
	let sheetSession = $state(0);
	let secretToEdit = $state.raw<EnvironmentRow<PodmanSecret> | null>(null);

	const secretResource: KvTableResource<PodmanSecret> = {
		persistKey: 'arcane-podman-secrets-table',
		permissions: { read: 'podman-secrets:read', delete: 'podman-secrets:delete' },
		icon: LockIcon,
		resource: m.swarm_secret,
		deleteConfirm: (name) => m.swarm_secrets_delete_confirm({ name }),
		deleteSuccess: (name) => m.swarm_secrets_delete_success({ name }),
		deleteFailed: (name) => m.swarm_secrets_delete_failed({ name }),
		name: (item) => item.spec.name,
		labels: (item) => item.spec.labels,
		driver: { value: (item) => item.spec.driver.name, sortable: true },
		mobileFields: ['id', 'driver'],
		remove: (item) => podmanService.removeSecret(item.spec.name, item.environmentId),
		listKey: (scope) => queryKeys.podman.secretsPrefix(scope)
	};

	const secretsQuery = createQuery(() =>
		scopedQueryOptions(
			pageState.scope,
			podmanSecretListQuery(pageState.scope, podmanEnvironments, pageState.requestOptions)
		)
	);

	const resourcesReady = $derived(secretsQuery.data?.envId === pageState.scope);
	const secrets = $derived(secretsQuery.data?.value ?? data.secrets);

	function openSheet(secret: EnvironmentRow<PodmanSecret> | null) {
		secretToEdit = secret;
		sheetSession += 1;
		isSheetOpen = true;
	}

	async function openEditSheet(secret: EnvironmentRow<PodmanSecret>) {
		if (!hasPermission('podman-secrets:read', secret.environmentId)) return;
		await handleApiResultWithCallbacks({
			result: await tryCatch(podmanService.getSecret(secret.spec.name, secret.environmentId)),
			message: m.common_load_failed({ resource: `${m.swarm_secret()} "${secret.spec.name}"` }),
			onSuccess: (latest) => openSheet({ ...secret, ...latest })
		});
	}

	async function handleSaved() {
		isSheetOpen = false;
		await queryClient.invalidateQueries({ queryKey: queryKeys.podman.secretsPrefix(pageState.scope) });
	}

	const isRefreshing = $derived(secretsQuery.isFetching && !secretsQuery.isPending);

	const actionButtons: ActionButton[] = $derived.by(() => {
		const buttons: ActionButton[] = [];
		if (canCreate) {
			buttons.push({
				id: 'create',
				action: 'create',
				placement: 'primary',
				label: m.create_secret(),
				onclick: () => openSheet(null)
			});
		}
		buttons.push({
			id: 'refresh',
			action: 'refresh',
			placement: 'secondary',
			iconOnly: true,
			label: m.common_refresh(),
			onclick: () => secretsQuery.refetch(),
			loading: isRefreshing,
			disabled: secretsQuery.isFetching
		});
		return buttons;
	});

	const statCards: StatCardConfig[] = $derived([
		{
			title: m.podman_secrets_title(),
			value: resourcesReady ? (secrets.pagination?.totalItems ?? secrets.data.length) : 0,
			icon: LockIcon,
			iconColor: 'text-info'
		}
	]);
</script>

<ResourcePageLayout title={m.podman_secrets_title()} {actionButtons} {statCards}>
	{#snippet mainContent()}
		{#if resourcesReady}
			{#key pageState.scope}
				<SwarmKvTable
					resource={secretResource}
					items={secrets}
					scope={pageState.scope}
					bind:requestOptions={pageState.requestOptions}
					onRetry={() => secretsQuery.refetch()}
					onEdit={openEditSheet}
				>
					{#snippet emptyState()}
						<EmptyState icon={LockIcon} title={m.no_secrets_yet()} description={m.podman_secrets_subtitle()} />
					{/snippet}
				</SwarmKvTable>
			{/key}
		{/if}
	{/snippet}

	{#snippet additionalContent()}
		{#if sheetSession > 0}
			{#key sheetSession}
				<PodmanSecretFormSheet
					bind:open={isSheetOpen}
					environments={podmanEnvironments}
					existing={secretToEdit}
					onSaved={handleSaved}
				/>
			{/key}
		{/if}
	{/snippet}
</ResourcePageLayout>
