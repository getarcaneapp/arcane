<script lang="ts">
	import type { EventSeverityCounts, PaginatedEvent } from '@getarcaneapp/types';
	import { createQuery, type QueryKey } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import { AlertIcon, CheckIcon, CloseIcon, EventsIcon, InfoIcon } from '#lib/icons/index.js';
	import { ResourcePageLayout, type ActionButton, type StatCardConfig } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { eventListQuery, eventStatsQuery } from '#lib/query/events.js';
	import { eventService } from '#lib/services/event-service.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { GLOBAL_SCOPE } from '#lib/types/ui/role.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { bulkConfirmAndRun, confirmAndRun } from '#lib/utils/bulk-actions.js';

	import EventTable from './components/event-table.svelte';

	let { data } = $props();

	let isDeleting = $state(false);

	// The global environment filter; empty means every environment.
	const environmentIds = $derived(environmentStore.filter);
	const environmentKey = $derived(environmentIds.join(','));

	// The page and the selection only hold under the environment filter they were made in:
	// an old page can lie past the end of the new filter, and old selected rows are not shown.
	let request = $state.raw(untrack(() => ({ environmentKey, options: data.eventRequestOptions })));
	let selection = $state.raw<{ environmentKey: string; ids: string[] }>({ environmentKey: '', ids: [] });

	const requestOptions = $derived.by(() => {
		if (request.environmentKey === environmentKey) return request.options;
		return { ...request.options, pagination: { page: 1, limit: request.options.pagination?.limit ?? 20 } };
	});
	const selectedIds = $derived(selection.environmentKey === environmentKey ? selection.ids : []);

	function setRequestOptions(options: SearchPaginationSortRequest) {
		request = { environmentKey, options };
	}

	function setSelectedIds(ids: string[]) {
		selection = { environmentKey, ids };
	}

	// The load already cached the first page and the stats under their keys. The last page stays while the next loads,
	// but never another environment filter's rows: they could be deleted by mistake.
	const eventsQuery = createQuery(() => ({
		...eventListQuery(requestOptions, environmentIds),
		placeholderData: (previous: PaginatedEvent | undefined, previousQuery: { queryKey: QueryKey } | undefined) =>
			previousQuery?.queryKey[3] === environmentKey ? previous : undefined
	}));

	const statsQuery = createQuery(() => ({
		...eventStatsQuery(environmentIds),
		placeholderData: (previous: EventSeverityCounts | undefined, previousQuery: { queryKey: QueryKey } | undefined) =>
			previousQuery?.queryKey[3] === environmentKey ? previous : undefined
	}));

	const events = $derived(
		eventsQuery.data ?? {
			data: [],
			success: true,
			pagination: {
				totalPages: 0,
				totalItems: 0,
				currentPage: 1,
				itemsPerPage: requestOptions.pagination?.limit ?? 20,
				hasNextPage: false
			}
		}
	);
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
		setRequestOptions({
			...requestOptions,
			filters: Object.keys(filters).length ? filters : undefined,
			pagination: { page: 1, limit: requestOptions.pagination?.limit ?? 20 }
		});
	}

	function handleDeleteSelected() {
		if (selectedIds.length === 0) return;
		const ids = [...selectedIds];

		const title =
			ids.length === 1
				? m.common_delete_title({ resource: m.events_col_event() })
				: m.events_delete_selected_title({ count: ids.length });
		const message =
			ids.length === 1
				? m.events_delete_selected_message_one()
				: m.events_delete_selected_message({ count: ids.length });
		const success =
			ids.length === 1
				? m.common_delete_success({ resource: m.events_col_event() })
				: m.common_bulk_delete_success({ count: ids.length, resource: m.events_title() });
		const failure =
			ids.length === 1
				? m.common_delete_failed({ resource: m.events_col_event() })
				: m.common_bulk_delete_failed({ count: ids.length, resource: m.events_title() });
		bulkConfirmAndRun({
			ids,
			title,
			message,
			confirmLabel: m.common_delete(),
			destructive: true,
			run: (eventId) => eventService.delete(eventId),
			messages: {
				success: () => success,
				partial: (success, total, failed) =>
					m.common_bulk_delete_partial({ success, total, failed, resource: m.events_title() }),
				failure: () => failure
			},
			setLoading: (loading) => (isDeleting = loading),
			onComplete: async ({ success }) => {
				if (success > 0) await refresh();
			},
			clearSelection: () => setSelectedIds([]),
			sequential: true
		});
	}

	function handleClearAll() {
		// Captured now: the filter can change while the dialog is open, and an empty one deletes everything.
		const ids = [...environmentIds];
		const message =
			counts?.total === 1
				? m.clear_all_events_confirm_one()
				: m.clear_all_events_confirm({ count: counts?.total ?? 0 });
		confirmAndRun({
			title: m.clear_all_events(),
			message,
			confirmLabel: m.clear_all(),
			destructive: true,
			setLoading: (loading) => (isDeleting = loading),
			run: () => eventService.deleteAll(ids),
			failureMessage: m.clear_all_events_failed(),
			onSuccess: async () => {
				toast.success(m.clear_all_events_success());
				setSelectedIds([]);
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
		<EventTable
			{events}
			loading={eventsQuery.isPending}
			error={eventsQuery.data ? null : eventsQuery.error}
			onRetry={() => eventsQuery.refetch()}
			bind:selectedIds={() => selectedIds, setSelectedIds}
			bind:requestOptions={() => requestOptions, setRequestOptions}
		/>
	{/snippet}
</ResourcePageLayout>
