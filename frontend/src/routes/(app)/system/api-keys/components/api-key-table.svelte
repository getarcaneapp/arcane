<script lang="ts">
	import type { ApiKey, PaginatedApiKey } from '@getarcaneapp/types';
	import * as ArcaneTooltip from '@getarcaneapp/ui/arcane-tooltip';
	import { Badge } from '@getarcaneapp/ui/badge';
	import { CopyButton } from '@getarcaneapp/ui/copy-button';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import RelativeTimeCell from '#lib/components/arcane-table/cells/relative-time-cell.svelte';
	import type { ColumnSpec, MobileFieldVisibility, BulkAction } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import IfPermitted from '#lib/components/if-permitted.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { ApiKeyIcon, TrashIcon, EditIcon } from '#lib/icons/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { apiKeyService } from '#lib/services/api-key-service.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { GLOBAL_SCOPE } from '#lib/types/ui/role.js';
	import { confirmDeleteApiKey } from '#lib/utils/api-keys.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { bulkConfirmAndRun } from '#lib/utils/bulk-actions.js';
	import { formatDateTimeShort, isPastDate } from '#lib/utils/formatting.js';

	let {
		apiKeys,
		selectedIds = $bindable(),
		requestOptions = $bindable(),
		onRetry,
		onEditApiKey
	}: {
		apiKeys: PaginatedApiKey;
		selectedIds: string[];
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
		onEditApiKey: (apiKey: ApiKey) => void;
	} = $props();

	const queryClient = useQueryClient();

	const isLoading = $state({
		removing: false
	});

	function getStatusText(apiKey: ApiKey): string {
		if (isPastDate(apiKey.expiresAt)) return m.expired();
		return m.common_active();
	}

	function getStatusVariant(apiKey: ApiKey): 'red' | 'green' {
		if (isPastDate(apiKey.expiresAt)) return 'red';
		return 'green';
	}

	function isStaticApiKey(apiKey: ApiKey): boolean {
		return apiKey.isStatic;
	}

	function isBootstrapApiKey(apiKey: ApiKey): boolean {
		return apiKey.isBootstrap;
	}

	function getLockedReason(apiKey: ApiKey): string | null {
		if (isStaticApiKey(apiKey)) return m.api_key_static_description();
		if (isBootstrapApiKey(apiKey)) return m.api_key_bootstrap_description();
		return null;
	}

	const selectedIdSet = $derived(new Set(selectedIds));
	const selectedStaticApiKeyCount = $derived.by(
		() =>
			apiKeys.data.filter(
				(apiKey) => selectedIdSet.has(apiKey.id) && (isStaticApiKey(apiKey) || isBootstrapApiKey(apiKey))
			).length
	);
	const selectedDeletableApiKeyIds = $derived.by(() =>
		apiKeys.data
			.filter((apiKey) => selectedIdSet.has(apiKey.id) && !isStaticApiKey(apiKey) && !isBootstrapApiKey(apiKey))
			.map((apiKey) => apiKey.id)
	);

	function handleDeleteSelected() {
		if (selectedIds.length === 0) return;
		if (selectedDeletableApiKeyIds.length === 0) {
			toast.info(m.api_key_bulk_delete_static_only());
			return;
		}
		if (selectedStaticApiKeyCount > 0) {
			toast.info(
				selectedStaticApiKeyCount === 1
					? m.api_key_bulk_delete_static_skipped_one()
					: m.api_key_bulk_delete_static_skipped({ count: selectedStaticApiKeyCount })
			);
		}
		const ids = [...selectedDeletableApiKeyIds];

		const title =
			ids.length === 1 ? m.api_key_delete_selected_title_one() : m.api_key_delete_selected_title({ count: ids.length });
		const message =
			ids.length === 1
				? m.api_key_delete_selected_message_one()
				: m.api_key_delete_selected_message({ count: ids.length });
		bulkConfirmAndRun({
			ids,
			title,
			message,
			confirmLabel: m.common_delete(),
			destructive: true,
			run: (apiKeyId) => apiKeyService.delete(apiKeyId),
			messages: {
				success: (count) => (count === 1 ? m.account_api_key_deleted() : m.api_key_bulk_delete_success({ count })),
				partial: (success, total, failed) =>
					m.common_bulk_delete_partial({ success, total, failed, resource: m.api_key_page_title() }),
				failure: () =>
					ids.length === 1 ? m.api_key_bulk_delete_failed_one() : m.api_key_bulk_delete_failed({ count: ids.length })
			},
			setLoading: (loading) => (isLoading.removing = loading),
			onComplete: async ({ success }) => {
				if (success > 0) await queryClient.invalidateQueries({ queryKey: queryKeys.apiKeys.all });
			},
			clearSelection: () => (selectedIds = []),
			sequential: true
		});
	}

	function handleDeleteApiKey(apiKeyId: string, name: string) {
		confirmDeleteApiKey({
			name,
			run: () => apiKeyService.delete(apiKeyId),
			setLoading: (loading) => (isLoading.removing = loading),
			successMessage: (safeName) => m.api_key_delete_success({ name: safeName }),
			onDeleted: () => queryClient.invalidateQueries({ queryKey: queryKeys.apiKeys.all })
		});
	}

	const columns = [
		{ accessorKey: 'name', title: m.common_name(), sortable: true, cell: NameCell },
		{ accessorKey: 'description', title: m.common_description(), sortable: false, cell: DescriptionCell },
		{ accessorKey: 'keyPrefix', title: m.api_key_key_prefix(), sortable: false, cell: KeyPrefixCell },
		{ accessorKey: 'expiresAt', title: m.api_key_expires_at(), sortable: true, cell: ExpiresCell },
		{ accessorKey: 'lastUsedAt', title: m.last_used(), sortable: true, cell: LastUsedCell }
	] satisfies ColumnSpec<ApiKey>[];

	const mobileFields = [
		{ id: 'description', label: m.common_description(), defaultVisible: true },
		{ id: 'keyPrefix', label: m.api_key_key_prefix(), defaultVisible: true },
		{ id: 'expiresAt', label: m.api_key_expires_at(), defaultVisible: true },
		{ id: 'lastUsedAt', label: m.last_used(), defaultVisible: true }
	];

	const canDeleteApiKey = $derived(hasPermission('apikeys:delete', GLOBAL_SCOPE));

	const bulkActions = $derived.by<BulkAction[]>(() => {
		if (!canDeleteApiKey) return [];
		return [
			{
				id: 'remove',
				label: m.common_remove_selected_count({ count: selectedIds?.length ?? 0 }),
				action: 'remove',
				onclick: handleDeleteSelected,
				loading: isLoading.removing,
				disabled: isLoading.removing || selectedDeletableApiKeyIds.length === 0,
				icon: TrashIcon
			}
		];
	});

	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});
</script>

{#snippet NameCell({ item }: { item: ApiKey })}
	<span class="font-medium">{item.name}</span>
{/snippet}

{#snippet DescriptionCell({ item }: { item: ApiKey })}
	<span class="text-muted-foreground">{item.description || '—'}</span>
{/snippet}

{#snippet KeyPrefixCell({ item }: { item: ApiKey })}
	<div class="flex items-center gap-2">
		<code class="rounded-xl bg-muted px-2 py-1 text-xs">{item.keyPrefix}...</code>
		<CopyButton text={item.keyPrefix} class="size-6" />
	</div>
{/snippet}

{#snippet ExpiresCell({ item }: { item: ApiKey })}
	<div class="flex items-center gap-2">
		{#if item.expiresAt}
			<span class={isPastDate(item.expiresAt) ? 'text-destructive' : ''}>{formatDateTimeShort(item.expiresAt)}</span>
		{:else}
			<span class="text-muted-foreground">{m.common_never()}</span>
		{/if}
		<Badge variant={getStatusVariant(item)} minWidth="20">{getStatusText(item)}</Badge>
	</div>
{/snippet}

{#snippet LastUsedCell({ item }: { item: ApiKey })}
	{#if item.lastUsedAt}
		<RelativeTimeCell value={item.lastUsedAt} />
	{:else}
		<span class="text-sm text-muted-foreground">{m.common_never()}</span>
	{/if}
{/snippet}

{#snippet ApiKeyMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: ApiKey;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={{ component: ApiKeyIcon, variant: 'blue' }}
		title={(item: ApiKey) => item.name}
		subtitle={(item: ApiKey) => ((mobileFieldVisibility['keyPrefix'] ?? true) ? `${item.keyPrefix}...` : null)}
		badges={[
			(item: ApiKey) => ({
				variant: getStatusVariant(item),
				text: getStatusText(item)
			})
		]}
		fields={[
			{
				label: m.common_description(),
				getValue: (item: ApiKey) => item.description || '—',
				icon: ApiKeyIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['description'] ?? true
			},
			{
				label: m.api_key_expires_at(),
				getValue: (item: ApiKey) => (item.expiresAt ? formatDateTimeShort(item.expiresAt) : m.common_never()),
				icon: ApiKeyIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['expiresAt'] ?? true
			},
			{
				label: m.last_used(),
				getValue: (item: ApiKey) => item.lastUsedAt ?? m.common_never(),
				type: item.lastUsedAt ? ('date' as const) : ('text' as const),
				icon: ApiKeyIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['lastUsedAt'] ?? true
			}
		]}
		rowActions={RowActions}
	/>
{/snippet}

{#snippet lockedExplanation(reason: string)}
	<ArcaneTooltip.Content>
		<p class="max-w-xs text-xs break-words">{reason}</p>
	</ArcaneTooltip.Content>
{/snippet}

{#snippet RowActions({ item }: { item: ApiKey })}
	{const lockedReason = $derived(getLockedReason(item))}
	<RowActionsMenu name={item.name}>
		<IfPermitted perm="apikeys:update">
			{#if lockedReason}
				<ArcaneTooltip.Root>
					<ArcaneTooltip.Trigger class="w-full" disabledChild>
						<DropdownMenu.Item disabled>
							<EditIcon class="size-4" />
							{m.common_edit()}
						</DropdownMenu.Item>
					</ArcaneTooltip.Trigger>
					{@render lockedExplanation(lockedReason)}
				</ArcaneTooltip.Root>
			{:else}
				<DropdownMenu.Item onclick={() => onEditApiKey(item)}>
					<EditIcon class="size-4" />
					{m.common_edit()}
				</DropdownMenu.Item>
			{/if}
		</IfPermitted>

		<IfPermitted perm="apikeys:delete">
			<DropdownMenu.Separator />
			{#if lockedReason}
				<ArcaneTooltip.Root>
					<ArcaneTooltip.Trigger class="w-full" disabledChild>
						<DropdownMenu.Item variant="destructive" disabled>
							<TrashIcon class="size-4" />
							{m.common_delete()}
						</DropdownMenu.Item>
					</ArcaneTooltip.Trigger>
					{@render lockedExplanation(lockedReason)}
				</ArcaneTooltip.Root>
			{:else}
				<DropdownMenu.Item variant="destructive" onclick={() => handleDeleteApiKey(item.id, item.name)}>
					<TrashIcon class="size-4" />
					{m.common_delete()}
				</DropdownMenu.Item>
			{/if}
		</IfPermitted>
	</RowActionsMenu>
{/snippet}

<ArcaneTable
	persistKey="arcane-api-keys-table"
	items={apiKeys}
	bind:requestOptions
	bind:selectedIds
	bind:mobileFieldVisibility
	{bulkActions}
	selectionDisabled={!canDeleteApiKey}
	{onRetry}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={ApiKeyMobileCardSnippet}
>
	{#snippet emptyState()}
		<EmptyState icon={ApiKeyIcon} title={m.api_keys_empty()} description={m.create_api_key_for_scripts()} />
	{/snippet}
</ArcaneTable>
