<script lang="ts">
	import { resolve } from '$app/paths';
	import { createQuery } from '@tanstack/svelte-query';

	import { DetailSection } from '#lib/components/resource-detail/index.js';
	import ResourceName from '#lib/components/resource-name.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import { ArrowRightIcon, LayersIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { projectListForEnvironmentQuery } from '#lib/query/projects.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { swarmEnvironmentsQuery, swarmStackListQuery, swarmStatusQuery, swarmTaskListQuery } from '#lib/query/swarm.js';
	import { containerService } from '#lib/services/container-service.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import type { ContainerSummary } from '#lib/types/container.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission, userHasPermission } from '#lib/utils/auth.js';
	import { COMPOSE_PROJECT_LABEL, getManagedByLabel } from '#lib/utils/docker.js';
	import { environmentName } from '#lib/utils/environments.js';

	import {
		getContainerDisplayName,
		getContainerStatusLabel,
		getStateBadgeVariant
	} from '../../../containers/container-table.helpers';

	let { imageId, environmentId }: { imageId: string; environmentId: string } = $props();

	const swarmTaskLabel = 'com.docker.swarm.task.id';
	const containersQuery = createQuery(() => {
		const id = environmentId;
		return {
			queryKey: queryKeys.containers.inventory(id),
			queryFn: ({ signal }) =>
				containerService.getContainersForEnvironment(
					id,
					{ pagination: { page: 1, limit: -1 }, sort: { column: 'name', direction: 'asc' }, includeHidden: true },
					{ signal }
				)
		};
	});

	const stacks = $derived.by(() => {
		const groups = new Map<string, { name: string; kind: 'compose' | 'swarm'; containers: ContainerSummary[] }>();
		for (const container of containersQuery.data?.data ?? []) {
			if (container.imageId !== imageId) continue;
			const name = getManagedByLabel(container.labels);
			if (!name) continue;

			const kind = container.labels?.[COMPOSE_PROJECT_LABEL] ? 'compose' : 'swarm';
			const key = `${kind}:${name}`;
			const group = groups.get(key);
			if (group) {
				group.containers.push(container);
			} else {
				groups.set(key, { name, kind, containers: [container] });
			}
		}
		return [...groups.entries()].sort(([, a], [, b]) => a.name.localeCompare(b.name));
	});

	const canListProjects = $derived(hasPermission('projects:list', environmentId));
	const canResolveProjects = $derived(canListProjects && hasPermission('projects:read', environmentId));
	const hasProjectContainerReadGrant = $derived(
		userStore.current?.resourcePermissionsByEnv?.[environmentId]?.some(
			(grant) => grant.type === 'project' && grant.permissions.includes('containers:read')
		) ?? false
	);
	const projectsQuery = createQuery(() => ({
		...projectListForEnvironmentQuery(environmentId, { pagination: { page: 1, limit: -1 }, filters: { archived: 'all' } }),
		enabled:
			canListProjects &&
			(canResolveProjects || hasProjectContainerReadGrant) &&
			stacks.some(([, stack]) => stack.kind === 'compose')
	}));
	const readableContainerProjects = $derived.by(() => {
		const names = new Set<string>();
		if (!canListProjects || !hasProjectContainerReadGrant || !projectsQuery.isSuccess) return names;
		for (const { id, composeName, dirName, name } of projectsQuery.data.data) {
			if (!userHasPermission(userStore.current, 'containers:read', environmentId, { type: 'project', id })) continue;
			// Match AllowedComposeProjects on the server, independently of the project link's runtime match.
			const directory = dirName?.trim().toLowerCase() ?? '';
			const normalizedDirectory = directory.replace(/[^a-z0-9_-]/g, '').replace(/^[_-]+/, '');
			const canonicalName = (composeName?.trim() || normalizedDirectory || directory || name.trim()).toLowerCase();
			if (canonicalName) names.add(canonicalName);
		}
		return names;
	});
	const projectIdsByName = $derived.by(() => {
		const idsByName = new Map<string, string | null>();
		for (const { composeName, name, id } of projectsQuery.data?.data ?? []) {
			const projectName = composeName || name;
			const previousId = idsByName.get(projectName);
			idsByName.set(projectName, previousId === undefined || previousId === id ? id : null);
		}
		return idsByName;
	});
	const projectIdsByContainer = $derived.by(() => {
		const projects = new Map<string, Set<string>>();
		for (const project of projectsQuery.data?.data ?? []) {
			for (const { containerId } of project.runtimeServices ?? []) {
				if (!containerId) continue;
				const ids = projects.get(containerId) ?? new Set<string>();
				ids.add(project.id);
				projects.set(containerId, ids);
			}
		}
		return projects;
	});
	const canResolveSwarm = $derived(
		hasPermission('swarm:read', environmentId) &&
			hasPermission('swarm-stacks:list', environmentId) &&
			hasPermission('swarm-stacks:read', environmentId)
	);
	const swarmEnvironment = $derived({ id: environmentId, name: environmentName(environmentId) });
	const swarmQuery = createQuery(() => ({
		...swarmStatusQuery([swarmEnvironment]),
		enabled: canResolveSwarm && stacks.some(([, stack]) => stack.kind === 'swarm')
	}));
	const localSwarmManager = $derived(
		swarmQuery.isEnabled &&
			swarmQuery.isSuccess &&
			swarmQuery.data.byEnvironment.some(({ environment, data }) => environment.id === environmentId && data.clusterId)
	);
	const swarmTaskIds = $derived(
		new Set(
			stacks
				.filter(([, stack]) => stack.kind === 'swarm')
				.flatMap(([, stack]) => stack.containers.map((container) => container.labels?.[swarmTaskLabel]))
				.filter((id): id is string => !!id)
		)
	);
	const swarmManagersQuery = createQuery(() => ({
		...swarmEnvironmentsQuery('swarm-stacks:list'),
		enabled: swarmTaskIds.size > 0 && (!swarmQuery.isEnabled || !swarmQuery.isPending) && !localSwarmManager
	}));
	const swarmManagers = $derived(
		swarmManagersQuery.data?.managers.filter((env) => hasPermission('swarm-stacks:read', env.id)) ?? []
	);
	const swarmTasksQuery = createQuery(() => ({
		...swarmTaskListQuery(
			{
				environments: swarmManagers,
				managers: swarmManagers,
				failedEnvironments: [],
				scope: swarmManagers.map(({ id }) => id).join(',')
			},
			'',
			{ pagination: { page: 1, limit: -1 } }
		),
		enabled: swarmManagersQuery.isEnabled && swarmManagersQuery.isSuccess && swarmManagers.length > 0
	}));
	const matchingTaskIdsByManager = $derived.by(() => {
		const matches = new Map<string, Set<string>>();
		if (!swarmTasksQuery.isEnabled || !swarmTasksQuery.isSuccess) return matches;
		for (const { id, environmentId: managerId } of swarmTasksQuery.data.data) {
			if (!swarmTaskIds.has(id)) continue;
			const taskIds = matches.get(managerId) ?? new Set<string>();
			taskIds.add(id);
			matches.set(managerId, taskIds);
		}
		return matches;
	});
	const stackEnvironment = $derived(
		localSwarmManager ? swarmEnvironment : swarmManagers.find(({ id }) => matchingTaskIdsByManager.has(id))
	);
	const swarmStacksQuery = createQuery(() => ({
		...swarmStackListQuery(
			{
				environments: stackEnvironment ? [stackEnvironment] : [],
				managers: stackEnvironment ? [stackEnvironment] : [],
				failedEnvironments: [],
				scope: stackEnvironment?.id ?? ''
			},
			{ pagination: { page: 1, limit: -1 } }
		),
		enabled: !!stackEnvironment
	}));
	const swarmStackNames = $derived(new Set(swarmStacksQuery.isSuccess ? swarmStacksQuery.data.data.map(({ name }) => name) : []));
	const environmentParam = $derived(encodeURIComponent(environmentId));

	function canReadContainer(container: ContainerSummary): boolean {
		const name = container.names?.[0]?.trim();
		const composeName = container.labels?.[COMPOSE_PROJECT_LABEL]?.trim().toLowerCase();
		return (
			userHasPermission(userStore.current, 'containers:read', environmentId, { type: 'container', id: container.id }) ||
			(!!name && userHasPermission(userStore.current, 'containers:read', environmentId, { type: 'container', id: name })) ||
			(!!composeName && readableContainerProjects.has(composeName))
		);
	}

	function composeProjectId(stack: (typeof stacks)[number][1]): string | null | undefined {
		if (!canResolveProjects) return;
		const runtimeProjectIds = new Set(stack.containers.flatMap(({ id }) => [...(projectIdsByContainer.get(id) ?? [])]));
		if (runtimeProjectIds.size > 1) return null;
		return runtimeProjectIds.values().next().value ?? projectIdsByName.get(stack.name);
	}

	function stackHref(stack: (typeof stacks)[number][1], projectId: string | null | undefined) {
		if (stack.kind === 'swarm') {
			if (!stackEnvironment || !swarmStackNames.has(stack.name)) return;
			const matchingTaskIds = matchingTaskIdsByManager.get(stackEnvironment.id);
			if (
				!localSwarmManager &&
				!stack.containers.some((container) => matchingTaskIds?.has(container.labels?.[swarmTaskLabel] ?? ''))
			)
				return;
			return resolve(`/(app)/swarm/stacks/[name]?env=${encodeURIComponent(stackEnvironment.id)}`, {
				name: encodeURIComponent(stack.name)
			});
		}
		if (!projectId || !userHasPermission(userStore.current, 'projects:read', environmentId, { type: 'project', id: projectId }))
			return;
		return resolve(`/(app)/projects/[projectId]?env=${environmentParam}`, { projectId });
	}
</script>

<section aria-label={m.affected_projects_and_swarm_stacks()}>
	<DetailSection title={m.affected_projects_and_swarm_stacks()} icon={LayersIcon}>
		{#if containersQuery.isPending}
			<p class="flex items-center gap-2 text-sm text-muted-foreground">
				<Spinner class="size-4" />
				{m.common_loading()}
			</p>
		{:else if containersQuery.isError}
			<p class="text-sm text-destructive">{extractApiErrorMessage(containersQuery.error)}</p>
		{:else if stacks.length === 0}
			<p class="text-sm text-muted-foreground">{m.no_projects_or_swarm_stacks_use_this_image()}</p>
		{:else}
			<div class="space-y-4">
				{#each stacks as [key, stack] (key)}
					{@const kindLabel = stack.kind === 'compose' ? m.compose() : m.swarm()}
					{@const projectId = stack.kind === 'compose' ? composeProjectId(stack) : undefined}
					{@const href = stackHref(stack, projectId)}
					<div role="group" aria-label={`${stack.name} (${kindLabel})`} class="rounded-lg border">
						<div class="flex flex-wrap items-center gap-x-3 gap-y-2 border-b bg-muted/40 px-6 py-3">
							<h4 class="min-w-0 font-semibold break-all">
								{#if href}
									<a {href} class="inline-flex items-center gap-1.5 text-primary-text hover:underline">
										{stack.name}
										<ArrowRightIcon class="size-4 shrink-0" aria-hidden="true" />
									</a>
								{:else}
									{stack.name}
								{/if}
							</h4>
							<Badge variant="secondary" size="sm">{kindLabel}</Badge>
							{#if stack.kind === 'compose' && canResolveProjects && projectsQuery.isSuccess && projectId === undefined}
								<span class="text-xs text-muted-foreground">{m.not_registered_in_arcane()}</span>
							{/if}
						</div>
						<Table.Root>
							<Table.Header>
								<Table.Row>
									<Table.Head scope="col">{m.container()}</Table.Head>
									<Table.Head scope="col" class="w-px text-right">{m.common_status()}</Table.Head>
								</Table.Row>
							</Table.Header>
							<Table.Body>
								{#each stack.containers as container (container.id)}
									<Table.Row>
										<Table.Cell class="break-all whitespace-normal">
											{@const name = getContainerDisplayName(container)}
											{#if canReadContainer(container)}
												<ResourceName
													{name}
													href={resolve(`/(app)/containers/[containerId]?env=${environmentParam}`, { containerId: container.id })}
												/>
											{:else}
												{name}
											{/if}
										</Table.Cell>
										<Table.Cell class="text-right">
											<Badge variant={getStateBadgeVariant(container.state)} size="sm">
												{getContainerStatusLabel(container.state)}
											</Badge>
										</Table.Cell>
									</Table.Row>
								{/each}
							</Table.Body>
						</Table.Root>
					</div>
				{/each}
			</div>
		{/if}
	</DetailSection>
</section>
