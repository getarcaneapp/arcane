<script lang="ts">
	import type { PaginatedRemoteDestination, RemoteDestination } from '@getarcaneapp/types';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import type { Snippet } from 'svelte';
	import { toast } from 'svelte-sonner';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import ActionMenuItem from '#lib/components/arcane-table/cells/action-menu-item.svelte';
	import RelativeTimeCell from '#lib/components/arcane-table/cells/relative-time-cell.svelte';
	import RemoveMenuItem from '#lib/components/arcane-table/cells/remove-menu-item.svelte';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import type { ColumnSpec, MobileFieldVisibility } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import IfPermitted from '#lib/components/if-permitted.svelte';
	import { EditIcon, AgentIcon, ClockIcon, GlobeIcon, TestIcon } from '#lib/icons/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { remoteDestinationService } from '#lib/services/remote-destination-service.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { remoteDestinationTypeLabels } from '#lib/utils/backups.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		destinations,
		requestOptions = $bindable(),
		onRetry,
		onEdit,
		onDelete,
		emptyState
	}: {
		destinations: PaginatedRemoteDestination;
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
		onEdit: (destination: RemoteDestination) => void;
		onDelete: (destination: RemoteDestination) => void;
		emptyState?: Snippet;
	} = $props();

	const columns = [
		{
			accessorKey: 'name',
			title: m.common_name(),
			sortable: true,
			cell: NameCell
		},
		{
			accessorKey: 'type',
			title: m.common_type(),
			sortable: true,
			cell: TypeCell
		},
		{
			accessorKey: 'bucket',
			title: m.backups_s3_bucket_label(),
			sortable: true,
			cell: BucketCell
		},
		{
			accessorKey: 'endpoint',
			title: m.backups_s3_endpoint_label(),
			sortable: true,
			cell: EndpointCell
		},
		{
			accessorKey: 'region',
			title: m.backups_s3_region_label(),
			sortable: true,
			cell: RegionCell
		},
		{
			accessorKey: 'prefix',
			title: m.backups_s3_prefix_label(),
			sortable: true,
			cell: PrefixCell
		},
		{
			accessorKey: 'updatedAt',
			title: m.common_updated(),
			sortable: true,
			cell: UpdatedCell
		}
	] satisfies ColumnSpec<RemoteDestination>[];

	const mobileFields = [
		{
			id: 'type',
			label: m.common_type(),
			defaultVisible: true
		},
		{
			id: 'bucket',
			label: m.backups_s3_bucket_label(),
			defaultVisible: true
		},
		{
			id: 'endpoint',
			label: m.backups_s3_endpoint_label(),
			defaultVisible: true
		},
		{
			id: 'region',
			label: m.backups_s3_region_label(),
			defaultVisible: true
		},
		{
			id: 'prefix',
			label: m.backups_s3_prefix_label(),
			defaultVisible: false
		}
	];
	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});
	let testingId = $state<string | null>(null);

	function endpointLabel(destination: RemoteDestination) {
		if (destination.endpoint) return destination.endpoint;
		return destination.type === 's3' ? m.s3_destination_aws_default() : '—';
	}

	async function testDestination(destination: RemoteDestination) {
		testingId = destination.id;
		try {
			const tested = await tryCatch(remoteDestinationService.test(destination.id));
			if (tested.error !== null) {
				toast.error(tested.error.message || m.s3_destination_test_failed({ name: destination.name }));
				return;
			}
			toast.success(m.s3_destination_test_success({ name: destination.name }));
		} finally {
			testingId = null;
		}
	}
</script>

{#snippet NameCell({ item }: { item: RemoteDestination })}
	<span class="font-medium">{item.name}</span>
{/snippet}

{#snippet TypeCell({ item }: { item: RemoteDestination })}
	{remoteDestinationTypeLabels[item.type ?? 's3']()}
{/snippet}

{#snippet BucketCell({ item }: { item: RemoteDestination })}
	{item.bucket || '—'}
{/snippet}

{#snippet EndpointCell({ item }: { item: RemoteDestination })}
	<span class="text-muted-foreground">{endpointLabel(item)}</span>
{/snippet}

{#snippet RegionCell({ item }: { item: RemoteDestination })}
	{item.region || '—'}
{/snippet}

{#snippet PrefixCell({ item }: { item: RemoteDestination })}
	<code class="text-xs">{item.prefix || '—'}</code>
{/snippet}

{#snippet UpdatedCell({ item }: { item: RemoteDestination })}
	<RelativeTimeCell value={item.updatedAt ?? item.createdAt} />
{/snippet}

{#snippet RowActions({ item }: { item: RemoteDestination })}
	<RowActionsMenu name={item.name}>
		<IfPermitted perm="s3-destinations:test">
			<ActionMenuItem
				icon={TestIcon}
				label={m.test_connection()}
				onclick={() => testDestination(item)}
				loading={testingId === item.id}
			/>
		</IfPermitted>
		<IfPermitted perm="s3-destinations:update">
			<DropdownMenu.Item onclick={() => onEdit(item)}>
				<EditIcon class="size-4" />
				{m.common_edit()}
			</DropdownMenu.Item>
		</IfPermitted>
		<IfPermitted perm="s3-destinations:delete">
			<RemoveMenuItem onclick={() => onDelete(item)} label={m.common_delete()} />
		</IfPermitted>
	</RowActionsMenu>
{/snippet}

{#snippet MobileCard({
	item,
	mobileFieldVisibility
}: {
	item: RemoteDestination;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={{ component: AgentIcon, variant: 'blue' }}
		title={(item) => item.name}
		fields={[
			{
				label: m.common_type(),
				getValue: (item) => remoteDestinationTypeLabels[item.type ?? 's3'](),
				icon: AgentIcon,
				iconVariant: 'gray',
				show: mobileFieldVisibility['type'] ?? true
			},
			{
				label: m.backups_s3_bucket_label(),
				getValue: (item) => item.bucket || '—',
				icon: AgentIcon,
				iconVariant: 'gray',
				show: mobileFieldVisibility['bucket'] ?? true
			},
			{
				label: m.backups_s3_endpoint_label(),
				getValue: endpointLabel,
				icon: GlobeIcon,
				iconVariant: 'gray',
				show: mobileFieldVisibility['endpoint'] ?? true
			},
			{
				label: m.backups_s3_region_label(),
				getValue: (item) => item.region || '—',
				icon: GlobeIcon,
				iconVariant: 'gray',
				show: mobileFieldVisibility['region'] ?? true
			},
			{
				label: m.backups_s3_prefix_label(),
				getValue: (item) => item.prefix || '—',
				icon: AgentIcon,
				iconVariant: 'gray',
				show: mobileFieldVisibility['prefix'] ?? false
			}
		]}
		footer={{
			label: m.common_updated(),
			getValue: (item) => item.updatedAt ?? item.createdAt,
			icon: ClockIcon
		}}
		rowActions={RowActions}
	/>
{/snippet}

<ArcaneTable
	{emptyState}
	persistKey="arcane-s3-destinations-table"
	items={destinations}
	bind:requestOptions
	bind:mobileFieldVisibility
	selectionDisabled={true}
	{onRetry}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={MobileCard}
/>
