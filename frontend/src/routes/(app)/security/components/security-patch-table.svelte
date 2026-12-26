<script lang="ts">
	import { resolve } from '$app/paths';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import type { ColumnSpec } from '#lib/components/arcane-table/arcane-table.types.svelte.js';
	import UniversalMobileCard from '#lib/components/arcane-table/cards/universal-mobile-card.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import MonoCell from '#lib/components/vulnerability/mono-cell.svelte';
	import { ShieldCheckIcon, ImagesIcon, ClockIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import type { PatchTargetPage, PatchTargetRow } from '#lib/query/vulnerabilities.js';
	import { imageService } from '#lib/services/image-service.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { activityToastOptions } from '#lib/utils/activity-toast.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { formatDateTimeShort } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';
	import { vulnerabilityEnvironments } from '#lib/utils/vulnerability.js';

	let {
		targets,
		requestOptions = $bindable(),
		onRetry
	}: {
		targets: PatchTargetPage;
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
	} = $props();

	const queryClient = useQueryClient();

	const canPatchImage = $derived(vulnerabilityEnvironments().some((env) => hasPermission('images:patch', env.id)));

	async function handlePatchImage(item: PatchTargetRow) {
		if (!hasPermission('images:patch', item.environmentId)) return;
		// The fixable counts come from the stored scan, so patch from that report.
		const record = await tryCatch(imageService.patchImage(item.imageId, { scanId: item.imageId }, item.environmentId));
		if (record.error !== null) {
			console.error('Failed to patch image:', record.error);
			toast.error(m.images_patch_failed(), { description: extractApiErrorMessage(record.error) });
			return;
		}
		toast.info(
			m.images_patch_started({ patchedRef: record.data.patchedRef }),
			activityToastOptions(record.data.activityId)
		);
		await queryClient.invalidateQueries({ queryKey: queryKeys.images.patchTargetsPrefix(environmentStore.shownKey) });
	}

	function lastPatchState(
		item: PatchTargetRow
	): { label: string; variant: 'green' | 'red' | 'blue' | 'amber' | 'gray' } | null {
		const patch = item.lastPatch;
		if (!patch) return null;
		if (patch.status === 'failed') return { label: m.common_failed(), variant: 'red' };
		if (patch.status !== 'completed') return { label: m.common_running(), variant: 'blue' };
		if (item.patchRemoved) return { label: m.removed(), variant: 'gray' };
		const scan = item.lastPatchScan;
		if (scan?.status === 'pending' || scan?.status === 'scanning') {
			return { label: m.security_verify_scan_pending(), variant: 'blue' };
		}
		if (scan?.status === 'failed') return { label: m.security_verify_failed(), variant: 'amber' };
		return { label: m.common_success(), variant: 'green' };
	}

	function lastPatchTooltip(item: PatchTargetRow) {
		const patch = item.lastPatch;
		if (!patch) return '';
		if (patch.status === 'failed' && patch.error) {
			return patch.error;
		}
		if (patch.status === 'completed' && item.lastPatchScan?.status === 'completed') {
			return `${m.security_fixable_after_patch({ count: item.lastPatchScan.fixableCount })} · ${formatDateTimeShort(patch.createdAt)}`;
		}
		return formatDateTimeShort(patch.createdAt);
	}

	const columns = $derived([
		...environmentColumns<PatchTargetRow>(),
		{ id: 'imageName', accessorKey: 'imageRef', title: m.common_image(), sortable: true, cell: ImageCell },
		{ accessorKey: 'fixableCount', title: m.security_fixable(), sortable: true, cell: FixableCell },
		{ accessorKey: 'scanTime', title: m.security_last_scanned(), sortable: true, cell: ScannedCell },
		{ id: 'lastPatch', title: m.security_last_patch(), cell: LastPatchCell },
		{ id: 'patchedRef', title: m.security_patched_ref(), cell: PatchedRefCell }
	] satisfies ColumnSpec<PatchTargetRow>[]);

	const mobileFields = [
		{ id: 'imageRef', label: m.common_image(), defaultVisible: true },
		{ id: 'fixableCount', label: m.security_fixable(), defaultVisible: true },
		{ id: 'scanTime', label: m.security_last_scanned(), defaultVisible: true },
		{ id: 'lastPatch', label: m.security_last_patch(), defaultVisible: true },
		{ id: 'patchedRef', label: m.security_patched_ref(), defaultVisible: true }
	];
</script>

{#snippet PatchedRefCell({ item }: { item: PatchTargetRow })}
	{#if item.lastPatch?.status === 'completed' && !item.patchRemoved}
		<MonoCell value={item.lastPatch.patchedRef} />
	{:else}
		<span class="text-xs text-muted-foreground">-</span>
	{/if}
{/snippet}

{#snippet ImageCell({ item }: { item: PatchTargetRow })}
	<a
		class="truncate text-sm font-medium hover:underline"
		href={resolve(`/(app)/images/[imageId]?env=${encodeURIComponent(item.environmentId)}`, { imageId: item.imageId })}
	>
		{item.imageRef}
	</a>
{/snippet}

{#snippet FixableCell({ item }: { item: PatchTargetRow })}
	{#if item.fixableCount > 0}
		<span class="text-sm">
			<span class="font-semibold text-foreground tabular-nums">{item.fixableCount}</span>
			<span class="text-xs text-muted-foreground">/ {item.totalCount} CVEs</span>
		</span>
	{:else}
		<span class="text-xs text-muted-foreground">{m.security_no_fixable()}</span>
	{/if}
{/snippet}

{#snippet ScannedCell({ item }: { item: PatchTargetRow })}
	<span class="text-sm text-muted-foreground">{formatDateTimeShort(item.scanTime)}</span>
{/snippet}

{#snippet LastPatchCell({ item }: { item: PatchTargetRow })}
	{const state = $derived(lastPatchState(item))}
	{#if state}
		<div class="flex items-center" title={lastPatchTooltip(item)}>
			<Badge variant={state.variant} size="sm" minWidth="20">{state.label}</Badge>
		</div>
	{:else}
		<span class="text-xs text-muted-foreground">{m.security_not_patched()}</span>
	{/if}
{/snippet}

{#snippet PatchTargetMobileCard({
	item,
	mobileFieldVisibility
}: {
	item: PatchTargetRow;
	mobileFieldVisibility: Record<string, boolean>;
})}
	<UniversalMobileCard
		{item}
		icon={() => ({ component: ShieldCheckIcon, variant: item.fixableCount > 0 ? 'amber' : 'emerald' })}
		title={(item) => item.imageRef}
		subtitle={(item) => {
			if (!(mobileFieldVisibility['fixableCount'] ?? true)) return null;
			if (item.fixableCount > 0) return `${item.fixableCount} / ${item.totalCount} CVEs`;
			return m.security_no_fixable();
		}}
		badges={[
			(item) => {
				if (!(mobileFieldVisibility['lastPatch'] ?? true)) return null;
				const state = lastPatchState(item);
				return state ? { variant: state.variant, text: state.label } : null;
			}
		]}
		fields={[
			{
				label: m.security_last_scanned(),
				getValue: (item) => formatDateTimeShort(item.scanTime),
				icon: ClockIcon,
				iconVariant: 'gray',
				show: mobileFieldVisibility['scanTime'] ?? true
			},
			{
				label: m.security_last_patch(),
				getValue: (item) => (item.patchRemoved ? '-' : (item.lastPatch?.patchedRef ?? m.security_not_patched())),
				type: 'mono',
				icon: ImagesIcon,
				iconVariant: 'gray',
				show: mobileFieldVisibility['lastPatch'] ?? true
			}
		]}
	/>
{/snippet}

{#snippet rowActions({ item }: { item: PatchTargetRow })}
	<RowActionsMenu name={item.imageRef}>
		<DropdownMenu.Item
			onclick={() => handlePatchImage(item)}
			disabled={item.localOnly || item.fixableCount === 0 || !hasPermission('images:patch', item.environmentId)}
		>
			<ShieldCheckIcon class="size-4" />
			<div class="flex flex-col items-start">
				<span>{m.images_patch()}</span>
				{#if item.localOnly}
					<span class="text-xs text-muted-foreground">{m.security_local_image_unpatchable()}</span>
				{:else if item.fixableCount === 0}
					<span class="text-xs text-muted-foreground">{m.security_nothing_to_patch()}</span>
				{/if}
			</div>
		</DropdownMenu.Item>
	</RowActionsMenu>
{/snippet}

<ArcaneTable
	persistKey="arcane-security-patch-table"
	items={targets}
	bind:requestOptions
	{onRetry}
	{columns}
	mobileCard={PatchTargetMobileCard}
	{mobileFields}
	selectionDisabled
	rowActions={canPatchImage ? rowActions : undefined}
/>
