<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import { ActionButtonGroup, type ActionButton } from '#lib/components/action-button-group/index.js';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import EditorTabStrip from '#lib/components/editor-tab-strip.svelte';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import ResizableSplit from '#lib/components/resizable-split.svelte';
	import { type TabItem } from '#lib/components/tab-bar/index.js';
	import * as Card from '#lib/components/ui/card/index.js';
	import * as CodeBlock from '#lib/components/ui/code-block/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import WorkspaceFileTreePanel from '#lib/components/workspace-file-tree-panel.svelte';
	import { useHighlightedCode } from '#lib/hooks/use-highlighted-code.svelte.js';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import {
		ContainersIcon,
		JobsIcon,
		TrashIcon,
		EditIcon,
		FileTextIcon,
		StopIcon,
		PlayIcon,
		UpdateIcon
	} from '#lib/icons/index.js';
	import TabbedPageLayout from '#lib/layouts/tabbed-page-layout.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import {
		invalidateSwarmStackLists,
		swarmStackQuery,
		swarmStackServiceListQuery,
		swarmStackSourceQuery,
		swarmStackTaskListQuery
	} from '#lib/query/swarm.js';
	import { swarmService } from '#lib/services/swarm-service.js';
	import { extractApiErrorMessage, extractApiErrorStatus, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import SwarmServicesTable from '../../services/components/services-table.svelte';
	import SwarmTasksTable from '../../tasks/components/tasks-table.svelte';
	import { bringDownStack, bringUpStack, forceUpdateStack } from '../stack-actions.js';

	let { data } = $props();

	const queryClient = useQueryClient();
	let servicesRequestOptions = $state.raw(untrack(() => data.servicesRequestOptions));
	let tasksRequestOptions = $state.raw(untrack(() => data.tasksRequestOptions));

	const stackQuery = createQuery(() => ({
		...swarmStackQuery(data.envId, data.stackName),
		placeholderData: (previous, query) => (query?.queryKey[1] === data.envId ? previous : undefined)
	}));
	const servicesQuery = createQuery(() => ({
		...swarmStackServiceListQuery(data.environment, data.stackName, servicesRequestOptions),
		placeholderData: (previous, query) => (query?.queryKey[1] === data.envId ? previous : undefined)
	}));
	const tasksQuery = createQuery(() => ({
		...swarmStackTaskListQuery(data.environment, data.stackName, tasksRequestOptions),
		placeholderData: (previous, query) => (query?.queryKey[1] === data.envId ? previous : undefined)
	}));
	const stack = $derived(stackQuery.data ?? data.stack);
	const services = $derived(servicesQuery.data ?? data.services);
	const tasks = $derived(tasksQuery.data ?? data.tasks);

	let selectedSourceFile = $state('compose');
	let openSourceTabs = $state.raw<string[]>(['compose']);
	let sourceTreeWidth = $state<number | null>(null);
	const sourceOpenTabs = $derived(openSourceTabs.length > 0 ? openSourceTabs : ['compose']);
	const activeSourceTab = $derived(
		sourceOpenTabs.includes(selectedSourceFile) ? selectedSourceFile : (sourceOpenTabs[0] ?? 'compose')
	);
	const sourceTabs = $derived(
		sourceOpenTabs.map((key) => ({
			key,
			label: key === 'compose' ? 'compose.yaml' : '.env',
			title: key === 'compose' ? 'compose.yaml' : '.env',
			iconClass: key === 'compose' ? 'text-info' : 'text-success',
			pending: false
		}))
	);
	const sourceLines = useHighlightedCode(
		() => (activeSourceTab === 'compose' ? (source?.composeContent ?? '') : (source?.envContent ?? '')),
		() => (activeSourceTab === 'compose' ? 'yaml' : 'env')
	);
	const sourceWorkspaceLeadingRows = [
		{ key: 'compose', label: 'compose.yaml', iconClass: 'text-info', locked: true },
		{ key: 'env', label: '.env', iconClass: 'text-success', locked: true }
	];

	function openSourceTab(key: string) {
		if (!openSourceTabs.includes(key)) {
			openSourceTabs = [...openSourceTabs, key];
		}
		selectedSourceFile = key;
	}

	function closeSourceTab(key: string) {
		const index = sourceOpenTabs.indexOf(key);
		const remaining = sourceOpenTabs.filter((tab) => tab !== key);
		openSourceTabs = openSourceTabs.filter((tab) => tab !== key);
		if (selectedSourceFile === key) {
			selectedSourceFile = remaining[Math.min(Math.max(index - 1, 0), remaining.length - 1)] ?? 'compose';
		}
	}
	type StackTab = 'services' | 'tasks' | 'source';
	const isLoading = $state({ refresh: false, remove: false, down: false, up: false, forceUpdate: false });
	const isMutating = $derived(isLoading.remove || isLoading.down || isLoading.up || isLoading.forceUpdate);

	const stackName = $derived(stack?.name ?? data.stackName);
	const hasLiveStack = $derived((stack?.services ?? 0) > 0);
	const envId = $derived(data.envId);
	const canReadStackSource = $derived(hasPermission('swarm-stacks:read', envId));
	const sourceQuery = createQuery(() => ({
		...swarmStackSourceQuery(envId, data.stackName),
		enabled: canReadStackSource,
		retry: false
	}));
	const source = $derived(sourceQuery.data ?? null);
	const sourceState = $derived.by<'loading' | 'available' | 'missing' | 'forbidden' | 'error'>(() => {
		if (!canReadStackSource) return 'forbidden';
		if (sourceQuery.isPending) return 'loading';
		if (!sourceQuery.isError) return 'available';
		const status = extractApiErrorStatus(sourceQuery.error);
		if (status === 404) return 'missing';
		if (status === 403) return 'forbidden';
		return 'error';
	});
	const canViewSource = $derived(canReadStackSource && sourceState !== 'forbidden');
	const totalServices = $derived(services?.pagination?.totalItems ?? services?.data?.length ?? 0);
	const totalTasks = $derived(tasks?.pagination?.totalItems ?? tasks?.data?.length ?? 0);
	const tabItems = $derived<TabItem[]>([
		...(hasLiveStack ? [{ value: 'services', label: m.services(), icon: ContainersIcon, badge: totalServices }] : []),
		...(hasLiveStack ? [{ value: 'tasks', label: m.tasks(), icon: JobsIcon, badge: totalTasks }] : []),
		...(canViewSource ? [{ value: 'source', label: m.source(), icon: FileTextIcon }] : [])
	]);
	const urlTab = useUrlTab<StackTab>({
		validTabs: () => tabItems.map((tab) => tab.value as StackTab),
		defaultTab: () => {
			if (hasLiveStack) return 'services';
			if (canViewSource) return 'source';
			return 'services';
		}
	});
	const stackSubtitle = $derived.by(() => {
		if (!hasLiveStack) {
			return m.swarm_stack_saved_source({ stackName });
		}
		return m.swarm_stack_namespace({ namespace: stack?.namespace ?? stackName });
	});

	async function refresh() {
		isLoading.refresh = true;
		try {
			const [stackResult, servicesResult, tasksResult] = await Promise.all([
				stackQuery.refetch(),
				servicesQuery.refetch(),
				tasksQuery.refetch()
			]);

			if (stackResult.isError) {
				toast.error(m.common_refresh_failed({ resource: `${m.swarm_stack()} "${stackName}"` }), {
					description: extractApiErrorMessage(stackResult.error)
				});
			}

			if (servicesResult.isError) {
				toast.error(m.common_refresh_failed({ resource: `${m.services()} (${stackName})` }), {
					description: extractApiErrorMessage(servicesResult.error)
				});
			}

			if (tasksResult.isError) {
				toast.error(m.common_refresh_failed({ resource: `${m.tasks()} (${stackName})` }), {
					description: extractApiErrorMessage(tasksResult.error)
				});
			}
			if (canReadStackSource) {
				const sourceResult = await sourceQuery.refetch();
				if (sourceResult.isError && ![403, 404].includes(extractApiErrorStatus(sourceResult.error))) {
					toast.error(m.common_refresh_failed({ resource: `${m.resource_saved_source()} (${stackName})` }), {
						description: extractApiErrorMessage(sourceResult.error)
					});
				}
			}
		} finally {
			isLoading.refresh = false;
		}
	}

	function handleDelete() {
		const { envId, stackName } = data;
		openConfirmDialog({
			title: m.common_delete_title({ resource: m.swarm_stack() }),
			message: m.common_delete_confirm({ resource: m.swarm_stack() }),
			confirm: {
				label: m.common_delete(),
				destructive: true,
				action: async () => {
					isLoading.remove = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(swarmService.removeStack(stackName, envId)),
						message: m.common_delete_failed({ resource: `${m.swarm_stack()} "${stackName}"` }),
						setLoadingState: (v) => (isLoading.remove = v),
						onSuccess: async () => {
							toast.success(m.common_delete_success({ resource: `${m.swarm_stack()} "${stackName}"` }));
							await invalidateSwarmStackLists(queryClient, envId);
							goto(resolve('/(app)/swarm/stacks'));
						}
					});
				}
			}
		});
	}

	const actionButtons: ActionButton[] = $derived.by(() => {
		const buttons: ActionButton[] = [];
		const canUpdateStack = hasPermission('swarm-stacks:update', envId);
		if (canUpdateStack) {
			buttons.push({
				id: 'edit',
				action: 'base',
				placement: 'primary',
				label: m.common_edit(),
				icon: EditIcon,
				onclick: () =>
					goto(
						resolve(
							`/(app)/swarm/stacks/new?fromStack=${encodeURIComponent(stackName)}&env=${encodeURIComponent(envId)}`
						)
					),
				disabled: isMutating
			});
		}
		if (!hasLiveStack && canUpdateStack) {
			buttons.push({
				id: 'up',
				action: 'start',
				label: m.common_up(),
				icon: PlayIcon,
				onclick: () =>
					bringUpStack({
						name: stackName,
						environmentId: envId,
						setLoading: (loading) => (isLoading.up = loading),
						onSuccess: refresh
					}),
				loading: isLoading.up,
				disabled: isMutating
			});
		}
		if (hasLiveStack && canUpdateStack) {
			buttons.push({
				id: 'force-update',
				action: 'update',
				group: 'deploy',
				label: m.force_update(),
				icon: UpdateIcon,
				onclick: () =>
					forceUpdateStack({
						name: stackName,
						environmentId: envId,
						setLoading: (loading) => (isLoading.forceUpdate = loading),
						onSuccess: refresh
					}),
				loading: isLoading.forceUpdate,
				disabled: isMutating
			});
			buttons.push({
				id: 'down',
				action: 'stop',
				label: m.common_down(),
				icon: StopIcon,
				onclick: () =>
					bringDownStack({
						name: stackName,
						environmentId: envId,
						setLoading: (loading) => (isLoading.down = loading),
						onSuccess: refresh
					}),
				loading: isLoading.down,
				disabled: isMutating
			});
		}
		if (hasPermission('swarm-stacks:delete', envId)) {
			buttons.push({
				id: 'remove',
				action: 'remove',
				group: 'danger',
				destructive: true,
				label: m.common_delete(),
				icon: TrashIcon,
				onclick: handleDelete,
				loading: isLoading.remove,
				disabled: isMutating
			});
		}
		buttons.push({
			id: 'refresh',
			action: 'refresh',
			placement: 'secondary',
			iconOnly: true,
			label: m.common_refresh(),
			onclick: refresh,
			loading: isLoading.refresh,
			disabled: isLoading.refresh
		});
		return buttons;
	});
</script>

<TabbedPageLayout
	backUrl={resolve('/(app)/swarm/stacks')}
	backLabel={m.common_back()}
	{tabItems}
	selectedTab={urlTab.value}
	onTabChange={urlTab.select}
>
	{#snippet headerInfo()}
		<div class="flex flex-wrap items-center gap-x-2 gap-y-1">
			<div class="flex min-h-9 min-w-0 items-center">
				<EnvironmentDestinationSelect value={envId} variant="prefix" readonly />
				<h1
					class="max-w-40 min-w-0 truncate text-sm font-semibold sm:max-w-56 md:max-w-72 lg:max-w-88"
					title={stackName}
				>
					{stackName}
				</h1>
			</div>
			<span class="text-sm text-muted-foreground">{stackSubtitle}</span>
		</div>
	{/snippet}

	{#snippet headerActions()}
		<ActionButtonGroup buttons={actionButtons} />
	{/snippet}

	{#snippet subHeader()}
		{#if !hasLiveStack && canViewSource}
			<p class="mt-2 text-sm text-muted-foreground">{m.swarm_stacks_not_deployed_files_found()}</p>
		{/if}
	{/snippet}

	{#snippet tabContent(_activeTab)}
		<Tabs.Content value="services" class="min-h-0 flex-1">
			<SwarmServicesTable
				{services}
				invalidateKey={queryKeys.swarm.stack(envId, data.stackName)}
				bind:requestOptions={servicesRequestOptions}
				onRetry={() => servicesQuery.refetch()}
				persistKey="arcane-swarm-stack-services-table"
				showEnvironment={false}
			/>
		</Tabs.Content>
		<Tabs.Content value="tasks" class="min-h-0 flex-1">
			<SwarmTasksTable
				{tasks}
				bind:requestOptions={tasksRequestOptions}
				onRetry={() => tasksQuery.refetch()}
				persistKey="arcane-swarm-stack-tasks-table"
				showEnvironment={false}
			/>
		</Tabs.Content>
		<Tabs.Content value="source" class="flex min-h-0 flex-1 flex-col">
			{#if sourceState === 'available' && source}
				{const stackSource = $derived(source)}
				<div class="flex min-h-screen-inset-18 flex-1 flex-col">
					{#key `arcane.swarm.split:${stackName}:source`}
						<ResizableSplit
							class="min-h-0 flex-1"
							variant="gap"
							handleSize={12}
							firstClass="flex min-h-0 flex-col"
							secondClass="flex min-h-0 flex-col"
							bind:size={sourceTreeWidth}
							minSize={200}
							maxSize={480}
							minSecondSize={360}
							defaultRatio={0.2}
							stackBelow={1024}
							ariaLabel={m.compose_editor_resize_files_panel()}
							persistKey={`arcane.swarm.split:${stackName}:source`}
						>
							{#snippet first()}
								<WorkspaceFileTreePanel
									leadingRows={sourceWorkspaceLeadingRows}
									entries={[]}
									selectedFile={selectedSourceFile}
									onSelect={openSourceTab}
								/>
							{/snippet}

							{#snippet second()}
								<EditorTabStrip
									tabs={sourceTabs}
									activeKey={activeSourceTab}
									onSelect={openSourceTab}
									onClose={closeSourceTab}
								>
									<div class="relative min-h-0 flex-1">
										{#if activeSourceTab === 'compose' || stackSource.envContent?.trim()}
											<CodeBlock.Root variant="ghost" class="absolute inset-0">
												<CodeBlock.Content lineNumbers class="flex-1">
													{#each sourceLines.current as line, index (index)}
														<CodeBlock.Line code={line} />
													{/each}
												</CodeBlock.Content>
											</CodeBlock.Root>
										{:else}
											<div
												class="flex h-full items-center justify-center p-6 text-center text-sm text-muted-foreground"
											>
												No saved `.env` file was stored for this stack.
											</div>
										{/if}
									</div>
								</EditorTabStrip>
							{/snippet}
						</ResizableSplit>
					{/key}
				</div>
			{:else if sourceState === 'loading'}
				<Card.Root>
					<Card.Content>
						<p class="text-center text-sm text-muted-foreground">{m.swarm_stack_source_loading()}</p>
					</Card.Content>
				</Card.Root>
			{:else if sourceState === 'missing'}
				<Card.Root>
					<Card.Content>
						<div class="space-y-2 text-sm">
							<p class="font-medium">{m.saved_source_not_found()}</p>
							<p class="text-muted-foreground">
								{m.common_not_found_description({ resource: m.resource_saved_source() })}
							</p>
						</div>
					</Card.Content>
				</Card.Root>
			{:else if sourceState === 'error'}
				<Card.Root>
					<Card.Content>
						<div class="space-y-2 text-sm">
							<p class="font-medium">{m.common_action_failed()}</p>
							<p class="text-muted-foreground">{m.swarm_stack_source_load_error()}</p>
						</div>
					</Card.Content>
				</Card.Root>
			{/if}
		</Tabs.Content>
	{/snippet}
</TabbedPageLayout>
