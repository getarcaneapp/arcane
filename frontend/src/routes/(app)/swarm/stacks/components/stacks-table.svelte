<script lang="ts">
	import { resolve } from '$app/paths';
	import type { PaginatedSwarmStackSummary, SwarmStackSummary } from '@getarcaneapp/types';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';
	import { SvelteSet } from 'svelte/reactivity';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import RelativeTimeCell from '#lib/components/arcane-table/cells/relative-time-cell.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import type { ColumnSpec, MobileFieldVisibility } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import IfPermitted from '#lib/components/if-permitted.svelte';
	import ProjectUpdateItem from '#lib/components/project-update-item.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { CalendarIcon, LayersIcon, InspectIcon, TrashIcon, StopIcon, PlayIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { invalidateSwarmStackLists } from '#lib/query/swarm.js';
	import { imageService } from '#lib/services/image-service.js';
	import { swarmService } from '#lib/services/swarm-service.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { getProjectUpdateStatus, getProjectUpdateText, getProjectUpdateVariant } from '#lib/utils/docker.js';
	import { rowKey, type EnvironmentPage, type EnvironmentRow } from '#lib/utils/environments.js';
	import { tryCatch } from '#lib/utils/try-catch.js';
	import { summarizeUpdateCheckResult } from '#lib/utils/update-actions.js';

	import { bringDownStack, bringUpStack } from '../stack-actions.js';

	let {
		stacks,
		scope,
		requestOptions = $bindable(),
		onRetry
	}: {
		stacks: StackPage;
		scope: string;
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
	} = $props();

	const queryClient = useQueryClient();

	type StackRow = EnvironmentRow<SwarmStackSummary>;
	type StackPage = EnvironmentPage<PaginatedSwarmStackSummary>;

	let isLoading = $state(false);

	function handleDelete(stack: StackRow) {
		openConfirmDialog({
			title: m.common_delete_title({ resource: m.swarm_stack() }),
			message: m.common_delete_confirm({ resource: stack.name }),
			confirm: {
				label: m.common_delete(),
				destructive: true,
				action: async () => {
					isLoading = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(swarmService.removeStack(stack.name, stack.environmentId)),
						message: m.common_delete_failed({ resource: `${m.swarm_stack()} "${stack.name}"` }),
						setLoadingState: (v) => (isLoading = v),
						onSuccess: async () => {
							toast.success(m.common_delete_success({ resource: `${m.swarm_stack()} "${stack.name}"` }));
							await invalidateSwarmStackLists(queryClient, stack.environmentId);
						}
					});
				}
			}
		});
	}

	const checkingStacks = new SvelteSet<string>();

	async function handleCheckUpdates(stack: StackRow) {
		const key = rowKey(stack);
		checkingStacks.add(key);
		await handleApiResultWithCallbacks({
			result: await tryCatch(imageService.checkMultipleImages(stack.updateInfo?.imageRefs ?? [], stack.environmentId)),
			message: m.containers_check_updates_failed(),
			setLoadingState: (loading) => {
				if (!loading) checkingStacks.delete(key);
			},
			onSuccess: async (results) => {
				summarizeUpdateCheckResult({ errorMessage: Object.values(results).find(({ error }) => error)?.error });
				await invalidateSwarmStackLists(queryClient, stack.environmentId);
			}
		});
	}

	function stackActionOptions(stack: StackRow) {
		return {
			name: stack.name,
			environmentId: stack.environmentId,
			setLoading: (loading: boolean) => (isLoading = loading),
			onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.swarm.listPrefix(scope, 'stacks') })
		};
	}

	const columns = $derived([
		{ accessorKey: 'id', title: m.common_id(), hidden: true },
		...environmentColumns<StackRow>(),
		{ accessorKey: 'name', title: m.common_name(), sortable: true, cell: NameCell },
		{ accessorKey: 'services', title: m.services(), sortable: true },
		{
			id: 'updates',
			accessorFn: (row) => getProjectUpdateStatus(row.updateInfo),
			title: m.updates(),
			sortable: false,
			cell: UpdatesCell
		},
		{ accessorKey: 'createdAt', title: m.common_created(), sortable: true, cellComponent: RelativeTimeCell },
		{ accessorKey: 'updatedAt', title: m.common_updated(), sortable: true, cellComponent: RelativeTimeCell }
	] satisfies ColumnSpec<StackRow>[]);

	const mobileFields = [
		{ id: 'services', label: m.services(), defaultVisible: true },
		{ id: 'updates', label: m.updates(), defaultVisible: true },
		{ id: 'createdAt', label: m.common_created(), defaultVisible: true },
		{ id: 'updatedAt', label: m.common_updated(), defaultVisible: false }
	];

	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});
</script>

{#snippet NameCell({ item }: { item: StackRow })}
	<a
		href={resolve(`/(app)/swarm/stacks/[name]?env=${encodeURIComponent(item.environmentId)}`, {
			name: encodeURIComponent(item.name)
		})}
		class="font-medium hover:underline"
	>
		{item.name}
	</a>
{/snippet}

{#snippet UpdatesCell({ item }: { item: StackRow })}
	{#if item.updateInfo}
		<ProjectUpdateItem
			updateInfo={item.updateInfo}
			environmentId={item.environmentId}
			onCheck={hasPermission('image-updates:check', item.environmentId) ? () => handleCheckUpdates(item) : undefined}
			checking={checkingStacks.has(rowKey(item))}
		/>
	{/if}
{/snippet}

{#snippet StackMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: StackRow;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={() => ({
			component: LayersIcon,
			variant: 'purple'
		})}
		title={(item: StackRow) => item.name}
		badges={[
			(item: StackRow) =>
				item.updateInfo && (mobileFieldVisibility['updates'] ?? true)
					? { variant: getProjectUpdateVariant(item.updateInfo), text: getProjectUpdateText(item.updateInfo) }
					: null
		]}
		fields={[
			{
				label: m.services(),
				getValue: (item: StackRow) => String(item.services),
				icon: LayersIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['services'] ?? true
			},
			{
				label: m.common_updated(),
				getValue: (item: StackRow) => item.updatedAt,
				type: 'date' as const,
				icon: LayersIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['updatedAt'] ?? false
			}
		]}
		footer={
			(mobileFieldVisibility['createdAt'] ?? true)
				? {
						label: m.common_created(),
						getValue: (item: StackRow) => item.createdAt,
						icon: CalendarIcon
					}
				: undefined
		}
		rowActions={RowActions}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: StackRow })}
	<RowActionsMenu name={item.name} triggerClass="relative size-8 p-0" iconClass="">
		<DropdownMenu.Item
			href={resolve(`/(app)/swarm/stacks/[name]?env=${encodeURIComponent(item.environmentId)}`, {
				name: encodeURIComponent(item.name)
			})}
		>
			<InspectIcon class="size-4" />
			{m.common_inspect()}
		</DropdownMenu.Item>
		<IfPermitted perm="swarm-stacks:update" envId={item.environmentId}>
			{#if item.services > 0}
				<DropdownMenu.Item onclick={() => bringDownStack(stackActionOptions(item))} disabled={isLoading}>
					<StopIcon class="size-4" />
					{m.common_down()}
				</DropdownMenu.Item>
			{:else if item.hasSource}
				<DropdownMenu.Item onclick={() => bringUpStack(stackActionOptions(item))} disabled={isLoading}>
					<PlayIcon class="size-4" />
					{m.common_up()}
				</DropdownMenu.Item>
			{/if}
		</IfPermitted>
		<IfPermitted perm="swarm-stacks:delete" envId={item.environmentId}>
			<DropdownMenu.Separator />
			<DropdownMenu.Item variant="destructive" onclick={() => handleDelete(item)} disabled={isLoading}>
				<TrashIcon class="size-4" />
				{m.common_delete()}
			</DropdownMenu.Item>
		</IfPermitted>
	</RowActionsMenu>
{/snippet}

<ArcaneTable
	persistKey="arcane-swarm-stacks-table"
	items={stacks}
	bind:requestOptions
	bind:mobileFieldVisibility
	selectionDisabled={true}
	{onRetry}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={StackMobileCardSnippet}
>
	{#snippet emptyState()}
		<EmptyState icon={LayersIcon} title={m.no_stacks_yet()} description={m.deploy_stack_to_run_compose_on_swarm()} />
	{/snippet}
</ArcaneTable>
