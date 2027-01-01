<script lang="ts">
	import { resolve } from '$app/paths';
	import type { ImageListResponse, ImageSummary, VulnerabilityScanSummary } from '@getarcaneapp/types';
	import { Badge } from '@getarcaneapp/ui/badge';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import { Spinner } from '@getarcaneapp/ui/spinner';
	import * as Tooltip from '@getarcaneapp/ui/tooltip';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';
	import { SvelteMap } from 'svelte/reactivity';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import UniversalMobileCard from '#lib/components/arcane-table/cards/universal-mobile-card.svelte';
	import DigestCell from '#lib/components/arcane-table/cells/digest-cell.svelte';
	import InUseStatus from '#lib/components/arcane-table/cells/in-use-status.svelte';
	import RelativeTimeCell from '#lib/components/arcane-table/cells/relative-time-cell.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import type { ColumnSpec, MobileFieldVisibility, BulkAction } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import { HardenedImageBadge } from '#lib/components/badges/index.js';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import ImageUpdateItem from '#lib/components/image-update-item.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import VulnerabilityScanItem from '#lib/components/vulnerability/vulnerability-scan-item.svelte';
	import {
		DownloadIcon,
		TrashIcon,
		InspectIcon,
		ImagesIcon,
		VolumesIcon,
		ClockIcon,
		SearchIcon,
		ShieldCheckIcon,
		ProjectsIcon,
		ContainersIcon,
		LayersIcon,
		TagIcon
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { SessionCancelledError } from '#lib/services/api-service.js';
	import { imageService } from '#lib/services/image-service.js';
	import { vulnerabilityService } from '#lib/services/vulnerability-service.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import { featureStore } from '#lib/stores/features.store.svelte.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { activityToastOptions, extractActivityId } from '#lib/utils/activity-toast.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { bulkConfirmAndRun } from '#lib/utils/bulk-actions.js';
	import { getImageDisplayName } from '#lib/utils/docker.js';
	import {
		environmentHref,
		type EnvironmentPage,
		type EnvironmentRow,
		hasShownPermission,
		rowKey
	} from '#lib/utils/environments.js';
	import { bytes, formatDate } from '#lib/utils/formatting.js';
	import { hardenedImageDisplay, hardenedSupportSummary } from '#lib/utils/hardened-images.js';
	import { blockedUpdateTitle, isUntrackedLocalImage } from '#lib/utils/image-updates.js';
	import { inUseBadge } from '#lib/utils/mobile-card-badges.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import ImageTagDialog from './image-tag-dialog.svelte';

	type ImageRow = EnvironmentRow<ImageSummary>;

	let {
		images,
		selectedIds = $bindable(),
		requestOptions = $bindable(),
		onRetry,
		refreshError
	}: {
		images: EnvironmentPage<ImageListResponse>;
		selectedIds: string[];
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
		refreshError?: unknown;
	} = $props();

	const queryClient = useQueryClient();

	const isLoading = $state({
		removing: false,
		pulling: false,
		checking: false
	});

	const vulnerabilityManagementEnabled = $derived(
		environmentStore.shown.some((env) => featureStore.isEnabled('vulnerabilityManagement', env.id))
	);
	const canDeleteImage = $derived(hasShownPermission('images:delete'));
	const canPullImage = $derived(hasShownPermission('images:pull'));
	const canScanImage = $derived(vulnerabilityManagementEnabled && hasShownPermission('vulnerabilities:scan'));
	const canTagImage = $derived(hasShownPermission('images:tag'));
	const canPatchImage = $derived(hasShownPermission('images:patch'));
	const canReadImage = $derived(hasShownPermission('images:read'));

	let tagDialogImage = $state.raw<ImageRow | null>(null);
	let tablePreferences = $state<{ persistCustomSettings(settings: Record<string, unknown>): void }>();
	let customSettings = $state.raw<Record<string, unknown>>({});

	function setShowInternal(value: boolean) {
		customSettings = { ...customSettings, showInternalImages: value };
		tablePreferences?.persistCustomSettings(customSettings);
		requestOptions = {
			...requestOptions,
			includeInternal: value,
			pagination: { page: 1, limit: requestOptions.pagination?.limit ?? images.pagination.itemsPerPage }
		};
	}

	function invalidateImages() {
		return queryClient.invalidateQueries({ queryKey: queryKeys.images.listPrefix(environmentStore.shownKey) });
	}

	function handleDeleteSelected(ids: string[]) {
		const title =
			ids.length === 1
				? m.common_remove_title({ resource: m.common_image() })
				: m.images_remove_selected_title({ count: ids.length });
		const message =
			ids.length === 1
				? m.images_remove_selected_message_one()
				: m.images_remove_selected_message({ count: ids.length });
		bulkConfirmAndRun({
			ids,
			title,
			message,
			confirmLabel: m.common_remove(),
			destructive: true,
			checkboxes: [{ id: 'force', label: m.images_remove_force_label(), initialState: false }],
			runInEnvironment: (id, environmentId, checkboxStates) =>
				imageService.deleteImage(id, { force: !!checkboxStates['force'] }, environmentId),
			messages: {
				success: (count) => (count === 1 ? m.image_removed_successfully() : m.images_remove_success_many({ count })),
				partial: (success, total, failed) =>
					m.common_bulk_remove_partial({ success, total, failed, resource: m.images() }),
				failure: () =>
					ids.length === 1 ? m.failed_to_remove_image() : m.images_remove_failed_many({ count: ids.length })
			},
			setLoading: (loading) => (isLoading.removing = loading),
			onComplete: async (result) => {
				if (result.success > 0) await invalidateImages();
			},
			clearSelection: () => (selectedIds = []),
			sequential: true
		});
	}

	function pullableTag(image: ImageSummary): string | undefined {
		const tags = image.repoTags?.filter((tag) => tag !== '<none>:<none>') ?? [];
		return tags.find((tag) => !tag.includes('@')) ?? tags[0];
	}

	let selectedPullTags = $state.raw(new Map<string, string>());
	const pagePullTags = $derived(new Map(images.data.map((image) => [rowKey(image), pullableTag(image)])));

	function resolvePullTags(ids: string[]) {
		const tags = new SvelteMap<string, string>();
		for (const id of ids) {
			const tag = pagePullTags.has(id) ? pagePullTags.get(id) : selectedPullTags.get(id);
			if (tag) tags.set(id, tag);
		}
		return tags;
	}

	const pullTags = $derived(resolvePullTags(selectedIds ?? []));

	function setSelectedIds(next: string[]) {
		selectedPullTags = resolvePullTags(next);
		selectedIds = next;
	}

	async function pullSelectedImage(repoTag: string, environmentId: string) {
		const pulled = await imageService.pullImageStream(repoTag, undefined, environmentId);
		if (pulled.cancelled) throw new SessionCancelledError();
		if (!pulled.success) throw new Error(pulled.error ?? m.images_pull_failed());
		return pulled;
	}

	function handlePullSelected() {
		const tags = pullTags;
		const title = tags.size === 1 ? m.images_pull_image() : m.pull_count_images({ count: tags.size });
		const message =
			tags.size === 1 ? m.pull_images_confirm_message_one() : m.pull_images_confirm_message({ count: tags.size });
		bulkConfirmAndRun({
			ids: Array.from(tags.keys()),
			title,
			message,
			confirmLabel: m.pull(),
			runInEnvironment: (id, environmentId) =>
				pullSelectedImage(tags.get(rowKey({ id, environmentId, environmentTagged: true })) ?? '', environmentId),
			messages: {
				success: (count) => (count === 1 ? m.pulled_count_images_one() : m.pulled_count_images({ count })),
				partial: (success, total, failed) => m.pulled_images_partial({ success, total, failed }),
				failure: () => m.images_pull_failed()
			},
			setLoading: (loading) => (isLoading.pulling = loading),
			onComplete: async (result) => {
				if (result.success > 0) await invalidateImages();
			},
			clearSelection: () => (selectedIds = []),
			sequential: true
		});
	}

	async function deleteImage(image: ImageRow) {
		openConfirmDialog({
			title: m.common_remove_title({ resource: m.resource_image() }),
			message: m.common_remove_confirm({ resource: getImageDisplayName(image) }),
			checkboxes: [
				{
					id: 'force',
					label: m.images_remove_force_label(),
					initialState: false
				}
			],
			confirm: {
				label: m.common_remove(),
				destructive: true,
				action: async (checkboxStates) => {
					const force = !!checkboxStates['force'];
					isLoading.removing = true;

					const result = await tryCatch(imageService.deleteImage(image.id, { force }, image.environmentId));
					await handleApiResultWithCallbacks({
						result,
						message: m.failed_to_remove_image(),
						setLoadingState: () => {},
						onSuccess: async (data) => {
							toast.success(m.image_removed_successfully(), activityToastOptions(extractActivityId(data)));
							await invalidateImages();
						}
					});

					isLoading.removing = false;
				}
			}
		});
	}
	async function handleInlineImagePull(repoTag: string, environmentId: string) {
		if (!repoTag || repoTag === '<none>:<none>') {
			toast.error(m.images_pull_no_tag());
			return;
		}

		const result = await tryCatch(imageService.pullImage(repoTag, undefined, undefined, environmentId));
		await handleApiResultWithCallbacks({
			result,
			message: m.images_pull_failed(),
			setLoadingState: () => {},
			onSuccess: async (data) => {
				toast.success(m.images_pull_success({ repoTag }), activityToastOptions(extractActivityId(data)));
				await invalidateImages();
			}
		});
	}

	async function handleInlineVulnerabilityScan(image: ImageRow) {
		if (!canScanImage) return;
		const result = await tryCatch(vulnerabilityService.scanImage(image.id, image.environmentId));
		await handleApiResultWithCallbacks({
			result,
			message: m.vuln_scan_failed(),
			setLoadingState: () => {},
			onSuccess: async (data) => {
				await invalidateImages();

				if (data.status === 'completed') {
					toast.success(m.vuln_scan_completed(), activityToastOptions(data.activityId));
					return;
				}
				if (data.status === 'failed') {
					toast.error(data.error || m.vuln_scan_failed(), activityToastOptions(data.activityId));
					return;
				}

				toast.info(m.vuln_scan_started(), activityToastOptions(data.activityId));
			}
		});
	}

	async function handleExportImage(imageId: string, environmentId: string) {
		const url = await imageService.getImageExportUrl(imageId, environmentId);
		window.open(url, '_blank', 'noopener,noreferrer');
	}

	async function handleInlineImagePatch(imageId: string, environmentId: string) {
		const result = await tryCatch(imageService.patchImage(imageId, undefined, environmentId));
		await handleApiResultWithCallbacks({
			result,
			message: m.images_patch_failed(),
			setLoadingState: () => {},
			onSuccess: async (data) => {
				toast.info(m.images_patch_started({ patchedRef: data.patchedRef }), activityToastOptions(data.activityId));
			}
		});
	}

	async function handleVulnerabilityScanChanged(newScanSummary: VulnerabilityScanSummary) {
		if (newScanSummary.status === 'completed' || newScanSummary.status === 'failed') {
			await invalidateImages();
		}
	}

	const allColumns = $derived([
		...environmentColumns<ImageRow>(),
		{ accessorKey: 'id', title: m.common_id(), hidden: true },
		{ accessorKey: 'repo', title: m.resource_repository_cap(), sortable: true, cell: RepoCell },
		{
			accessorKey: 'inUse',
			title: m.common_status(),
			sortable: true,
			cell: StatusCell
		},
		{ accessorKey: 'size', title: m.common_size(), sortable: true, cell: SizeCell, align: 'right' },
		{
			id: 'updates',
			accessorFn: (row) => {
				if (isUntrackedLocalImage(row)) return 'local';
				if (row.updateInfo?.hasUpdate) return 'has_update';
				if (row.updateInfo?.updateType === 'local') return 'local';
				if (row.updateInfo?.error) return 'error';
				if (row.updateInfo) return 'up_to_date';
				return 'unknown';
			},
			title: m.updates(),
			class: 'min-w-table-update',
			cell: UpdatesCell
		},
		{ accessorKey: 'repoTags', title: m.common_tags(), cell: TagCell },
		{
			id: 'vulnerabilities',
			accessorFn: (row) => {
				if (!row.vulnerabilityScan) return 'not_scanned';
				if (row.vulnerabilityScan.status === 'failed') return 'error';
				if (row.vulnerabilityScan.status === 'completed') {
					const total = row.vulnerabilityScan.summary?.total ?? 0;
					const critical = row.vulnerabilityScan.summary?.critical ?? 0;
					const high = row.vulnerabilityScan.summary?.high ?? 0;
					if (critical > 0) return 'critical';
					if (high > 0) return 'high';
					if (total > 0) return 'has_vulnerabilities';
					return 'clean';
				}
				return 'scanning';
			},
			title: m.vuln_title(),
			sortable: true,
			class: 'min-w-table-security',
			cell: VulnerabilitiesCell,
			align: 'center'
		},
		{
			id: 'hardened',
			accessorFn: (row) => row.hardened?.supportStatus ?? 'none',
			title: m.end_of_life(),
			hidden: true,
			cell: HardenedCell
		},
		{
			accessorKey: 'created',
			title: m.common_created(),
			hidden: true,
			sortable: true,
			cellComponent: RelativeTimeCell
		},
		{
			accessorKey: 'usedBy',
			title: m.images_used_by(),
			hidden: true,
			cell: UsedByCell
		}
	] satisfies ColumnSpec<ImageRow>[]);

	const columns = $derived(
		allColumns.filter((column) => vulnerabilityManagementEnabled || column.id !== 'vulnerabilities')
	);

	const allMobileFields = [
		{ id: 'id', label: m.common_id(), defaultVisible: false },
		{ id: 'repoTags', label: m.common_tags(), defaultVisible: true },
		{ id: 'inUse', label: m.common_status(), defaultVisible: true },
		{ id: 'usedBy', label: m.images_used_by(), defaultVisible: false },
		{ id: 'updates', label: m.updates(), defaultVisible: false },
		{ id: 'vulnerabilities', label: m.vuln_title(), defaultVisible: false },
		{ id: 'hardened', label: m.docker_hardened_image(), defaultVisible: true },
		{ id: 'size', label: m.common_size(), defaultVisible: true },
		{ id: 'created', label: m.common_created(), defaultVisible: true }
	];

	const mobileFields = $derived(
		allMobileFields.filter((field) => vulnerabilityManagementEnabled || field.id !== 'vulnerabilities')
	);

	const bulkActions = $derived.by<BulkAction[]>(() => [
		{
			id: 'pull',
			label: m.pull_selected_count({ count: pullTags.size }),
			action: 'pull',
			onclick: handlePullSelected,
			loading: isLoading.pulling,
			disabled: !canPullImage || isLoading.pulling || pullTags.size === 0,
			disabledReason: pullTags.size === 0 ? m.images_pull_no_tag() : undefined,
			icon: DownloadIcon
		},
		{
			id: 'remove',
			label: m.common_remove_selected_count({ count: selectedIds?.length ?? 0 }),
			action: 'remove',
			onclick: handleDeleteSelected,
			loading: isLoading.removing,
			disabled: !canDeleteImage || isLoading.removing,
			icon: TrashIcon
		}
	]);

	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});
</script>

{#snippet RepoCell({ item }: { item: ImageRow })}
	<div class="flex items-center gap-2">
		{#if item.repo && item.repo !== '<none>'}
			<a
				class="font-medium whitespace-nowrap hover:underline"
				href={resolve(`/(app)/images/[imageId]?env=${encodeURIComponent(item.environmentId)}`, { imageId: item.id })}
			>
				{item.repo}
			</a>
		{:else}
			<span class="text-muted-foreground italic">{m.images_untagged()}</span>
		{/if}
		{#if item.internal}
			<Badge variant="blue">{m.internal()}</Badge>
		{/if}
		{#if item.hardened}
			<HardenedImageBadge info={item.hardened} />
		{/if}
	</div>
{/snippet}

{#snippet HardenedCell({ item }: { item: ImageRow })}
	{#if item.hardened?.endOfLifeDate}
		<div class="flex flex-col">
			<span class="whitespace-nowrap">{formatDate(item.hardened.endOfLifeDate, { timeZone: 'UTC' })}</span>
			<span class="text-xs whitespace-nowrap text-muted-foreground">{hardenedSupportSummary(item.hardened)}</span>
		</div>
	{:else}
		<span class="text-muted-foreground">—</span>
	{/if}
{/snippet}

{#snippet TagCell({ item }: { item: ImageRow })}
	{#if item.repoTags && item.repoTags.length > 0 && item.repoTags[0] !== '<none>:<none>'}
		<div class="flex flex-wrap gap-1.5">
			{#each item.repoTags as repoTag, tagIndex (`${repoTag}-${tagIndex}`)}
				<Badge variant="outline">{repoTag.split(':').pop() || repoTag}</Badge>
			{/each}
		</div>
	{:else if item.pinnedReferences && item.pinnedReferences.length > 0 && item.pinnedReferences[0]}
		<div class="flex flex-wrap items-center gap-1.5">
			{#each item.pinnedReferences as pin, pinIndex (`${pin}-${pinIndex}`)}
				{const digestAt = $derived(pin.indexOf('@'))}
				{const pinName = $derived(digestAt === -1 ? pin : pin.slice(0, digestAt))}
				{const tagAt = $derived(pinName.lastIndexOf(':'))}
				<div class="flex items-center gap-1.5">
					{#if tagAt > pinName.lastIndexOf('/')}
						<Badge variant="outline">{pinName.slice(tagAt + 1)}</Badge>
					{/if}
					<DigestCell value={digestAt === -1 ? pin : pin.slice(digestAt + 1)} />
				</div>
			{/each}
		</div>
	{:else if item.tag && item.tag !== '<none>'}
		<Badge variant="outline">{item.tag}</Badge>
	{:else}
		<span class="text-muted-foreground italic">{m.images_untagged()}</span>
	{/if}
{/snippet}

{#snippet SizeCell({ value }: { value: unknown })}
	{bytes.format(Number(value ?? 0))}
{/snippet}

{#snippet StatusCell({ item }: { item: ImageRow })}
	<InUseStatus inUse={item.inUse} />
{/snippet}

{#snippet UsageBadgeList(usages: NonNullable<ImageSummary['usedBy']>, environmentId: string)}
	{#each usages as usage, usageIndex (`${usage.type}-${usage.id ?? usage.name}-${usageIndex}`)}
		{#if usage.type === 'project'}
			{#if usage.id}
				<Badge
					variant="outline"
					maxWidth="resource-name"
					title={usage.name}
					href={environmentHref(`/projects/${encodeURIComponent(usage.id)}`, environmentId)}
				>
					<ProjectsIcon class="size-3 shrink-0" />
					<span class="min-w-0 truncate">{usage.name}</span>
				</Badge>
			{:else}
				<Badge variant="outline" maxWidth="resource-name" title={usage.name}>
					<ProjectsIcon class="size-3 shrink-0" />
					<span class="min-w-0 truncate">{usage.name}</span>
				</Badge>
			{/if}
		{:else if usage.id}
			<Badge
				variant="outline"
				maxWidth="resource-name"
				title={usage.name}
				href={environmentHref(`/containers/${encodeURIComponent(usage.id)}`, environmentId)}
			>
				<ContainersIcon class="size-3 shrink-0" />
				<span class="min-w-0 truncate">{usage.name}</span>
			</Badge>
		{:else}
			<Badge variant="outline" maxWidth="resource-name" title={usage.name}>
				{#if usage.type === 'stack'}
					<LayersIcon class="size-3 shrink-0" />
				{:else}
					<ContainersIcon class="size-3 shrink-0" />
				{/if}
				<span class="min-w-0 truncate">{usage.name}</span>
			</Badge>
		{/if}
	{/each}
{/snippet}

{#snippet UsedByCell({ item }: { item: ImageRow })}
	{#if item.usedBy && item.usedBy.length > 0}
		{const maxVisible = $derived(3)}
		{const hasOverflow = $derived(item.usedBy.length > maxVisible)}
		{const visibleUsage = $derived(hasOverflow ? item.usedBy.slice(0, maxVisible) : item.usedBy)}
		{const overflowUsage = $derived(hasOverflow ? item.usedBy.slice(maxVisible) : [])}
		<div class="flex flex-wrap gap-1.5">
			{@render UsageBadgeList(visibleUsage, item.environmentId)}
			{#if hasOverflow}
				<Tooltip.Provider>
					<Tooltip.Root>
						<Tooltip.Trigger>
							<Badge variant="outline">+{overflowUsage.length}</Badge>
						</Tooltip.Trigger>
						<Tooltip.Content class="pointer-events-auto">
							<div class="flex max-w-xs flex-wrap gap-1.5">
								{@render UsageBadgeList(overflowUsage, item.environmentId)}
							</div>
						</Tooltip.Content>
					</Tooltip.Root>
				</Tooltip.Provider>
			{/if}
		</div>
	{:else}
		<span class="text-muted-foreground">—</span>
	{/if}
{/snippet}

{#snippet UpdatesCell({ item }: { item: ImageRow })}
	<div class="flex min-w-table-update items-center">
		<ImageUpdateItem
			updateInfo={item.updateInfo}
			imageId={item.id}
			environmentId={item.environmentId}
			repo={item.repo}
			tag={item.tag}
			isLocal={isUntrackedLocalImage(item)}
			onUpdated={invalidateImages}
		/>
	</div>
{/snippet}

{#snippet VulnerabilitiesCell({ item }: { item: ImageRow })}
	<!-- The column shows when any environment scans; each row needs its own environment to. -->
	{#if featureStore.isEnabled('vulnerabilityManagement', item.environmentId)}
		<div class="flex min-w-table-security items-center justify-center">
			<VulnerabilityScanItem
				scanSummary={item.vulnerabilityScan}
				imageId={item.id}
				environmentId={item.environmentId}
				onScanned={handleVulnerabilityScanChanged}
			/>
		</div>
	{/if}
{/snippet}

{#snippet MobileTagsValue(item: ImageRow)}
	{#if item.repoTags && item.repoTags.length > 0 && item.repoTags[0] !== '<none>:<none>'}
		<span class="font-mono text-xs">{item.repoTags.map((rt) => rt.split(':').pop() || rt).join(', ')}</span>
	{:else if item.pinnedReferences && item.pinnedReferences.length > 0}
		<span class="font-mono text-xs break-all whitespace-normal select-all">
			{item.pinnedReferences[0]}
			{#if item.pinnedReferences.length > 1}
				<span class="ml-1 font-sans text-muted-foreground">+{item.pinnedReferences.length - 1}</span>
			{/if}
		</span>
	{:else if item.tag && item.tag !== '<none>'}
		<span class="font-mono text-xs">{item.tag}</span>
	{:else}
		<span class="text-muted-foreground italic">{m.images_untagged()}</span>
	{/if}
{/snippet}

{#snippet ImageMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: ImageRow;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={(item) => ({
			component: ImagesIcon,
			variant: item.inUse ? 'emerald' : 'amber'
		})}
		title={(item) => {
			if (item.repo && item.repo !== '<none>') return item.repo;
			if (item.pinnedReferences && item.pinnedReferences.length > 0 && item.pinnedReferences[0]) {
				return item.pinnedReferences[0];
			}
			return m.images_untagged();
		}}
		subtitle={(item) => ((mobileFieldVisibility['id'] ?? false) ? item.id : null)}
		badges={[
			inUseBadge(mobileFieldVisibility['inUse'] ?? true),
			(item: ImageRow) => (item.internal ? { variant: 'blue' as const, text: m.internal() } : null),
			(item: ImageRow) => {
				if (!(mobileFieldVisibility['hardened'] ?? true) || !item.hardened) return null;
				const display = hardenedImageDisplay(item.hardened);
				return { variant: display.variant, text: display.label };
			},
			(item: ImageRow) => {
				if (!(mobileFieldVisibility['updates'] ?? false)) return null;
				if (isUntrackedLocalImage(item)) {
					return { variant: 'gray' as const, text: m.image_update_local_title() };
				}
				if (blockedUpdateTitle(item.updateInfo)) return { variant: 'amber' as const, text: m.blocked() };
				if (item.updateInfo?.hasUpdate) return { variant: 'blue' as const, text: m.images_has_updates() };
				if (item.updateInfo?.updateType === 'local')
					return { variant: 'gray' as const, text: m.image_update_local_title() };
				if (item.updateInfo?.error) return { variant: 'red' as const, text: m.common_error() };
				if (item.updateInfo) return { variant: 'green' as const, text: m.images_no_updates() };
				return { variant: 'gray' as const, text: m.common_unknown() };
			}
		]}
		fields={[
			{
				label: m.common_size(),
				getValue: (item: ImageRow) => bytes.format(Number(item.size ?? 0)),
				icon: VolumesIcon,
				iconVariant: 'blue' as const,
				show: mobileFieldVisibility['size'] ?? true
			},
			{
				label: m.common_tags(),
				getValue: (item: ImageRow) => item,
				type: 'component',
				component: MobileTagsValue,
				icon: ImagesIcon,
				iconVariant: 'purple' as const,
				show: mobileFieldVisibility['repoTags'] ?? true
			},
			{
				label: m.images_used_by(),
				getValue: (item: ImageRow) => item.usedBy?.map((usage) => usage.name).join(', ') || '—',
				icon: ImagesIcon,
				iconVariant: 'purple' as const,
				show: mobileFieldVisibility['usedBy'] ?? false
			}
		]}
		footer={
			(mobileFieldVisibility['created'] ?? true)
				? {
						label: m.common_created(),
						getValue: (item) => item.created,
						icon: ClockIcon
					}
				: undefined
		}
		rowActions={RowActions}
		href={(item: ImageRow) =>
			resolve(`/(app)/images/[imageId]?env=${encodeURIComponent(item.environmentId)}`, { imageId: item.id })
		}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: ImageRow })}
	{const envId = $derived(item.environmentId)}
	<RowActionsMenu
		resource={{ type: 'image', id: item.id, envId: item.environmentId }}
		name={item.repo && item.repo !== '<none>' ? `${item.repo}:${item.tag}` : item.id}
	>
		<DropdownMenu.Item href={resolve(`/(app)/images/[imageId]?env=${encodeURIComponent(envId)}`, { imageId: item.id })}>
			<InspectIcon class="size-4" />
			{m.common_inspect()}
		</DropdownMenu.Item>

		{#if canPullImage || canScanImage || canTagImage || canReadImage}
			<DropdownMenu.Separator />
		{/if}

		{#if canTagImage && hasPermission('images:tag', envId)}
			<DropdownMenu.Item onclick={() => (tagDialogImage = item)}>
				<TagIcon class="size-4" />
				{m.images_tag_image()}
			</DropdownMenu.Item>
		{/if}

		{#if canReadImage && hasPermission('images:read', envId)}
			<DropdownMenu.Item onclick={() => handleExportImage(item.id, envId)}>
				<DownloadIcon class="size-4" />
				{m.images_export()}
			</DropdownMenu.Item>
		{/if}

		<!-- Prefer a real tag: a digest name kept beside it would pull the old pinned image. -->
		{const usableTag = $derived(pullableTag(item))}
		{#if canPullImage && hasPermission('images:pull', envId)}
			<DropdownMenu.Item onclick={() => handleInlineImagePull(usableTag || '', envId)} disabled={!usableTag}>
				<DownloadIcon class="size-4" />
				{m.pull()}
			</DropdownMenu.Item>
		{/if}

		{#if
			canScanImage &&
			featureStore.isEnabled('vulnerabilityManagement', envId) &&
			hasPermission('vulnerabilities:scan', envId)
		}
			<DropdownMenu.Item onclick={() => handleInlineVulnerabilityScan(item)}>
				<SearchIcon class="size-4" />
				{m.vuln_scan()}
			</DropdownMenu.Item>
		{/if}

		{#if canPatchImage && hasPermission('images:patch', envId)}
			{const imageIsLocal = $derived(!item.repoDigests || item.repoDigests.length === 0)}
			<DropdownMenu.Item onclick={() => handleInlineImagePatch(item.id, envId)} disabled={imageIsLocal || !usableTag}>
				<ShieldCheckIcon class="size-4" />
				<div class="flex flex-col items-start">
					<span>{m.images_patch()}</span>
					{#if imageIsLocal}
						<span class="text-xs text-muted-foreground">{m.security_local_image_unpatchable()}</span>
					{/if}
				</div>
			</DropdownMenu.Item>
		{/if}

		{#if canDeleteImage && hasPermission('images:delete', envId)}
			<DropdownMenu.Separator />

			<DropdownMenu.Item variant="destructive" onclick={() => deleteImage(item)} disabled={isLoading.removing}>
				{#if isLoading.removing}
					<Spinner class="size-4" />
				{:else}
					<TrashIcon class="size-4" />
				{/if}
				{m.common_remove()}
			</DropdownMenu.Item>
		{/if}
	</RowActionsMenu>
{/snippet}

{#snippet CustomViewOptions()}
	<DropdownMenu.CheckboxItem
		checked={requestOptions.includeInternal}
		onCheckedChange={(checked) => setShowInternal(!!checked)}
	>
		{`${m.common_show()} ${m.internal()} ${m.images()}`}
	</DropdownMenu.CheckboxItem>
{/snippet}

<ArcaneTable
	bind:this={tablePreferences}
	persistKey="arcane-image-table"
	items={images}
	bind:requestOptions
	bind:selectedIds={() => selectedIds, setSelectedIds}
	bind:mobileFieldVisibility
	bind:customSettings
	{bulkActions}
	{onRetry}
	{refreshError}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={ImageMobileCardSnippet}
	customViewOptions={CustomViewOptions}
>
	{#snippet emptyState()}
		<EmptyState icon={ImagesIcon} title={m.no_images_yet()} description={m.pull_or_build_image_to_start()} />
	{/snippet}
</ArcaneTable>

{#if tagDialogImage}
	<ImageTagDialog
		open={!!tagDialogImage}
		imageId={tagDialogImage.id}
		environmentId={tagDialogImage.environmentId}
		defaultRepository={tagDialogImage.repo !== '<none>' ? tagDialogImage.repo : ''}
		onOpenChange={(open) => {
			if (!open) tagDialogImage = null;
		}}
		onTagged={invalidateImages}
	/>
{/if}
