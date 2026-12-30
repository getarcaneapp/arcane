<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Badge } from '@getarcaneapp/ui/badge';
	import * as Card from '@getarcaneapp/ui/card';
	import { Spinner } from '@getarcaneapp/ui/spinner';
	import { createQuery } from '@tanstack/svelte-query';

	import { EmptyState } from '#lib/components/states/index.js';
	import { JobsIcon, ConnectionIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { swarmServiceTasksQuery } from '#lib/query/swarm.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { capitalizeFirstLetter } from '#lib/utils/formatting.js';
	import { getSwarmTaskStateVariant, sortSwarmTasks } from '#lib/utils/swarm-tasks.js';

	let {
		environmentId,
		serviceName,
		serviceId
	}: {
		environmentId: string;
		serviceName: string;
		serviceId: string;
	} = $props();

	const tasksQuery = createQuery(() => {
		const requestedEnvironmentId = environmentId;
		const requestedServiceId = serviceId;
		return {
			...swarmServiceTasksQuery(requestedEnvironmentId, requestedServiceId),
			enabled: !!serviceName && !!requestedServiceId && hasPermission('swarm-services:read', requestedEnvironmentId)
		};
	});
	const tasks = $derived(sortSwarmTasks(tasksQuery.data?.data ?? []));
	const isLoading = $derived(tasksQuery.isFetching);
	const hasLoaded = $derived(tasksQuery.isFetched);
</script>

<Card.Root>
	<Card.Header icon={JobsIcon}>
		<div class="flex flex-1 flex-wrap items-center justify-between gap-3">
			<div class="flex flex-col gap-1.5">
				<Card.Title>
					<h2>{m.tasks()}</h2>
				</Card.Title>
				<Card.Description>
					{tasks.length === 1
						? m.swarm_service_tasks_count_one()
						: m.swarm_service_tasks_count({ count: tasks.length })}
				</Card.Description>
			</div>
			<ArcaneButton action="refresh" onclick={() => tasksQuery.refetch()} disabled={isLoading} />
		</div>
	</Card.Header>
	<Card.Content>
		{#if isLoading && !hasLoaded}
			<div
				class="flex items-center justify-center gap-2 py-12 text-sm text-muted-foreground"
				role="status"
				aria-live="polite"
			>
				<Spinner tone="muted" />
				<span>{m.swarm_service_tasks_loading()}</span>
			</div>
		{:else if tasks.length === 0}
			<EmptyState icon={JobsIcon} title={m.swarm_service_tasks_empty()} />
		{:else}
			<div class="grid grid-cols-1 gap-x-8 lg:grid-cols-2 xl:grid-cols-3">
				{#each tasks as task (task.id)}
					<div class="border-b border-border/50 py-3">
						<div class="mb-2 flex items-center justify-between">
							<div class="min-w-0 flex-1">
								<div class="truncate text-sm font-semibold text-foreground" title={task.name}>
									{task.name}
								</div>
								<div class="font-mono text-xs text-muted-foreground">{task.id.slice(0, 12)}</div>
							</div>
							<Badge variant={getSwarmTaskStateVariant(task.currentState)} minWidth="20">
								{capitalizeFirstLetter(task.currentState)}
							</Badge>
						</div>
						<div class="grid grid-cols-2 gap-2">
							<div>
								<div class="mb-1 text-xs font-semibold text-muted-foreground">
									{m.swarm_node()}
								</div>
								<div class="flex items-center gap-1">
									<ConnectionIcon class="size-3 text-muted-foreground" />
									<span class="truncate text-sm text-foreground">{task.nodeName || '—'}</span>
								</div>
							</div>
							<div>
								<div class="mb-1 text-xs font-semibold text-muted-foreground">
									{m.swarm_desired_state()}
								</div>
								<Badge variant={getSwarmTaskStateVariant(task.desiredState)} size="sm" minWidth="20">
									{capitalizeFirstLetter(task.desiredState)}
								</Badge>
							</div>
							{#if task.error}
								<div class="col-span-2">
									<div class="mb-1 text-xs font-semibold text-muted-foreground">{m.common_error()}</div>
									<div class="text-sm break-all text-destructive">{task.error}</div>
								</div>
							{/if}
						</div>
					</div>
				{/each}
			</div>
		{/if}
	</Card.Content>
</Card.Root>
