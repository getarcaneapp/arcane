<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import type { ColumnSpec, MobileFieldVisibility } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import {
		UsersIcon,
		EnvironmentsIcon,
		InspectIcon,
		TrashIcon,
		AgentConnectionIcon,
		AddIcon,
		CloseIcon,
		TagIcon
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { swarmService } from '#lib/services/swarm-service.js';
	import type { SwarmNodeAgentDeployment, SwarmNode } from '#lib/types/swarm.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import type { SwarmNodesPaginatedResponse } from '#lib/types/ui/swarm.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasAnyPermission, hasPermission } from '#lib/utils/auth.js';
	import { type EnvironmentPage, type EnvironmentRow } from '#lib/utils/environments.js';
	import { capitalizeFirstLetter } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import { getSwarmNodeAgentActionLabel, getSwarmNodeAgentLabel, getSwarmNodeAgentVariant } from '../agent-status';
	import SwarmNodeAgentDialog from './swarm-node-agent-dialog.svelte';
	import SwarmNodeLabelDialog from './swarm-node-label-dialog.svelte';

	let {
		nodes,
		scope,
		requestOptions = $bindable(),
		onRetry
	}: {
		nodes: NodePage;
		scope: string;
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
	} = $props();

	const queryClient = useQueryClient();

	type NodeRow = EnvironmentRow<SwarmNode>;
	type NodePage = EnvironmentPage<SwarmNodesPaginatedResponse>;

	function canUpdateNode(node: NodeRow): boolean {
		return hasPermission('swarm-nodes:update', node.environmentId);
	}

	let isLoading = $state(false);
	let isAgentDialogOpen = $state(false);
	let selectedNodeRef = $state.raw<NodeRow | null>(null);
	const selectedNode = $derived.by(() => {
		const current = selectedNodeRef;
		if (!current) return null;
		return nodes.data.find((node) => node.id === current.id && node.environmentId === current.environmentId) ?? current;
	});
	let agentDeploymentError = $state('');
	let agentDeployment = $state.raw<SwarmNodeAgentDeployment | null>(null);
	let isAgentDeploymentLoading = $state(false);
	let isAddLabelDialogOpen = $state(false);
	let nodeToLabel = $state.raw<NodeRow | null>(null);

	function statusVariant(state: string): 'green' | 'red' | 'amber' | 'gray' {
		if (state === 'ready') return 'green';
		if (state === 'down') return 'red';
		if (state === 'unknown') return 'amber';
		return 'gray';
	}

	function availabilityVariant(state: string): 'green' | 'amber' | 'red' | 'gray' {
		if (state === 'active') return 'green';
		if (state === 'pause') return 'amber';
		if (state === 'drain') return 'red';
		return 'gray';
	}

	function refreshNodes() {
		return queryClient.invalidateQueries({ queryKey: queryKeys.swarm.listPrefix(scope, 'nodes') });
	}

	async function loadAgentDeployment(node: NodeRow) {
		if (isAgentDeploymentLoading) return;

		isAgentDeploymentLoading = true;
		agentDeploymentError = '';
		try {
			const result = await tryCatch(swarmService.createNodeAgentDeployment(node.id, node.environmentId));
			agentDeployment = result.data ?? null;
			agentDeploymentError = result.error ? extractApiErrorMessage(result.error) : '';
			await refreshNodes();
		} finally {
			isAgentDeploymentLoading = false;
		}
	}

	function openAgentDialog(node: NodeRow) {
		selectedNodeRef = node;
		agentDeployment = null;
		agentDeploymentError = '';
		isAgentDialogOpen = true;
	}

	function provisionNodeEnvironment() {
		if (!selectedNode) return;
		void loadAgentDeployment(selectedNode);
	}

	async function attachEnvironment(environmentId: string) {
		const node = selectedNode;
		if (!node) return;
		const replaceDeployment = node.agent.bindingKind === 'dedicated';
		const bindAgentAndRefresh = async () => {
			await swarmService.bindNodeAgent(node.id, { environmentId, rebind: true, replaceDeployment }, node.environmentId);
			toast.success(m.swarm_node_agent_attach_success());
			await refreshNodes();
		};
		const attach = async () => {
			isAgentDeploymentLoading = true;
			try {
				const attached = await tryCatch(bindAgentAndRefresh());
				if (attached.error !== null) {
					agentDeploymentError = extractApiErrorMessage(attached.error);
				}
			} finally {
				isAgentDeploymentLoading = false;
			}
		};

		if (!replaceDeployment) {
			await attach();
			return;
		}
		openConfirmDialog({
			title: m.swarm_node_agent_replace_title(),
			message: m.swarm_node_agent_replace_description(),
			confirm: { label: m.swarm_node_agent_replace_action(), destructive: true, button: 'confirm', action: attach }
		});
	}

	function detachEnvironment() {
		const node = selectedNode;
		if (!node) return;
		openConfirmDialog({
			title: m.swarm_node_agent_detach_title(),
			message: m.swarm_node_agent_detach_description(),
			confirm: {
				label: m.swarm_node_agent_detach_action(),
				destructive: true,
				button: 'confirm',
				action: async () =>
					handleApiResultWithCallbacks({
						result: await tryCatch(swarmService.detachNodeAgent(node.id, node.environmentId)),
						message: m.detach_agent_failed(),
						onSuccess: async () => {
							await refreshNodes();
						}
					})
			}
		});
	}

	function removeDedicatedDeployment() {
		const node = selectedNode;
		if (!node) return;
		openConfirmDialog({
			title: m.swarm_node_agent_remove_deployment_title(),
			message: m.swarm_node_agent_remove_deployment_description(),
			confirm: {
				label: m.common_remove(),
				destructive: true,
				action: async () =>
					handleApiResultWithCallbacks({
						result: await tryCatch(swarmService.removeNodeAgentDeployment(node.id, node.environmentId)),
						message: m.remove_registration_failed(),
						onSuccess: async () => {
							agentDeployment = null;
							await refreshNodes();
						}
					})
			}
		});
	}

	function generateEnrollmentToken() {
		const node = selectedNode;
		if (!node) return;

		openConfirmDialog({
			title: m.generate_enrollment_token(),
			message: m.generate_enrollment_token_dialog_message(),
			confirm: {
				label: m.generate_enrollment_token(),
				destructive: true,
				button: 'confirm',
				action: () => loadAgentDeployment(node)
			}
		});
	}

	function inspectNodeTasks(node: NodeRow) {
		goto(
			resolve(
				`/(app)/swarm/tasks?nodeId=${encodeURIComponent(node.id)}&search=${encodeURIComponent(node.hostname)}&env=${encodeURIComponent(node.environmentId)}`
			)
		);
	}

	async function mutateNode(action: () => Promise<void>, successMessage: string, failureMessage: string) {
		isLoading = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(action()),
			message: failureMessage,
			setLoadingState: (v) => (isLoading = v),
			onSuccess: async () => {
				toast.success(successMessage);
				await refreshNodes();
			}
		});
	}

	function drainNode(node: NodeRow) {
		openConfirmDialog({
			title: m.drain(),
			message: m.drain_node_confirm({ name: node.hostname }),
			confirm: { label: m.drain(), destructive: true, button: 'confirm', action: () => setAvailability(node, 'drain') }
		});
	}

	async function setAvailability(node: NodeRow, availability: 'active' | 'pause' | 'drain') {
		await mutateNode(
			() => swarmService.updateNode(node.id, { availability }, node.environmentId),
			m.common_update_success({ resource: m.swarm_node() }),
			m.swarm_node_update_failed({ name: node.hostname })
		);
	}

	async function promoteNode(node: NodeRow) {
		await mutateNode(
			() => swarmService.promoteNode(node.id, node.environmentId),
			m.swarm_node_promote_success({ name: node.hostname }),
			m.swarm_node_promote_failed({ name: node.hostname })
		);
	}

	function demoteNode(node: NodeRow) {
		openConfirmDialog({
			title: m.swarm_node_demote(),
			message: m.demote_node_confirm({ name: node.hostname }),
			confirm: {
				label: m.swarm_node_demote(),
				destructive: true,
				button: 'confirm',
				action: () =>
					mutateNode(
						() => swarmService.demoteNode(node.id, node.environmentId),
						m.swarm_node_demote_success({ name: node.hostname }),
						m.swarm_node_demote_failed({ name: node.hostname })
					)
			}
		});
	}

	function removeNode(node: NodeRow) {
		openConfirmDialog({
			title: m.common_delete_title({ resource: m.swarm_node() }),
			message: m.common_delete_confirm({ resource: `${m.swarm_node()} "${node.hostname}"` }),
			checkboxes: [{ id: 'force', label: m.images_remove_force_label(), initialState: false }],
			confirm: {
				label: m.common_delete(),
				destructive: true,
				action: async (checkboxStates) => {
					await mutateNode(
						() => swarmService.removeNode(node.id, !!checkboxStates['force'], node.environmentId),
						m.swarm_node_remove_success({ name: node.hostname }),
						m.swarm_node_remove_failed({ name: node.hostname })
					);
				}
			}
		});
	}

	function openAddLabelDialog(node: NodeRow) {
		nodeToLabel = node;
		isAddLabelDialogOpen = true;
	}

	function updateLabels(node: NodeRow, labels: Record<string, string>) {
		return mutateNode(
			() => swarmService.updateNode(node.id, { labels }, node.environmentId),
			m.common_update_success({ resource: m.swarm_node() }),
			m.swarm_node_update_failed({ name: node.hostname })
		);
	}

	async function addLabel(key: string, value: string) {
		const node = nodeToLabel;
		if (!node) return;
		await updateLabels(node, { ...node.labels, [key]: value });
	}

	function removeLabel(node: NodeRow, key: string) {
		openConfirmDialog({
			title: m.common_remove_title({ resource: `label "${key}"` }),
			message: m.common_remove_confirm({ resource: `label "${key}"` }),
			confirm: {
				label: m.common_remove(),
				destructive: true,
				action: async () => {
					const labels = { ...node.labels };
					delete labels[key];
					await updateLabels(node, labels);
				}
			}
		});
	}

	const columns = $derived([
		{ accessorKey: 'id', title: m.common_id(), hidden: true },
		...environmentColumns<NodeRow>(),
		{ accessorKey: 'hostname', title: m.hostname(), sortable: true },
		{ accessorKey: 'role', title: m.common_role(), sortable: true, cell: RoleCell },
		{ accessorKey: 'status', title: m.common_status(), sortable: true, cell: StatusCell },
		{ accessorKey: 'availability', title: m.swarm_availability(), sortable: true, cell: AvailabilityCell },
		{ accessorKey: 'labels', title: m.common_labels(), cell: LabelsCell },
		{
			id: 'agent',
			title: m.agent(),
			accessorFn: (node) => node.agent?.state ?? 'none',
			cell: AgentCell
		},
		{ accessorKey: 'engineVersion', title: m.swarm_engine_version(), sortable: true }
	] satisfies ColumnSpec<NodeRow>[]);

	const mobileFields = [
		{ id: 'role', label: m.common_role(), defaultVisible: true },
		{ id: 'status', label: m.common_status(), defaultVisible: true },
		{ id: 'availability', label: m.swarm_availability(), defaultVisible: true },
		{ id: 'labels', label: m.common_labels(), defaultVisible: true },
		{ id: 'agent', label: m.agent(), defaultVisible: true },
		{ id: 'engineVersion', label: m.swarm_engine_version(), defaultVisible: false }
	];

	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});
</script>

{#snippet RoleCell({ value }: { value: unknown })}
	<span class="text-sm">{capitalizeFirstLetter(String(value ?? ''))}</span>
{/snippet}

{#snippet StatusCell({ value }: { value: unknown })}
	<Badge variant={statusVariant(String(value ?? ''))} minWidth="20">
		{capitalizeFirstLetter(String(value ?? m.common_unknown()))}
	</Badge>
{/snippet}

{#snippet AvailabilityCell({ value }: { value: unknown })}
	<Badge variant={availabilityVariant(String(value ?? ''))} minWidth="20">
		{capitalizeFirstLetter(String(value ?? m.common_unknown()))}
	</Badge>
{/snippet}

{#snippet AgentCell({ value }: { value: unknown })}
	<Badge variant={getSwarmNodeAgentVariant(String(value ?? 'none') as SwarmNode['agent']['state'])} minWidth="20">
		{getSwarmNodeAgentLabel(String(value ?? 'none') as SwarmNode['agent']['state'])}
	</Badge>
{/snippet}

{#snippet LabelsCell({ item }: { item: NodeRow })}
	<div class="flex flex-wrap items-center gap-1.5">
		{#each Object.entries(item.systemLabels ?? {}) as [key, value] (key)}
			<div class="group relative overflow-hidden rounded-lg">
				<Badge variant="gray" class="max-w-50">
					<span class="block min-w-0 truncate">{`${key}${value ? `=${value}` : ''}`}</span>
				</Badge>
			</div>
		{/each}
		{#each Object.entries(item.labels ?? {}) as [key, value] (key)}
			<div class="group relative overflow-hidden rounded-lg">
				<Badge variant="blue" class="max-w-50">
					<span class="block min-w-0 truncate">{`${key}${value ? `=${value}` : ''}`}</span>
				</Badge>
				{#if canUpdateNode(item)}
					<button
						type="button"
						class="absolute inset-0 flex cursor-pointer items-center justify-end rounded-lg bg-info/10 pr-1 opacity-0 transition-opacity group-hover:opacity-100"
						onclick={() => removeLabel(item, key)}
						title={m.common_remove()}
					>
						<div
							class="scale-90 rounded-full bg-destructive p-0.5 shadow-lg transition-transform group-hover:scale-100"
						>
							<CloseIcon class="size-3 text-white" />
						</div>
					</button>
				{/if}
			</div>
		{/each}
		{#if canUpdateNode(item)}
			<button
				type="button"
				class="inline-flex items-center gap-1 rounded-xl border border-dashed border-border px-2 py-0.5 text-2xs font-medium transition-colors hover:border-primary hover:text-primary"
				onclick={() => openAddLabelDialog(item)}
			>
				<AddIcon class="size-3" />
				{m.common_add_button({ resource: 'Label' })}
			</button>
		{/if}
	</div>
{/snippet}

{#snippet NodeMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: NodeRow;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={() => ({
			component: UsersIcon,
			variant: item.role === 'manager' ? 'purple' : 'blue'
		})}
		title={(item: NodeRow) => item.hostname}
		subtitle={(item: NodeRow) =>
			(mobileFieldVisibility['engineVersion'] ?? false) ? (item.engineVersion ?? '') : null
		}
		badges={[
			(item: NodeRow) =>
				(mobileFieldVisibility['status'] ?? true)
					? { variant: statusVariant(item.status), text: capitalizeFirstLetter(item.status) }
					: null,
			(item: NodeRow) =>
				(mobileFieldVisibility['agent'] ?? true)
					? {
							variant: getSwarmNodeAgentVariant(item.agent?.state),
							text: getSwarmNodeAgentLabel(item.agent?.state)
						}
					: null
		]}
		fields={[
			{
				label: m.common_role(),
				getValue: (item: NodeRow) => capitalizeFirstLetter(item.role),
				icon: EnvironmentsIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['role'] ?? true
			},
			{
				label: m.swarm_availability(),
				getValue: (item: NodeRow) => capitalizeFirstLetter(item.availability),
				icon: EnvironmentsIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['availability'] ?? true
			},
			{
				label: m.common_labels(),
				getValue: (item: NodeRow) =>
					`${Object.keys(item.labels ?? {}).length + Object.keys(item.systemLabels ?? {}).length} labels`,
				icon: TagIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['labels'] ?? true
			},
			{
				label: m.agent(),
				getValue: (item: NodeRow) => getSwarmNodeAgentLabel(item.agent?.state),
				icon: AgentConnectionIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['agent'] ?? true
			}
		]}
		rowActions={RowActions}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: NodeRow })}
	<RowActionsMenu name={item.hostname} triggerClass="relative size-8 p-0" iconClass="">
		{#if hasPermission('swarm-nodes:read', item.environmentId)}
			<DropdownMenu.Item onclick={() => inspectNodeTasks(item)}>
				<InspectIcon class="size-4" />
				{m.common_inspect()}
			</DropdownMenu.Item>
		{/if}
		{#if canUpdateNode(item)}
			<DropdownMenu.Item onclick={() => openAgentDialog(item)}>
				<AgentConnectionIcon class="size-4" />
				{getSwarmNodeAgentActionLabel(item.agent?.state)}
			</DropdownMenu.Item>
		{/if}
		{#if hasAnyPermission(['swarm-nodes:promote', 'swarm-nodes:demote', 'swarm-nodes:update'], item.environmentId)}
			<DropdownMenu.Separator />
		{/if}
		{#if hasPermission('swarm-nodes:promote', item.environmentId)}
			<DropdownMenu.Item onclick={() => promoteNode(item)} disabled={isLoading || item.role === 'manager'}>
				{m.swarm_node_promote()}
			</DropdownMenu.Item>
		{/if}
		{#if hasPermission('swarm-nodes:demote', item.environmentId)}
			<DropdownMenu.Item onclick={() => demoteNode(item)} disabled={isLoading || item.role !== 'manager'}>
				{m.swarm_node_demote()}
			</DropdownMenu.Item>
		{/if}
		{#if canUpdateNode(item)}
			<DropdownMenu.Item onclick={() => drainNode(item)} disabled={isLoading || item.availability === 'drain'}>
				{m.drain()}
			</DropdownMenu.Item>
			<DropdownMenu.Item
				onclick={() => setAvailability(item, 'active')}
				disabled={isLoading || item.availability === 'active'}
			>
				{m.swarm_node_activate()}
			</DropdownMenu.Item>
		{/if}
		{#if hasPermission('swarm-nodes:delete', item.environmentId)}
			<DropdownMenu.Separator />
			<DropdownMenu.Item variant="destructive" onclick={() => removeNode(item)} disabled={isLoading}>
				<TrashIcon class="size-4" />
				{m.common_delete()}
			</DropdownMenu.Item>
		{/if}
	</RowActionsMenu>
{/snippet}

<ArcaneTable
	persistKey="arcane-swarm-nodes-table"
	items={nodes}
	bind:requestOptions
	bind:mobileFieldVisibility
	selectionDisabled={true}
	{onRetry}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={NodeMobileCardSnippet}
/>

<SwarmNodeAgentDialog
	bind:open={isAgentDialogOpen}
	node={selectedNode}
	deployment={agentDeployment}
	errorMessage={agentDeploymentError}
	isLoading={isAgentDeploymentLoading}
	onRefresh={refreshNodes}
	onGenerateEnrollmentToken={generateEnrollmentToken}
	onProvision={provisionNodeEnvironment}
	onAttach={attachEnvironment}
	onDetach={detachEnvironment}
	onRemoveDeployment={removeDedicatedDeployment}
/>

<SwarmNodeLabelDialog bind:open={isAddLabelDialogOpen} onAdd={addLabel} />
