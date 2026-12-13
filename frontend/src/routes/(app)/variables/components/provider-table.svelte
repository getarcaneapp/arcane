<script lang="ts">
	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import ActionMenuItem from '#lib/components/arcane-table/cells/action-menu-item.svelte';
	import EnabledStatusCell from '#lib/components/arcane-table/cells/enabled-status-cell.svelte';
	import RelativeTimeCell from '#lib/components/arcane-table/cells/relative-time-cell.svelte';
	import RemoveMenuItem from '#lib/components/arcane-table/cells/remove-menu-item.svelte';
	import EnvironmentScopeCell, { scopeLabel } from '#lib/components/arcane-table/cells/scope-cell.svelte';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import type { ColumnSpec, MobileFieldVisibility } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import IfPermitted from '#lib/components/if-permitted.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { ApiKeyIcon, ClockIcon, ContainersIcon, EditIcon, GlobeIcon, RefreshIcon, VariableIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { Paginated } from '#lib/types/base.js';
	import type { Environment } from '#lib/types/environment.js';
	import type { Provider } from '#lib/types/provider.js';
	import { GLOBAL_SCOPE } from '#lib/types/role.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { hasAnyPermission } from '#lib/utils/auth.js';
	import { formatDateTime, instantEpochMilliseconds } from '#lib/utils/formatting.js';

	let {
		providers,
		environments,
		refreshingIds,
		onEdit,
		onRefresh,
		onDelete
	}: {
		providers: Provider[];
		environments: Environment[];
		refreshingIds: Record<string, boolean>;
		onEdit: (provider: Provider) => void;
		onRefresh: (provider: Provider) => void;
		onDelete: (provider: Provider) => void;
	} = $props();

	let requestOptions = $state<SearchPaginationSortRequest>({ pagination: { page: 1, limit: 20 } });
	let mobileFieldVisibility = $state<MobileFieldVisibility>({});

	const canMutateProviders = $derived(
		hasAnyPermission(['variables:providers:update', 'variables:providers:refresh', 'variables:providers:delete'], GLOBAL_SCOPE)
	);

	const envNameById = $derived(new Map(environments.map((environment) => [environment.id, environment.name])));

	function enabledBadge(provider: Provider) {
		if (provider.enabled) return { variant: 'green' as const, text: m.common_enabled() };
		return { variant: 'red' as const, text: m.common_disabled() };
	}

	function presetLabel(provider: Provider): string {
		return provider.definition.name || provider.presetId || m.custom_definition();
	}

	const filteredProviders = $derived.by(() => {
		const query = (requestOptions.search ?? '').trim().toLowerCase();
		let list = [...providers];
		if (query) {
			list = providers.filter(
				(provider) => provider.name.toLowerCase().includes(query) || presetLabel(provider).toLowerCase().includes(query)
			);
		}

		const sort = requestOptions.sort;
		if (sort?.column === 'name') {
			list.sort((a, b) => a.name.localeCompare(b.name));
			if (sort.direction === 'desc') list.reverse();
		} else if (sort?.column === 'lastKeyCount') {
			list.sort((a, b) => a.lastKeyCount - b.lastKeyCount);
			if (sort.direction === 'desc') list.reverse();
		} else if (sort?.column === 'lastFetchedAt') {
			const fetchedMs = new Map(list.map((p) => [p, p.lastFetchedAt ? (instantEpochMilliseconds(p.lastFetchedAt) ?? 0) : 0]));
			list.sort((a, b) => (fetchedMs.get(a) ?? 0) - (fetchedMs.get(b) ?? 0));
			if (sort.direction === 'desc') list.reverse();
		}
		return list;
	});

	const tableData = $derived<Paginated<Provider>>({
		data: filteredProviders,
		pagination: {
			totalPages: 1,
			totalItems: filteredProviders.length,
			currentPage: 1,
			itemsPerPage: Math.max(filteredProviders.length, 1)
		}
	});

	const columns = [
		{ accessorKey: 'name', title: m.common_name(), sortable: true, cell: NameCell },
		{ id: 'preset', accessorFn: (row) => row.id, title: m.preset(), cell: PresetCell },
		{ id: 'scope', accessorFn: (row) => row.id, title: m.common_scope(), cell: ScopeCell },
		{ accessorKey: 'lastKeyCount', title: m.keys_fetched(), sortable: true, cell: KeysCell },
		{ accessorKey: 'lastFetchedAt', title: m.last_fetched(), sortable: true, cell: FetchedCell },
		{ accessorKey: 'enabled', title: m.common_enabled(), cell: EnabledCell }
	] satisfies ColumnSpec<Provider>[];

	const mobileFields = [
		{ id: 'preset', label: m.preset(), defaultVisible: true },
		{ id: 'scope', label: m.common_scope(), defaultVisible: true },
		{ id: 'lastKeyCount', label: m.keys_fetched(), defaultVisible: true },
		{ id: 'lastFetchedAt', label: m.last_fetched(), defaultVisible: true }
	];
</script>

{#if providers.length === 0}
	<div class="flex flex-col items-center justify-center py-12 text-sm text-muted-foreground">
		<ApiKeyIcon class="mb-3 size-10 opacity-40" />
		<p class="font-medium">{m.no_providers()}</p>
		<p class="mt-1">{m.no_providers_description()}</p>
	</div>
{:else}
	<ArcaneTable
		persistKey="arcane-providers-table"
		items={tableData}
		bind:requestOptions
		bind:mobileFieldVisibility
		selectionDisabled={true}
		withoutPagination
		{columns}
		{mobileFields}
		rowActions={canMutateProviders ? RowActions : undefined}
		mobileCard={ProviderMobileCardSnippet}
	/>
{/if}

{#snippet NameCell({ item }: { item: Provider })}
	<div class="flex min-w-0 flex-col gap-1">
		<div class="flex items-center gap-2">
			<span class="text-sm font-medium">{item.name}</span>
			{#if item.injectIntoContainers}
				<Badge variant="blue" size="sm" title={m.inject_into_all_containers()}>
					<ContainersIcon class="size-3" />
					{m.injected()}
				</Badge>
			{/if}
		</div>
		{#if item.lastError}
			<p class="line-clamp-2 max-w-100 text-xs text-destructive" title={item.lastError}>{item.lastError}</p>
		{/if}
	</div>
{/snippet}

{#snippet PresetCell({ item }: { item: Provider })}
	<div class="flex items-center gap-2">
		<span class="text-sm">{presetLabel(item)}</span>
		<Badge variant="gray" size="sm">{item.kind}</Badge>
	</div>
{/snippet}

{#snippet ScopeCell({ item }: { item: Provider })}
	<EnvironmentScopeCell allEnvironments={item.allEnvironments} environmentIds={item.environmentIds} {envNameById} />
{/snippet}

{#snippet KeysCell({ item }: { item: Provider })}
	<div class="flex flex-col">
		<span class="text-sm tabular-nums">{item.lastKeyCount}</span>
		{#if item.lastSkippedKeyCount > 0}
			<span class="text-xs text-muted-foreground">{m.count_keys_skipped({ count: item.lastSkippedKeyCount })}</span>
		{/if}
	</div>
{/snippet}

{#snippet FetchedCell({ item }: { item: Provider })}
	<RelativeTimeCell value={item.lastFetchedAt} />
{/snippet}

{#snippet EnabledCell({ item }: { item: Provider })}
	<EnabledStatusCell value={item.enabled} />
{/snippet}

{#snippet ProviderMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: Provider;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={{ component: ApiKeyIcon, variant: 'blue' }}
		title={(item: Provider) => item.name}
		subtitle={(item: Provider) => item.lastError ?? null}
		badges={[
			enabledBadge,
			(item: Provider) => (item.injectIntoContainers ? { variant: 'blue' as const, text: m.injected() } : null)
		]}
		fields={[
			{
				label: m.preset(),
				getValue: (item: Provider) => presetLabel(item),
				icon: ApiKeyIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['preset'] ?? true
			},
			{
				label: m.common_scope(),
				getValue: (item: Provider) => scopeLabel(item.allEnvironments, item.environmentIds, envNameById),
				icon: GlobeIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['scope'] ?? true
			},
			{
				label: m.keys_fetched(),
				getValue: (item: Provider) => String(item.lastKeyCount),
				icon: VariableIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['lastKeyCount'] ?? true
			},
			{
				label: m.last_fetched(),
				getValue: (item: Provider) =>
					item.lastFetchedAt ? formatDateTime(item.lastFetchedAt) || item.lastFetchedAt : m.common_never(),
				icon: ClockIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['lastFetchedAt'] ?? true
			}
		]}
		rowActions={canMutateProviders ? RowActions : undefined}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: Provider })}
	<RowActionsMenu name={item.name}>
		<IfPermitted perm="variables:providers:update" envId={GLOBAL_SCOPE}>
			<DropdownMenu.Item onclick={() => onEdit(item)}>
				<EditIcon class="size-4" />
				{m.common_edit()}
			</DropdownMenu.Item>
		</IfPermitted>
		<IfPermitted perm="variables:providers:refresh" envId={GLOBAL_SCOPE}>
			<ActionMenuItem
				icon={RefreshIcon}
				label={m.common_refresh()}
				loading={refreshingIds[item.id] ?? false}
				onclick={() => onRefresh(item)}
			/>
		</IfPermitted>
		<IfPermitted perm="variables:providers:delete" envId={GLOBAL_SCOPE}>
			<RemoveMenuItem onclick={() => onDelete(item)} label={m.common_delete()} />
		</IfPermitted>
	</RowActionsMenu>
{/snippet}
