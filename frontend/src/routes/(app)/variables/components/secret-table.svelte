<script lang="ts">
	import { resolve } from '$app/paths';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import ActionMenuItem from '#lib/components/arcane-table/cells/action-menu-item.svelte';
	import RelativeTimeCell from '#lib/components/arcane-table/cells/relative-time-cell.svelte';
	import RemoveMenuItem from '#lib/components/arcane-table/cells/remove-menu-item.svelte';
	import EnvironmentScopeCell, { scopeLabel } from '#lib/components/arcane-table/cells/scope-cell.svelte';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import type { ColumnSpec, MobileFieldVisibility } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import * as ArcaneTooltip from '#lib/components/arcane-tooltip/index.js';
	import IfPermitted from '#lib/components/if-permitted.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { CopyButton } from '#lib/components/ui/copy-button/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { ApiKeyIcon, ClockIcon, EditIcon, GlobeIcon, LockIcon, RefreshIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { GlobalVariable } from '#lib/types/env.js';
	import type { Environment } from '#lib/types/environment.js';
	import type { Provider } from '#lib/types/provider.js';
	import { GLOBAL_SCOPE } from '#lib/types/role.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { hasAnyPermission } from '#lib/utils/auth.js';
	import { formatDateTime } from '#lib/utils/formatting.js';

	import InjectedBadge from './injected-badge.svelte';
	import ProviderIcon from './provider-icon.svelte';
	import {
		byTimestamp,
		environmentNameMap,
		hasVariableMutatePermission,
		singlePageTableData,
		sortRows
	} from './table-helpers.js';

	type SecretRow =
		| {
				id: string;
				origin: 'manual';
				key: string;
				providerName: string;
				allEnvironments: boolean;
				environmentIds: string[];
				injectIntoContainers: boolean;
				updatedAt?: string;
				variable: GlobalVariable;
		  }
		| {
				id: string;
				origin: 'provider';
				key: string;
				providerName: string;
				presetLabel: string;
				allEnvironments: boolean;
				environmentIds: string[];
				injectIntoContainers: boolean;
				updatedAt?: string;
				provider: Provider;
		  };

	let {
		variables,
		providers,
		environments,
		refreshingIds,
		onEditVariable,
		onDeleteVariable,
		onRefreshProvider
	}: {
		variables: GlobalVariable[];
		providers: Provider[];
		environments: Environment[];
		refreshingIds: Record<string, boolean>;
		onEditVariable: (variable: GlobalVariable) => void;
		onDeleteVariable: (variable: GlobalVariable) => void;
		onRefreshProvider: (provider: Provider) => void;
	} = $props();

	let requestOptions = $state.raw<SearchPaginationSortRequest>({ pagination: { page: 1, limit: 20 } });
	let mobileFieldVisibility = $state.raw<MobileFieldVisibility>({});

	const canMutateVariables = $derived(hasVariableMutatePermission());
	const canMutateProviders = $derived(
		hasAnyPermission(['variables:providers:update', 'variables:providers:refresh'], GLOBAL_SCOPE)
	);
	const hasAnyActions = $derived(canMutateVariables || canMutateProviders);

	const envNameById = $derived(environmentNameMap(environments));

	const rows = $derived.by<SecretRow[]>(() => {
		const list: SecretRow[] = [];
		for (const variable of variables) {
			if (!variable.isSecret) continue;
			list.push({
				id: `manual:${variable.id}`,
				origin: 'manual',
				key: variable.key,
				providerName: m.manual(),
				allEnvironments: variable.allEnvironments,
				environmentIds: variable.environmentIds,
				injectIntoContainers: variable.injectIntoContainers,
				updatedAt: variable.updatedAt ?? variable.createdAt,
				variable
			});
		}
		for (const provider of providers) {
			if (!provider.enabled) continue;
			const presetLabel = provider.definition.name || provider.presetId || m.custom_definition();
			for (const key of provider.lastKeys ?? []) {
				list.push({
					id: `provider:${provider.id}:${key}`,
					origin: 'provider',
					key,
					providerName: provider.name,
					presetLabel,
					allEnvironments: provider.allEnvironments,
					environmentIds: provider.environmentIds,
					injectIntoContainers: provider.injectIntoContainers,
					updatedAt: provider.lastFetchedAt,
					provider
				});
			}
		}
		return list;
	});

	function providerLabel(row: SecretRow): string {
		if (row.origin === 'manual' || row.providerName === row.presetLabel) return row.providerName;
		return `${row.providerName} (${row.presetLabel})`;
	}

	const filteredRows = $derived.by(() => {
		const query = (requestOptions.search ?? '').trim().toLowerCase();
		let list = [...rows];
		if (query) {
			list = rows.filter(
				(row) =>
					row.key.toLowerCase().includes(query) ||
					row.providerName.toLowerCase().includes(query) ||
					(row.origin === 'provider' && row.presetLabel.toLowerCase().includes(query))
			);
		}

		return sortRows(list, requestOptions.sort, {
			key: (a, b) => a.key.localeCompare(b.key),
			providerName: (a, b) => a.providerName.localeCompare(b.providerName) || a.key.localeCompare(b.key),
			updatedAt: byTimestamp((row) => row.updatedAt)
		});
	});

	const tableData = $derived(singlePageTableData(filteredRows));

	const columns = [
		{ accessorKey: 'key', title: m.key(), sortable: true, cell: KeyCell },
		{ accessorKey: 'providerName', title: m.provider(), sortable: true, cell: ProviderCell },
		{ id: 'scope', accessorFn: (row) => row.id, title: m.common_scope(), cell: ScopeCell },
		{ accessorKey: 'updatedAt', title: m.common_updated(), sortable: true, cell: UpdatedCell }
	] satisfies ColumnSpec<SecretRow>[];

	const mobileFields = [
		{ id: 'providerName', label: m.provider(), defaultVisible: true },
		{ id: 'scope', label: m.common_scope(), defaultVisible: true },
		{ id: 'updatedAt', label: m.common_updated(), defaultVisible: true }
	];

	function referenceText(key: string): string {
		return `\${${key}}`;
	}

	function canActOnRow(item: SecretRow): boolean {
		return item.origin === 'manual' ? canMutateVariables : canMutateProviders;
	}
</script>

{#if rows.length === 0}
	<EmptyState icon={LockIcon} title={m.no_secrets_yet()} description={m.no_secrets_description()} />
{:else}
	<ArcaneTable
		persistKey="arcane-secrets-table"
		items={tableData}
		bind:requestOptions
		bind:mobileFieldVisibility
		selectionDisabled={true}
		withoutPagination
		{columns}
		{mobileFields}
		rowActions={hasAnyActions ? RowActions : undefined}
		mobileCard={SecretMobileCardSnippet}
	/>
{/if}

{#snippet KeyCell({ item }: { item: SecretRow })}
	<div class="flex items-center gap-2">
		<span class="font-mono text-sm font-medium">{item.key}</span>
		<CopyButton text={referenceText(item.key)} class="size-6" title={referenceText(item.key)} />
		<InjectedBadge injected={item.injectIntoContainers} />
	</div>
{/snippet}

{#snippet ProviderCell({ item }: { item: SecretRow })}
	{#if item.origin === 'manual'}
		<Badge variant="amber" size="sm">
			<LockIcon class="size-3" />
			{m.manual()}
		</Badge>
	{:else}
		<ProviderIcon definition={item.provider.definition} label={providerLabel(item)}>
			{#snippet fallback()}
				<ArcaneTooltip.Root>
					<ArcaneTooltip.Trigger>
						<Badge variant="gray" size="sm">
							<ApiKeyIcon class="size-3" />
							{item.providerName}
						</Badge>
					</ArcaneTooltip.Trigger>
					<ArcaneTooltip.Content>{item.presetLabel}</ArcaneTooltip.Content>
				</ArcaneTooltip.Root>
			{/snippet}
		</ProviderIcon>
	{/if}
{/snippet}

{#snippet ScopeCell({ item }: { item: SecretRow })}
	<EnvironmentScopeCell allEnvironments={item.allEnvironments} environmentIds={item.environmentIds} {envNameById} />
{/snippet}

{#snippet UpdatedCell({ item }: { item: SecretRow })}
	<RelativeTimeCell value={item.updatedAt} />
{/snippet}

{#snippet SecretMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: SecretRow;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={{ component: LockIcon, variant: 'amber' }}
		title={(row: SecretRow) => row.key}
		badges={[
			(row: SecretRow) =>
				row.origin === 'manual'
					? { variant: 'amber' as const, text: m.manual() }
					: { variant: 'gray' as const, text: row.providerName },
			(row: SecretRow) => (row.injectIntoContainers ? { variant: 'blue' as const, text: m.injected() } : null)
		]}
		fields={[
			{
				label: m.provider(),
				getValue: (row: SecretRow) => providerLabel(row),
				icon: ApiKeyIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['providerName'] ?? true
			},
			{
				label: m.common_scope(),
				getValue: (row: SecretRow) => scopeLabel(row.allEnvironments, row.environmentIds, envNameById),
				icon: GlobeIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['scope'] ?? true
			},
			{
				label: m.common_updated(),
				getValue: (row: SecretRow) =>
					row.updatedAt ? formatDateTime(row.updatedAt) || row.updatedAt : m.common_never(),
				icon: ClockIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['updatedAt'] ?? true
			}
		]}
		rowActions={canActOnRow(item) ? RowActions : undefined}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: SecretRow })}
	{#if canActOnRow(item)}
		<RowActionsMenu name={item.key}>
			{#if item.origin === 'manual'}
				<IfPermitted perm="variables:update" envId={GLOBAL_SCOPE}>
					<ActionMenuItem icon={EditIcon} label={m.common_edit()} onclick={() => onEditVariable(item.variable)} />
				</IfPermitted>
				<IfPermitted perm="variables:delete" envId={GLOBAL_SCOPE}>
					<RemoveMenuItem onclick={() => onDeleteVariable(item.variable)} label={m.common_delete()} />
				</IfPermitted>
			{:else}
				<IfPermitted perm="variables:providers:update" envId={GLOBAL_SCOPE}>
					<DropdownMenu.Item href={resolve(`/(app)/variables/providers?edit=${encodeURIComponent(item.provider.id)}`)}>
						<EditIcon class="size-4" />
						{m.edit_provider()}
					</DropdownMenu.Item>
				</IfPermitted>
				<IfPermitted perm="variables:providers:refresh" envId={GLOBAL_SCOPE}>
					<ActionMenuItem
						icon={RefreshIcon}
						label={m.refresh_provider()}
						loading={refreshingIds[item.provider.id] ?? false}
						onclick={() => onRefreshProvider(item.provider)}
					/>
				</IfPermitted>
			{/if}
		</RowActionsMenu>
	{/if}
{/snippet}
