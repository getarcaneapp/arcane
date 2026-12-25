<script lang="ts">
	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import type { ColumnSpec, MobileFieldVisibility } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import { EmptyState } from '#lib/components/states/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { JobsIcon, ConnectionIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { SwarmTaskSummary } from '#lib/types/swarm.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import type { SwarmTasksPaginatedResponse } from '#lib/types/ui/swarm.js';
	import type { EnvironmentPage, EnvironmentRow } from '#lib/utils/environments.js';
	import { capitalizeFirstLetter } from '#lib/utils/formatting.js';
	import { getSwarmTaskIconVariant, getSwarmTaskStateVariant } from '#lib/utils/swarm-tasks.js';

	let {
		tasks,
		requestOptions = $bindable(),
		onRetry,
		persistKey = 'arcane-swarm-tasks-table',
		showEnvironment = true
	}: {
		tasks: TaskPage;
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
		persistKey?: string;
		showEnvironment?: boolean;
	} = $props();

	type TaskRow = EnvironmentRow<SwarmTaskSummary>;
	type TaskPage = EnvironmentPage<SwarmTasksPaginatedResponse>;

	const columns = $derived([
		{ accessorKey: 'id', title: m.common_id(), hidden: true },
		...(showEnvironment ? environmentColumns<TaskRow>() : []),
		{ accessorKey: 'name', title: m.common_name(), sortable: true },
		{ accessorKey: 'serviceName', title: m.swarm_service(), sortable: true },
		{ accessorKey: 'nodeName', title: m.swarm_node(), sortable: true },
		{ accessorKey: 'currentState', title: m.swarm_current_state(), sortable: true, cell: StateCell },
		{ accessorKey: 'desiredState', title: m.swarm_desired_state(), sortable: true, cell: DesiredStateCell }
	] satisfies ColumnSpec<TaskRow>[]);

	const mobileFields = [
		{ id: 'serviceName', label: m.swarm_service(), defaultVisible: true },
		{ id: 'nodeName', label: m.swarm_node(), defaultVisible: true },
		{ id: 'currentState', label: m.swarm_current_state(), defaultVisible: true },
		{ id: 'desiredState', label: m.swarm_desired_state(), defaultVisible: false }
	];

	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});
</script>

{#snippet StateCell({ value }: { value: unknown })}
	<Badge variant={getSwarmTaskStateVariant(String(value ?? ''))} minWidth="20">
		{capitalizeFirstLetter(String(value ?? m.common_unknown()))}
	</Badge>
{/snippet}

{#snippet DesiredStateCell({ value }: { value: unknown })}
	<Badge variant={getSwarmTaskStateVariant(String(value ?? ''))} minWidth="20">
		{capitalizeFirstLetter(String(value ?? m.common_unknown()))}
	</Badge>
{/snippet}

{#snippet TaskMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: TaskRow;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={() => ({
			component: JobsIcon,
			variant: getSwarmTaskIconVariant(item.currentState)
		})}
		title={(item: TaskRow) => item.name}
		subtitle={(item: TaskRow) => ((mobileFieldVisibility['serviceName'] ?? true) ? item.serviceName : null)}
		badges={[
			(item: TaskRow) =>
				(mobileFieldVisibility['currentState'] ?? true)
					? { variant: getSwarmTaskStateVariant(item.currentState), text: capitalizeFirstLetter(item.currentState) }
					: null
		]}
		fields={[
			{
				label: m.swarm_node(),
				getValue: (item: TaskRow) => item.nodeName,
				icon: ConnectionIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['nodeName'] ?? true
			},
			{
				label: m.swarm_desired_state(),
				getValue: (item: TaskRow) => capitalizeFirstLetter(item.desiredState),
				icon: ConnectionIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['desiredState'] ?? false
			}
		]}
	/>
{/snippet}

<ArcaneTable
	{persistKey}
	items={tasks}
	bind:requestOptions
	bind:mobileFieldVisibility
	selectionDisabled={true}
	{onRetry}
	{columns}
	{mobileFields}
	mobileCard={TaskMobileCardSnippet}
>
	{#snippet emptyState()}
		<EmptyState icon={JobsIcon} title={m.no_tasks_yet()} description={m.tasks_appear_when_services_run()} />
	{/snippet}
</ArcaneTable>
