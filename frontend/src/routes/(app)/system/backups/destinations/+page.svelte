<script lang="ts">
	import type { RemoteDestination, RemoteDestinationBody } from '@getarcaneapp/types';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import type { ActionButton } from '#lib/components/action-button-group/types.js';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import { EmptyState } from '#lib/components/states/index.js';
	import { CloudStorageIcon } from '#lib/icons/index.js';
	import { SettingsPageLayout } from '#lib/layouts/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { remoteDestinationListQuery } from '#lib/query/backups.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { remoteDestinationService } from '#lib/services/remote-destination-service.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import { GLOBAL_SCOPE } from '#lib/types/ui/role.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { discoverDestinationBackups } from '#lib/utils/backups.js';
	import { changedFields } from '#lib/utils/payload.js';
	import { ResourceListPageState } from '#lib/utils/resource-list-page.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import RemoteDestinationDialog from './components/remote-destination-dialog.svelte';
	import RemoteDestinationTable from './components/remote-destination-table.svelte';

	let { data } = $props();
	const queryClient = useQueryClient();

	const pageState = new ResourceListPageState(untrack(() => data.requestOptions));
	const destinationsQuery = createQuery(() => ({
		...remoteDestinationListQuery(pageState.requestOptions),
		placeholderData: (previous) => previous
	}));
	const destinations = $derived(destinationsQuery.data ?? data.destinations);
	let selected = $state.raw<RemoteDestination | null>(null);
	let dialogOpen = $state(false);
	let destinationSession = $state(0);
	let saving = $state(false);
	const isReadOnly = $derived(settingsStore.readOnly);
	const canCreateDestination = $derived(hasPermission('s3-destinations:create', GLOBAL_SCOPE));

	function openCreate() {
		selected = null;
		destinationSession += 1;
		dialogOpen = true;
	}

	function openEdit(destination: RemoteDestination) {
		selected = destination;
		destinationSession += 1;
		dialogOpen = true;
	}

	async function persistDestination(input: Required<RemoteDestinationBody>) {
		let created: RemoteDestination | null = null;
		if (selected) {
			const { secretAccessKey, ...fields } = input;
			await remoteDestinationService.update(selected.id, {
				...changedFields(selected, fields),
				...(secretAccessKey ? { secretAccessKey } : {})
			});
			toast.success(m.s3_destination_updated({ name: input.name }));
		} else {
			created = await remoteDestinationService.create(input);
			toast.success(m.s3_destination_created({ name: input.name }));
		}
		await queryClient.invalidateQueries({ queryKey: queryKeys.remoteDestinations.all });
		dialogOpen = false;
		selected = null;
		if (created) await discoverDestinationBackups(created.id);
	}

	async function saveDestination(input: Required<RemoteDestinationBody>) {
		saving = true;
		try {
			const saved = await tryCatch(persistDestination(input));
			if (saved.error !== null) {
				toast.error(saved.error.message || m.remote_destination_save_failed());
			}
		} finally {
			saving = false;
		}
	}

	function deleteDestination(destination: RemoteDestination) {
		openConfirmDialog({
			title: m.delete_name({ name: destination.name }),
			message: `${m.s3_destination_delete_message()}\n\n${m.remove_local_records_only_description()}`,
			checkboxes: [{ id: 'localOnly', label: m.remove_local_records_only() }],
			confirm: {
				label: m.common_delete(),
				destructive: true,
				action: async (checkboxStates) => {
					const deleted = await tryCatch(remoteDestinationService.delete(destination.id, checkboxStates['localOnly']));
					if (deleted.error !== null) {
						toast.error(deleted.error.message || m.remote_destination_delete_failed());
						return;
					}
					await queryClient.invalidateQueries({ queryKey: queryKeys.remoteDestinations.all });
					toast.success(m.s3_destination_deleted({ name: destination.name }));
				}
			}
		});
	}

	const actionButtons: ActionButton[] = $derived.by(() => {
		if (!canCreateDestination) return [];
		return [
			{
				id: 'create',
				action: 'create',
				placement: 'primary',
				label: m.common_add_button({ resource: m.destination() }),
				onclick: openCreate,
				disabled: isReadOnly
			}
		];
	});
</script>

{#snippet destinationsEmptyState()}
	<EmptyState
		icon={CloudStorageIcon}
		title={m.remote_destinations_empty_title()}
		description={m.remote_destinations_empty_description()}
		actionLabel={isReadOnly || !canCreateDestination ? undefined : m.common_add_button({ resource: m.destination() })}
		onAction={openCreate}
	/>
{/snippet}

<SettingsPageLayout
	title={m.remote_destinations_title()}
	description={m.remote_destinations_description()}
	pageType="management"
	showReadOnlyTag={isReadOnly}
	{actionButtons}
>
	{#snippet mainContent()}
		<RemoteDestinationTable
			emptyState={destinationsEmptyState}
			{destinations}
			bind:requestOptions={pageState.requestOptions}
			onRetry={() => destinationsQuery.refetch()}
			onEdit={openEdit}
			onDelete={deleteDestination}
		/>
	{/snippet}
	{#snippet additionalContent()}
		{#if destinationSession > 0}
			{#key destinationSession}
				<RemoteDestinationDialog bind:open={dialogOpen} destination={selected} {saving} onSubmit={saveDestination} />
			{/key}
		{/if}
	{/snippet}
</SettingsPageLayout>
