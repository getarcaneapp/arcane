<script lang="ts">
	import { createQuery, keepPreviousData } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import { AlertIcon, CheckIcon, CloseIcon, EventsIcon, InfoIcon } from '#lib/icons/index.js';
	import { ResourcePageLayout, type ActionButton, type StatCardConfig } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { eventListQuery, eventStatsQuery } from '#lib/query/events.js';
	import { eventService } from '#lib/services/event-service.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import { GLOBAL_SCOPE } from '#lib/types/role.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { bulkConfirmAndRun } from '#lib/utils/bulk-actions.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import EventTable from './components/event-table.svelte';

	let { data } = $props();

	let selectedIds = $state<string[]>([]);
	let requestOptions = $state(untrack(() => data.eventRequestOptions));
	let isDeleting = $state(false);

	// The global environment filter; empty means every environment.
	const environmentIds = $derived(environmentStore.filter);

	// The load already cached the first page under its key; seeding every key with it would hide other pages and filters.
	const eventsQuery = createQuery(() => ({
		...eventListQuery(requestOptions, environmentIds),
		placeholderData: keepPreviousData
	}));

	const statsQuery = createQuery(() => ({
		...eventStatsQuery(environmentIds),
		placeholderData: keepPreviousData
	}));

	const events = $derived(eventsQuery.data ?? data.events);
	const counts = $derived(statsQuery.data ?? data.eventStats);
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
		openConfirmDialog({
			title: m.clear_all_events(),
			message: m.clear_all_events_confirm({ count: counts.total }),
			confirm: {
				label: m.clear_all(),
				destructive: true,
				action: async () => {
					isDeleting = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(eventService.deleteAll(environmentIds)),
						message: m.clear_all_events_failed(),
						setLoadingState: (value) => (isDeleting = value),
						onSuccess: async () => {
							toast.success(m.clear_all_events_success());
							selectedIds = [];
							await refresh();
						}
					});
				}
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
		if (canManageEvents && counts.total > 0) {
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
			value: counts.total ?? 0,
			icon: EventsIcon
		},
		{
			title: m.info(),
			value: counts.info ?? 0,
			icon: InfoIcon,
			iconColor: 'text-info',
			onclick: () => toggleSeverityFilter('info'),
			active: activeSeverities.includes('info')
		},
		{
			title: m.common_success(),
			value: counts.success ?? 0,
			icon: CheckIcon,
			iconColor: 'text-success',
			onclick: () => toggleSeverityFilter('success'),
			active: activeSeverities.includes('success')
		},
		{
			title: m.warning(),
			value: counts.warning ?? 0,
			icon: AlertIcon,
			iconColor: 'text-warning',
			onclick: () => toggleSeverityFilter('warning'),
			active: activeSeverities.includes('warning')
		},
		{
			title: m.common_error(),
			value: counts.error ?? 0,
			icon: CloseIcon,
			iconColor: 'text-destructive',
			onclick: () => toggleSeverityFilter('error'),
			active: activeSeverities.includes('error')
		}
	]);
</script>

<ResourcePageLayout title={m.events_title()} {actionButtons} {statCards}>
	{#snippet mainContent()}
		<EventTable {events} bind:selectedIds bind:requestOptions />
	{/snippet}
</ResourcePageLayout>
