<script lang="ts">
	import type { DecidePatchDeploymentAction, EnvironmentRef, PatchDeployment } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Badge } from '@getarcaneapp/ui/badge';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import { createQueries, queryOptions, useQueryClient } from '@tanstack/svelte-query';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import type { ColumnSpec } from '#lib/components/arcane-table/arcane-table.types.svelte.js';
	import UniversalMobileCard from '#lib/components/arcane-table/cards/universal-mobile-card.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import MonoCell from '#lib/components/vulnerability/mono-cell.svelte';
	import { CheckIcon, CloseIcon, ImagesIcon, LayersIcon, RefreshIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { isPermanentError, retryTransient } from '#lib/query/metrics.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { imageService } from '#lib/services/image-service.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { bulkConfirmAndRun } from '#lib/utils/bulk-actions.js';
	import {
		ENVIRONMENT_FILTER,
		environmentFilterIds,
		environmentRows,
		rowKey,
		type EnvironmentRow
	} from '#lib/utils/environments.js';
	import { paginateRows } from '#lib/utils/tables.js';

	type Deployment = EnvironmentRow<PatchDeployment> & { from: string; to: string };
	let { environments }: { environments: EnvironmentRef[] } = $props();
	let busy = $state(false);
	let selectedIds = $derived.by<string[]>(() => {
		void environmentStore.shownKey;
		return [];
	});
	let requestOptions = $state.raw<SearchPaginationSortRequest>({ pagination: { page: 1, limit: 20 } });
	const client = useQueryClient();
	const queries = createQueries(() => ({
		queries: environments.map(({ id }) =>
			queryOptions({
				queryKey: queryKeys.images.patchDeployments(id),
				queryFn: () => imageService.listPatchDeployments(id),
				// Older agents reject this route permanently; stop polling them instead of retrying forever.
				refetchInterval: (query) =>
					query.state.status === 'error' && isPermanentError(query.state.error) ? false : 15000,
				retry: retryTransient
			})
		)
	}));
	const statuses = {
		pending: { label: m.common_pending(), variant: 'amber' },
		deployed: { label: m.events_action_deploy(), variant: 'green' },
		rolled_back: { label: m.rolled_back(), variant: 'gray' },
		rejected: { label: m.rejected(), variant: 'gray' },
		failed: { label: m.common_failed(), variant: 'red' }
	} as const;
	const rows = $derived(
		queries
			.flatMap((query, i) => environmentRows(query.data ?? [], [environments[i]!]))
			.map((row) => {
				if (row.status === 'rolled_back')
					return { ...row, from: row.patchedRef, to: row.rollbackRef ?? row.previousRef };
				if (row.previousRef === row.patchedRef)
					return {
						...row,
						from: `${row.previousRef} · ${row.previousImageId.slice(7, 19)}`,
						to: `${row.patchedRef} · ${row.patchedImageId.slice(7, 19)}`
					};
				return { ...row, from: row.previousRef, to: row.patchedRef };
			})
	);
	const matches = $derived.by(() => {
		const query = requestOptions.search?.trim().toLowerCase();
		const agents = environmentFilterIds(requestOptions.filters?.[ENVIRONMENT_FILTER], environments);
		const status = requestOptions.filters?.['status'];
		const sort = requestOptions.sort;
		const filtered = rows.filter((row) => {
			if (agents.length && !agents.includes(row.environmentId)) return false;
			if (status && !(Array.isArray(status) ? status.includes(row.status) : status === row.status)) return false;
			return (
				!query ||
				[
					row.workload,
					row.from,
					row.to,
					row.sourceRef,
					row.environmentName,
					row.previousImageId,
					row.patchedImageId
				].some((text) => text.toLowerCase().includes(query))
			);
		});
		if (!sort)
			return filtered.sort(
				(a, b) => Number(b.status === 'pending') - Number(a.status === 'pending') || b.id.localeCompare(a.id)
			);
		const column = sort.column === ENVIRONMENT_FILTER ? 'environmentName' : sort.column;
		if (
			column === 'environmentName' ||
			column === 'workload' ||
			column === 'from' ||
			column === 'to' ||
			column === 'status'
		) {
			filtered.sort((a, b) => a[column].localeCompare(b[column]) * (sort.direction === 'asc' ? 1 : -1));
		}
		return filtered;
	});
	const items = $derived(paginateRows(matches, requestOptions.pagination!));
	const columns = $derived([
		...environmentColumns<Deployment>(environments),
		{ accessorKey: 'workload', title: m.workload(), sortable: true, card: 'title' },
		{ accessorKey: 'from', title: m.previous_image(), sortable: true, cell: imageCell },
		{ accessorKey: 'to', title: m.target_image(), sortable: true, cell: imageCell },
		{
			accessorKey: 'status',
			title: m.common_status(),
			sortable: true,
			width: 'min',
			cell: statusCell,
			filterOptions: Object.entries(statuses).map(([value, { label }]) => ({ value, label }))
		}
	] satisfies ColumnSpec<Deployment>[]);
	const selectedKeys = $derived(new Set(selectedIds));
	const selected = $derived(rows.filter((row) => selectedKeys.has(rowKey(row))));
	const pending = $derived(matches.filter(canDecide));
	function canDecide(row: Deployment) {
		return row.status === 'pending' && hasPermission('image-updates:apply', row.environmentId);
	}

	function decide(targets: Deployment[], action: DecidePatchDeploymentAction) {
		const first = targets[0];
		if (!first) return;
		const target = { workload: first.workload, environment: first.environmentName };
		const labels = { approve: m.approve_and_deploy(), reject: m.reject(), rollback: m.roll_back() };
		const messages = {
			approve: m.approve_patch_description({ ...target, image: first.patchedRef }),
			reject: m.reject_patch_description(target),
			rollback: m.rollback_patch_description({ ...target, image: first.rollbackRef ?? first.previousRef })
		};
		const agents = new Set(targets.map((row) => row.environmentId));
		let message = messages[action];
		if (targets.length > 1) {
			const counts = { count: targets.length, agents: agents.size };
			message = action === 'approve' ? m.approve_selected_patches(counts) : m.reject_selected_patches(counts);
			if (agents.size === 1) {
				message = action === 'approve' ? m.approve_selected_patches_one(counts) : m.reject_selected_patches_one(counts);
			}
		}
		bulkConfirmAndRun({
			ids: targets.map(rowKey),
			title: labels[action],
			message,
			confirmLabel: labels[action],
			destructive: action !== 'approve',
			button: 'confirm',
			sequential: true,
			setLoading: (loading) => (busy = loading),
			runInEnvironment: (id, environmentId) => imageService.decidePatchDeployment(environmentId, id, action),
			messages: {
				success: (count) => m.patch_decisions_applied({ count }),
				partial: (count, total) => m.patch_decisions_partial({ count, total }),
				failure: m.patch_deployment_action_failed
			},
			onComplete: () =>
				Promise.all(
					[...agents].map((id) => client.invalidateQueries({ queryKey: queryKeys.images.patchDeployments(id) }))
				),
			clearSelection: () => (selectedIds = [])
		});
	}
</script>

{#snippet imageCell({ value }: { value: unknown })}<MonoCell value={String(value)} />{/snippet}
{#snippet statusCell({ item }: { item: Deployment })}
	<Badge variant={statuses[item.status].variant} size="sm" title={item.error}>
		{statuses[item.status].label}
	</Badge>
{/snippet}
{#snippet rowActions({ item }: { item: Deployment })}
	{#if
		hasPermission('image-updates:apply', item.environmentId) &&
		(item.status === 'pending' || item.status === 'deployed' || item.status === 'failed')
	}
		<RowActionsMenu name={item.workload}>
			{#if item.status === 'pending'}
				<DropdownMenu.Item disabled={busy} onclick={() => decide([item], 'approve')}>
					<CheckIcon />{m.approve_and_deploy()}
				</DropdownMenu.Item>
				<DropdownMenu.Item disabled={busy} onclick={() => decide([item], 'reject')}>
					<CloseIcon />{m.reject()}
				</DropdownMenu.Item>
			{:else if item.status === 'failed' && !item.rollbackRef}
				<DropdownMenu.Item disabled={busy} onclick={() => decide([item], 'approve')}>
					<RefreshIcon />{m.common_retry()}
				</DropdownMenu.Item>
			{:else}
				<DropdownMenu.Item disabled={busy} onclick={() => decide([item], 'rollback')}>
					<RefreshIcon />{m.roll_back()}
				</DropdownMenu.Item>
			{/if}
		</RowActionsMenu>
	{/if}
{/snippet}
{#snippet mobileCard({ item }: { item: Deployment })}
	<UniversalMobileCard
		{item}
		{rowActions}
		icon={{ component: LayersIcon, variant: 'purple' }}
		title={(row) => row.workload}
		badges={[{ text: statuses[item.status].label, variant: statuses[item.status].variant }]}
		fields={[
			{ label: m.previous_image(), getValue: (row) => row.from, icon: ImagesIcon, type: 'mono' },
			{ label: m.target_image(), getValue: (row) => row.to, icon: ImagesIcon, type: 'mono' },
			{ label: m.common_error(), getValue: (row) => row.error, layout: 'stacked', show: !!item.error }
		]}
	/>
{/snippet}

{#each queries as query, i (environments[i]!.id)}
	{#if query.error}
		<p class="mb-3 text-sm text-destructive" role="alert">
			{environments[i]!.name}: {extractApiErrorMessage(query.error)}
		</p>
	{/if}
{/each}
<div class="mb-3 flex flex-wrap items-center justify-between gap-2">
	<h2 class="text-base font-semibold">{m.patch_deployments()}</h2>
	{#if selectedIds.length}
		<div class="flex flex-wrap items-center gap-2">
			<span aria-live="polite" class="text-sm text-muted-foreground">
				{m.selected_count({ count: selectedIds.length })}
			</span>
			<ArcaneButton
				action="base"
				tone="ghost"
				customLabel={m.common_clear()}
				disabled={busy}
				onclick={() => (selectedIds = [])}
			/>
			{#if selected.length === selectedIds.length && selected.every(canDecide)}
				<ArcaneButton
					action="cancel"
					tone="outline"
					customLabel={m.reject()}
					disabled={busy}
					onclick={() => decide(selected, 'reject')}
				/>
				<ArcaneButton
					action="confirm"
					customLabel={m.approve_and_deploy()}
					disabled={busy}
					onclick={() => decide(selected, 'approve')}
				/>
			{:else}
				<span class="text-sm text-muted-foreground">{m.select_pending_only()}</span>
			{/if}
		</div>
	{:else if pending.length}
		<ArcaneButton
			action="base"
			customLabel={m.select_pending({ count: pending.length })}
			disabled={busy}
			onclick={() => (selectedIds = pending.map(rowKey))}
		/>
	{/if}
</div>
<ArcaneTable
	persistKey="arcane-patch-deployments-table"
	{items}
	{columns}
	{mobileCard}
	{rowActions}
	bind:requestOptions
	bind:selectedIds
	selectionDisabled={!environments.some(({ id }) => hasPermission('image-updates:apply', id))}
	loading={queries.some((query) => query.isLoading)}
>
	{#snippet emptyState()}
		<p class="py-10 text-center text-sm text-muted-foreground">{m.no_patch_deployments()}</p>
	{/snippet}
</ArcaneTable>
