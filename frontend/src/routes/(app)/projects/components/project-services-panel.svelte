<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { mode } from 'mode-watcher';
	import { toast } from 'svelte-sonner';

	import ActionMenuItem from '#lib/components/arcane-table/cells/action-menu-item.svelte';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import { PortBadge } from '#lib/components/badges/index.js';
	import IconImage from '#lib/components/icon-image.svelte';
	import ImageUpdateItem from '#lib/components/image-update-item.svelte';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import {
		PlayIcon,
		StopIcon,
		RefreshIcon,
		TrashIcon,
		InspectIcon,
		LayersIcon,
		ContainersIcon,
		HealthIcon
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { projectService } from '#lib/services/project-service.js';
	import type { ImageUpdateResponse } from '#lib/types/imageupdate.js';
	import type { ProjectPreStartHook, ProjectRuntimeService } from '#lib/types/project.js';
	import { cn } from '#lib/utils.js';
	import { activityToastOptions, extractActivityId } from '#lib/utils/activity-toast.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { confirmAndRemoveContainer, runContainerLifecycleAction } from '#lib/utils/container-actions.js';
	import { getThemedIconUrl, parseImageRef } from '#lib/utils/docker.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	interface Props {
		services?: ProjectRuntimeService[];
		projectId?: string;
		environmentId: string;
		updateInfoByRef?: Record<string, ImageUpdateResponse>;
		onRefresh?: () => Promise<void>;
	}

	let { services = [], projectId, environmentId, updateInfoByRef = {}, onRefresh }: Props = $props();

	function serviceImageRef(service: ProjectRuntimeService): string {
		return service.serviceConfig?.image || service.image || '';
	}

	function preStartHookSummary(hook: ProjectPreStartHook, service: ProjectRuntimeService): string {
		const command = Array.isArray(hook.command) ? hook.command.join(' ') : (hook.command ?? '');
		return [hook.image || serviceImageRef(service), command].filter(Boolean).join(' ');
	}

	const currentEnvId = $derived(environmentId);
	const canStartContainer = $derived(hasPermission('containers:start', currentEnvId));
	const canStopContainer = $derived(hasPermission('containers:stop', currentEnvId));
	const canRestartProject = $derived(hasPermission('projects:restart', currentEnvId));
	const canDeleteContainer = $derived(hasPermission('containers:delete', currentEnvId));

	type ServiceWithId = ProjectRuntimeService & { id: string };

	const servicesWithIds = $derived<ServiceWithId[]>(
		(services ?? []).map((service) => ({
			...service,
			id: service.containerId || service.name
		}))
	);

	type ActionStatus = 'starting' | 'stopping' | 'restarting' | 'pausing' | 'unpausing' | 'removing' | '';
	const actionStatus = $state<Record<string, ActionStatus>>({});
	const isAnyLoading = $derived(Object.values(actionStatus).some(Boolean));

	function statusDotClass(status: string | undefined): string {
		const normalized = (status ?? '').toLowerCase();
		if (normalized === 'running') return 'bg-success';
		if (normalized === 'exited') return 'bg-destructive';
		return 'bg-warning';
	}

	function healthClass(health: string | undefined): string {
		const normalized = (health ?? '').toLowerCase();
		if (normalized === 'healthy') return 'text-success';
		if (normalized === 'unhealthy') return 'text-destructive';
		return 'text-warning';
	}

	// Runtime ports arrive as "8081:80/tcp" (or "80/tcp" when unpublished).
	function parseRuntimePorts(ports: string[]) {
		return ports.map((port) => {
			const [numsPart, proto] = port.split('/');
			const nums = (numsPart ?? '').split(':');
			if (nums.length === 2) {
				return { publicPort: parseInt(nums[0] ?? ''), privatePort: parseInt(nums[1] ?? ''), type: proto || 'tcp' };
			}
			return { privatePort: parseInt(nums[0] ?? ''), type: proto || 'tcp' };
		});
	}

	const containerQuery = $derived.by(() => {
		if (!projectId) {
			return `env=${encodeURIComponent(environmentId)}`;
		}
		return `from=project&projectId=${projectId}&env=${encodeURIComponent(environmentId)}`;
	});

	async function performContainerAction(action: 'start' | 'stop' | 'restart', id: string) {
		await runContainerLifecycleAction({
			action,
			containerId: id,
			environmentId,
			setStatus: (status) => {
				actionStatus[id] = status;
			},
			onRefresh
		});
	}

	async function performServiceRestart(item: ServiceWithId) {
		if (!projectId || !item.name) {
			toast.error(m.containers_restart_failed());
			return;
		}

		const id = item.id;
		actionStatus[id] = 'restarting';

		const handled = await tryCatch(
			handleApiResultWithCallbacks({
				result: await tryCatch(projectService.restartProject(projectId, [item.name], environmentId)),
				message: m.containers_restart_failed(),
				setLoadingState: (value) => {
					actionStatus[id] = value ? 'restarting' : '';
				},
				async onSuccess(data) {
					toast.success(m.containers_restart_success(), activityToastOptions(extractActivityId(data)));
					await onRefresh?.();
				}
			})
		);
		if (handled.error !== null) {
			console.error('Service restart failed:', handled.error);
			toast.error(m.containers_action_error(), { description: extractApiErrorMessage(handled.error) });
			actionStatus[id] = '';
		}
	}

	function handleRemoveContainer(id: string, name: string) {
		confirmAndRemoveContainer({
			containerId: id,
			containerName: name,
			environmentId,
			setStatus: (status) => {
				actionStatus[id] = status;
			},
			onRefresh
		});
	}
</script>

<div class="flex h-full min-h-0 flex-col">
	<div class="flex h-10 shrink-0 items-center gap-2 px-2">
		<LayersIcon class="size-4 text-muted-foreground" />
		<span class="text-sm font-medium">{m.services()}</span>
	</div>
	<div class="min-h-0 flex-1 space-y-0.5 overflow-y-auto">
		{#each servicesWithIds as item (item.id)}
			{const status = $derived(actionStatus[item.id])}
			{const running = $derived(item.status?.toLowerCase() === 'running')}
			<div class="group rounded-lg px-2 py-1.5 transition-colors hover:bg-foreground/4 has-data-[state=open]:bg-foreground/7">
				<div class="flex items-center gap-2">
					<span class={cn('size-2 shrink-0 rounded-full', statusDotClass(item.status))} title={item.status}></span>
					<IconImage
						src={getThemedIconUrl(item, mode.current)}
						alt={item.name}
						fallback={ContainersIcon}
						class="size-4"
						containerClass="size-5 bg-transparent ring-0"
					/>
					{#if item.containerId}
						{const containerId = $derived(item.containerId)}
						<button
							type="button"
							class="min-w-0 flex-1 truncate text-left text-sm hover:underline"
							title={item.containerName || item.name}
							onclick={() => goto(resolve(`/(app)/containers/[containerId]?${containerQuery}`, { containerId }))}
						>
							{item.name}
						</button>
					{:else}
						<span class="min-w-0 flex-1 truncate text-sm text-muted-foreground" title={m.compose_service_not_created()}>
							{item.name}
						</span>
					{/if}
					{#if item.health}
						<HealthIcon class={cn('size-3.5 shrink-0', healthClass(item.health))} />
					{/if}
					{#if item.containerId}
						{const containerId = $derived(item.containerId)}
						<RowActionsMenu
							name={item.name}
							triggerClass="size-6 shrink-0 opacity-0 group-hover:opacity-100 data-[state=open]:opacity-100"
						>
							<DropdownMenu.Item
								onclick={() => goto(resolve(`/(app)/containers/[containerId]?${containerQuery}`, { containerId }))}
								disabled={isAnyLoading}
							>
								<InspectIcon class="size-4" />
								{m.common_inspect()}
							</DropdownMenu.Item>
							<DropdownMenu.Separator />
							{#if running}
								{#if canStopContainer}
									<ActionMenuItem
										icon={StopIcon}
										label={m.common_stop()}
										onclick={() => performContainerAction('stop', item.containerId!)}
										loading={status === 'stopping'}
										disabled={status === 'stopping' || isAnyLoading}
									/>
								{/if}
								{#if canRestartProject}
									<ActionMenuItem
										icon={RefreshIcon}
										label={m.common_restart()}
										onclick={() => performServiceRestart(item)}
										loading={status === 'restarting'}
										disabled={status === 'restarting' || isAnyLoading}
									/>
								{/if}
							{:else if canStartContainer}
								<ActionMenuItem
									icon={PlayIcon}
									label={m.common_start()}
									onclick={() => performContainerAction('start', item.containerId!)}
									loading={status === 'starting'}
									disabled={status === 'starting' || isAnyLoading}
								/>
							{/if}
							{#if canDeleteContainer}
								<DropdownMenu.Separator />
								<ActionMenuItem
									icon={TrashIcon}
									label={m.common_remove()}
									onclick={() => handleRemoveContainer(item.containerId!, item.containerName || item.name)}
									loading={status === 'removing'}
									disabled={status === 'removing' || isAnyLoading}
									destructive
								/>
							{/if}
						</RowActionsMenu>
					{/if}
				</div>
				{#if serviceImageRef(item) || item.serviceConfig?.ports?.length || item.ports?.length}
					<div class="mt-1 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 pl-11">
						{#if serviceImageRef(item)}
							{const imageRef = $derived(serviceImageRef(item))}
							{const parsed = $derived(parseImageRef(imageRef))}
							<div class="flex shrink-0">
								<ImageUpdateItem
									updateInfo={updateInfoByRef[imageRef]}
									{imageRef}
									repo={parsed.repo}
									tag={parsed.tag}
									{environmentId}
								/>
							</div>
						{/if}
						{#if item.serviceConfig?.ports?.length}
							<div class="min-w-0"><PortBadge ports={item.serviceConfig.ports} {environmentId} wrap={false} /></div>
						{:else if item.ports?.length}
							<div class="min-w-0"><PortBadge ports={parseRuntimePorts(item.ports)} {environmentId} wrap={false} /></div>
						{/if}
					</div>
				{/if}
				{#each item.serviceConfig?.pre_start ?? [] as hook (hook)}
					{const summary = $derived(preStartHookSummary(hook, item))}
					<div class="mt-1 flex min-w-0 items-center gap-1.5 pl-11 text-xs text-muted-foreground">
						<span class="shrink-0">{m.pre_start()}</span>
						<span class="truncate font-mono" title={summary}>{summary}</span>
					</div>
				{/each}
			</div>
		{/each}
		{#if servicesWithIds.length === 0}
			<p class="px-2 py-4 text-center text-sm text-muted-foreground">{m.compose_no_services_found()}</p>
		{/if}
	</div>
</div>
