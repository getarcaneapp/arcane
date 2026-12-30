<script lang="ts">
	import { resolve } from '$app/paths';
	import type { PaginatedPod, Pod } from '@getarcaneapp/types';
	import { Badge } from '@getarcaneapp/ui/badge';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import { useQueryClient } from '@tanstack/svelte-query';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import ActionMenuItem from '#lib/components/arcane-table/cells/action-menu-item.svelte';
	import RelativeTimeCell from '#lib/components/arcane-table/cells/relative-time-cell.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import type { ColumnSpec, MobileFieldVisibility } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { CalendarIcon, ContainersIcon, InspectIcon, TrashIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import type { EnvironmentPage, EnvironmentRow } from '#lib/utils/environments.js';
	import { podmanStateVariant } from '#lib/utils/podman.js';

	import { availablePodActions, confirmRemovePod, podActionIcons, podActionLabels, runPodAction } from '../pod-actions';

	type PodRow = EnvironmentRow<Pod>;

	let {
		pods,
		requestOptions = $bindable(),
		onRetry
	}: {
		pods: EnvironmentPage<PaginatedPod>;
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
	} = $props();

	const queryClient = useQueryClient();
	const scope = $derived(environmentStore.shownKey);

	async function invalidatePods() {
		await queryClient.invalidateQueries({ queryKey: queryKeys.podman.podsPrefix(scope) });
	}

	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});

	const columns = $derived([
		...environmentColumns<PodRow>(),
		{ accessorKey: 'id', title: m.common_id(), hidden: true },
		{ accessorKey: 'name', title: m.common_name(), sortable: true, cell: NameCell },
		{ accessorKey: 'status', title: m.common_status(), sortable: true, cell: StatusCell },
		{ accessorKey: 'containers', title: m.containers(), cell: ContainersCell },
		{ accessorKey: 'networks', title: m.resource_networks_cap(), cell: NetworksCell },
		{ accessorKey: 'created', title: m.common_created(), sortable: true, cellComponent: RelativeTimeCell }
	] satisfies ColumnSpec<PodRow>[]);

	const mobileFields = [
		{ id: 'id', label: m.common_id(), defaultVisible: false },
		{ id: 'status', label: m.common_status(), defaultVisible: true },
		{ id: 'containers', label: m.containers(), defaultVisible: true },
		{ id: 'created', label: m.common_created(), defaultVisible: true }
	];
</script>

{#snippet NameCell({ item }: { item: PodRow })}
	<a
		class="font-medium hover:underline"
		href={resolve(`/(app)/podman/pods/[id]?env=${encodeURIComponent(item.environmentId)}`, {
			id: encodeURIComponent(item.id)
		})}
	>
		{item.name}
	</a>
{/snippet}

{#snippet StatusCell({ item }: { item: PodRow })}
	<Badge variant={podmanStateVariant(item.status)} minWidth="20">{item.status}</Badge>
{/snippet}

{#snippet ContainersCell({ item }: { item: PodRow })}
	{item.containers?.length ?? 0}
{/snippet}

{#snippet NetworksCell({ item }: { item: PodRow })}
	{item.networks?.join(', ') || '—'}
{/snippet}

{#snippet PodMobileCard({
	item,
	mobileFieldVisibility
}: {
	item: PodRow;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={{ component: ContainersIcon, variant: podmanStateVariant(item.status) === 'green' ? 'emerald' : 'gray' }}
		title={(item: PodRow) => item.name}
		subtitle={(item: PodRow) => ((mobileFieldVisibility['id'] ?? false) ? item.id : null)}
		badges={
			(mobileFieldVisibility['status'] ?? true)
				? [(item: PodRow) => ({ variant: podmanStateVariant(item.status), text: item.status })]
				: []
		}
		fields={[
			{
				label: m.containers(),
				getValue: (item: PodRow) => String(item.containers?.length ?? 0),
				icon: ContainersIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['containers'] ?? true
			}
		]}
		footer={
			(mobileFieldVisibility['created'] ?? true)
				? {
						label: m.common_created(),
						getValue: (item: PodRow) => item.created,
						icon: CalendarIcon
					}
				: undefined
		}
		rowActions={RowActions}
		href={() =>
			resolve(`/(app)/podman/pods/[id]?env=${encodeURIComponent(item.environmentId)}`, {
				id: encodeURIComponent(item.id)
			})
		}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: PodRow })}
	<RowActionsMenu name={item.name}>
		<DropdownMenu.Item
			href={resolve(`/(app)/podman/pods/[id]?env=${encodeURIComponent(item.environmentId)}`, {
				id: encodeURIComponent(item.id)
			})}
		>
			<InspectIcon class="size-4" />
			{m.common_inspect()}
		</DropdownMenu.Item>
		{const allowedActions = $derived(
			availablePodActions(
				item.status,
				(item.containers ?? []).map((container) => container.status),
				item.environmentId
			)
		)}
		{#if allowedActions.length > 0}
			<DropdownMenu.Separator />
			{#each allowedActions as action (action)}
				<ActionMenuItem
					icon={podActionIcons[action]}
					label={podActionLabels[action]()}
					onclick={() => runPodAction(item, action, invalidatePods)}
				/>
			{/each}
		{/if}
		{#if hasPermission('podman-pods:delete', item.environmentId)}
			<DropdownMenu.Separator />
			<DropdownMenu.Item variant="destructive" onclick={() => confirmRemovePod(item, invalidatePods)}>
				<TrashIcon class="size-4" />
				{m.common_remove()}
			</DropdownMenu.Item>
		{/if}
	</RowActionsMenu>
{/snippet}

<ArcaneTable
	persistKey="arcane-podman-pods-table"
	items={pods}
	bind:requestOptions
	bind:mobileFieldVisibility
	selectionDisabled={true}
	{onRetry}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={PodMobileCard}
>
	{#snippet emptyState()}
		<EmptyState icon={ContainersIcon} title={m.no_pods_yet()} description={m.podman_pods_subtitle()} />
	{/snippet}
</ArcaneTable>
