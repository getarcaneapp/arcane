<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { useQueryClient } from '@tanstack/svelte-query';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import type { ColumnSpec, MobileFieldVisibility } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { FileTextIcon, InspectIcon, TrashIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import type { Paginated } from '#lib/types/base.js';
	import type { PodmanStatus, QuadletDetail } from '#lib/types/podman.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import type { EnvironmentPage, EnvironmentRow } from '#lib/utils/environments.js';
	import { podmanStateVariant } from '#lib/utils/podman.js';

	import {
		confirmRemoveQuadlet,
		quadletActionLabels,
		quadletActionPermissions,
		quadletActions,
		quadletStatusLabel,
		runQuadletAction
	} from '../quadlet-actions';

	type QuadletRow = EnvironmentRow<QuadletDetail> & { id: string };

	let {
		quadlets,
		requestOptions = $bindable(),
		podmanStatuses,
		onRetry
	}: {
		quadlets: EnvironmentPage<Paginated<QuadletDetail>>;
		requestOptions: SearchPaginationSortRequest;
		podmanStatuses: Record<string, PodmanStatus>;
		onRetry: () => Promise<unknown>;
	} = $props();

	const queryClient = useQueryClient();
	const scope = $derived(environmentStore.shownKey);

	async function invalidateQuadlets() {
		await queryClient.invalidateQueries({ queryKey: queryKeys.podman.quadletsPrefix(scope) });
	}

	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});

	const rows = $derived({
		...quadlets,
		data: quadlets.data.map((quadlet): QuadletRow => ({ ...quadlet, id: quadlet.name }))
	});

	const columns = $derived([
		...environmentColumns<QuadletRow>(),
		{ accessorKey: 'name', title: m.common_name(), sortable: true, cell: NameCell },
		{ accessorKey: 'type', title: m.common_type(), sortable: true, cell: TypeCell },
		{ accessorKey: 'status', title: m.common_status(), sortable: true, cell: StatusCell },
		{ accessorKey: 'unitName', title: m.podman_unit(), sortable: true, cell: UnitCell },
		{ accessorKey: 'app', title: m.podman_quadlet_app(), sortable: true, cell: AppCell }
	] satisfies ColumnSpec<QuadletRow>[]);

	const mobileFields = [
		{ id: 'status', label: m.common_status(), defaultVisible: true },
		{ id: 'type', label: m.common_type(), defaultVisible: true },
		{ id: 'unitName', label: m.podman_unit(), defaultVisible: true },
		{ id: 'app', label: m.podman_quadlet_app(), defaultVisible: false }
	];
</script>

{#snippet NameCell({ item }: { item: QuadletRow })}
	<div class="flex items-center gap-2">
		<a
			class="font-medium hover:underline"
			href={resolve(`/(app)/podman/quadlets/[name]?env=${encodeURIComponent(item.environmentId)}`, {
				name: encodeURIComponent(item.name)
			})}
		>
			{item.name}
		</a>
		{#if item.template}
			<Badge variant="gray" size="sm">{m.podman_quadlet_template()}</Badge>
		{/if}
	</div>
{/snippet}

{#snippet TypeCell({ item }: { item: QuadletRow })}
	<Badge variant="gray" size="sm">.{item.type}</Badge>
{/snippet}

{#snippet StatusCell({ item }: { item: QuadletRow })}
	<Badge variant={podmanStateVariant(item.status)} minWidth="20" title={item.status}>
		{quadletStatusLabel(item.status)}
	</Badge>
{/snippet}

{#snippet UnitCell({ item }: { item: QuadletRow })}
	<span class="font-mono text-xs text-muted-foreground">{item.unitName || '-'}</span>
{/snippet}

{#snippet AppCell({ item }: { item: QuadletRow })}
	{item.app || '-'}
{/snippet}

{#snippet QuadletMobileCard({
	item,
	mobileFieldVisibility
}: {
	item: QuadletRow;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={{ component: FileTextIcon, variant: podmanStateVariant(item.status) === 'green' ? 'emerald' : 'gray' }}
		title={(item: QuadletRow) => item.name}
		badges={
			(mobileFieldVisibility['status'] ?? true)
				? [(item: QuadletRow) => ({ variant: podmanStateVariant(item.status), text: quadletStatusLabel(item.status) })]
				: []
		}
		fields={[
			{
				label: m.common_type(),
				getValue: (item: QuadletRow) => `.${item.type}`,
				icon: FileTextIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['type'] ?? true
			},
			{
				label: m.podman_unit(),
				getValue: (item: QuadletRow) => item.unitName || '-',
				icon: FileTextIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['unitName'] ?? true
			},
			{
				label: m.podman_quadlet_app(),
				getValue: (item: QuadletRow) => item.app || '-',
				icon: FileTextIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['app'] ?? false
			}
		]}
		rowActions={RowActions}
		href={() =>
			resolve(`/(app)/podman/quadlets/[name]?env=${encodeURIComponent(item.environmentId)}`, {
				name: encodeURIComponent(item.name)
			})
		}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: QuadletRow })}
	<RowActionsMenu name={item.name}>
		<DropdownMenu.Item
			onclick={() =>
				goto(
					resolve(`/(app)/podman/quadlets/[name]?env=${encodeURIComponent(item.environmentId)}`, {
						name: encodeURIComponent(item.name)
					})
				)
			}
		>
			<InspectIcon class="size-4" />
			{m.common_inspect()}
		</DropdownMenu.Item>
		{const allowedActions = $derived(
			item.template
				? []
				: quadletActions.filter((action) => hasPermission(quadletActionPermissions[action], item.environmentId))
		)}
		{#if allowedActions.length > 0}
			{const status = $derived(podmanStatuses[item.environmentId])}
			<DropdownMenu.Separator />
			{#each allowedActions as action (action)}
				<DropdownMenu.Item
					disabled={!status?.systemdAvailable}
					title={status?.systemdAvailable ? undefined : status?.systemdReason}
					onclick={() => runQuadletAction(item.name, action, item.environmentId, invalidateQuadlets)}
				>
					{quadletActionLabels[action]()}
				</DropdownMenu.Item>
			{/each}
		{/if}
		{#if hasPermission('podman-quadlets:delete', item.environmentId)}
			<DropdownMenu.Separator />
			<DropdownMenu.Item
				variant="destructive"
				onclick={() => confirmRemoveQuadlet(item.name, item.environmentId, invalidateQuadlets)}
			>
				<TrashIcon class="size-4" />
				{m.common_remove()}
			</DropdownMenu.Item>
		{/if}
	</RowActionsMenu>
{/snippet}

<ArcaneTable
	persistKey="arcane-podman-quadlets-table"
	items={rows}
	bind:requestOptions
	bind:mobileFieldVisibility
	selectionDisabled={true}
	{onRetry}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={QuadletMobileCard}
>
	{#snippet emptyState()}
		<EmptyState icon={FileTextIcon} title={m.no_quadlets_yet()} description={m.podman_quadlets_subtitle()} />
	{/snippet}
</ArcaneTable>
