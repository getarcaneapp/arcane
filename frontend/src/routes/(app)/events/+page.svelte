<script lang="ts">
	import { createQuery, type QueryKey } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import { EmptyState, LoadingState } from '#lib/components/states/index.js';
	import { AlertIcon, CheckIcon, CloseIcon, EventsIcon, InfoIcon } from '#lib/icons/index.js';
	import { ResourcePageLayout, type ActionButton, type StatCardConfig } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { eventListQuery, eventStatsQuery } from '#lib/query/events.js';
	import { eventService } from '#lib/services/event-service.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import { GLOBAL_SCOPE } from '#lib/types/role.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { bulkConfirmAndRun, confirmAndRun } from '#lib/utils/bulk-actions.js';

	import EventTable from './components/event-table.svelte';

	let { data } = $props();

	let selectedIds = $state<string[]>([]);
	let requestOptions = $state(untrack(() => data.eventRequestOptions));
	let isDeleting = $state(false);

	// The global environment filter; empty means every environment.
	const environmentIds = $derived(environmentStore.filter);
	const environmentKey = $derived(environmentIds.join(','));

	// A page of the old filter can lie past the end of the new one.
	let pagedEnvironmentKey = untrack(() => environmentKey);
	$effect.pre(() => {
		if (environmentKey === pagedEnvironmentKey) return;
		pagedEnvironmentKey = environmentKey;
		untrack(() => {
			selectedIds = [];
			requestOptions = { ...requestOptions, pagination: { page: 1, limit: requestOptions.pagination?.limit ?? 20 } };
		});
	});

	// Keeps the last page while the next loads, but never another environment filter's rows: they could be deleted by mistake.
	function keepSameEnvironment<T>(previous: T | undefined, previousQuery: { queryKey: QueryKey } | undefined): T | undefined {
		return previousQuery?.queryKey[3] === environmentKey ? previous : undefined;
	}

	// The load already cached the first page and the stats under their keys.
	const eventsQuery = createQuery(() => ({
		...eventListQuery(requestOptions, environmentIds),
		placeholderData: keepSameEnvironment
	}));

	const statsQuery = createQuery(() => ({
		...eventStatsQuery(environmentIds),
		placeholderData: keepSameEnvironment
	}));

	const events = $derived(eventsQuery.data);
	const counts = $derived(statsQuery.data);
	const isRefreshing = $derived(eventsQuery.isFetching && !eventsQuery.isPending);

	async function refresh() {
		await Promise.all([eventsQuery.refetch(), statsQuery.refetch()]);
	}

	const activeSeverities = $derived.by(() => {
		const value = requestOptions.filters?.['severity'];
		if (Array.isArray(value)) {
			return value.map(String);
		}
		return value ? [String(value)] : [];
	});

	function toggleSeverityFilter(severity: string) {
		let next = [...activeSeverities, severity];
		if (activeSeverities.includes(severity)) {
			next = activeSeverities.filter((s) => s !== severity);
		}
		const filters = { ...requestOptions.filters };
		if (next.length) {
			filters['severity'] = next;
		} else {
			delete filters['severity'];
		}
		requestOptions = {
			...requestOptions,
			filters: Object.keys(filters).length ? filters : undefined,
			pagination: { page: 1, limit: requestOptions.pagination?.limit ?? 20 }
		};
	}

	function handleDeleteSelected() {
		if (selectedIds.length === 0) return;
		const ids = [...selectedIds];

		bulkConfirmAndRun({
			ids,
			title: m.events_delete_selected_title({ count: ids.length }),
			message: m.events_delete_selected_message({ count: ids.length }),
			confirmLabel: m.common_delete(),
			destructive: true,
			run: (eventId) => eventService.delete(eventId),
			messages: {
				success: (count) => m.common_bulk_delete_success({ count, resource: m.events_title() }),
				partial: (success, total, failed) => m.common_bulk_delete_partial({ success, total, failed, resource: m.events_title() }),
				failure: () => m.common_bulk_delete_failed({ count: ids.length, resource: m.events_title() })
			},
			setLoading: (loading) => (isDeleting = loading),
			onComplete: async ({ success }) => {
				if (success > 0) await refresh();
			},
			clearSelection: () => (selectedIds = []),
			sequential: true
		});
	}

	function handleClearAll() {
		// Captured now: the filter can change while the dialog is open, and an empty one deletes everything.
		const ids = [...environmentIds];
		confirmAndRun({
			title: m.clear_all_events(),
			message: m.clear_all_events_confirm({ count: counts?.total ?? 0 }),
			confirmLabel: m.clear_all(),
			destructive: true,
			setLoading: (loading) => (isDeleting = loading),
			run: () => eventService.deleteAll(ids),
			failureMessage: m.clear_all_events_failed(),
			onSuccess: async () => {
				toast.success(m.clear_all_events_success());
				selectedIds = [];
				await refresh();
			}
		});
	}

	const canManageEvents = $derived(hasPermission('events:delete', GLOBAL_SCOPE));

	const actionButtons: ActionButton[] = $derived.by(() => {
		const buttons: ActionButton[] = [];
		if (selectedIds.length > 0 && canManageEvents) {
			buttons.push({
				id: 'remove-selected',
				action: 'remove',
				group: 'danger',
				destructive: true,
				label: m.common_remove_selected(),
				onclick: handleDeleteSelected,
				loading: isDeleting,
				disabled: isDeleting
			});
		}
		if (canManageEvents && counts && counts.total > 0) {
			buttons.push({
				id: 'clear-all',
				action: 'remove',
				group: 'danger',
				destructive: true,
				label: m.clear_all(),
				onclick: handleClearAll,
				loading: isDeleting,
				disabled: isDeleting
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

	const statCards: StatCardConfig[] = $derived([
		{
			title: m.events_total(),
			value: counts?.total ?? 0,
			icon: EventsIcon
		},
		{
			title: m.info(),
			value: counts?.info ?? 0,
			icon: InfoIcon,
			iconColor: 'text-info',
			onclick: () => toggleSeverityFilter('info'),
			active: activeSeverities.includes('info')
		},
		{
			title: m.common_success(),
			value: counts?.success ?? 0,
			icon: CheckIcon,
			iconColor: 'text-success',
			onclick: () => toggleSeverityFilter('success'),
			active: activeSeverities.includes('success')
		},
		{
			title: m.warning(),
			value: counts?.warning ?? 0,
			icon: AlertIcon,
			iconColor: 'text-warning',
			onclick: () => toggleSeverityFilter('warning'),
			active: activeSeverities.includes('warning')
		},
		{
			title: m.common_error(),
			value: counts?.error ?? 0,
			icon: CloseIcon,
			iconColor: 'text-destructive',
			onclick: () => toggleSeverityFilter('error'),
			active: activeSeverities.includes('error')
		}
	]);
</script>

<ResourcePageLayout title={m.events_title()} {actionButtons} {statCards}>
	{#snippet mainContent()}
		{#if events}
			<EventTable {events} bind:selectedIds bind:requestOptions />
		{:else if eventsQuery.isError}
			<EmptyState
				icon={EventsIcon}
				title={m.common_load_failed({ resource: m.events_title() })}
				description={extractApiErrorMessage(eventsQuery.error)}
				actionLabel={m.common_retry()}
				onAction={() => eventsQuery.refetch()}
			/>
		{:else}
			<LoadingState icon={EventsIcon} title={m.common_loading()} />
		{/if}
	{/snippet}
</ResourcePageLayout>
