<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import ActionButtonGroup from '#lib/components/action-button-group/action-button-group.svelte';
	import type { ActionButton } from '#lib/components/action-button-group/types.js';
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { analyzeQuadlet } from '#lib/components/code-editor/analysis/quadlet.js';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import {
		InspectJsonCard,
		DetailMetaStrip,
		DetailSection,
		KeyValueCard,
		KeyValueGrid
	} from '#lib/components/resource-detail/index.js';
	import EmptyState from '#lib/components/states/empty-state.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as Card from '#lib/components/ui/card/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import { useUnsavedChangesGuard } from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import {
		AlertIcon,
		CodeIcon,
		ContainersIcon,
		FileTextIcon,
		InfoIcon,
		InspectIcon,
		LayersIcon,
		TerminalIcon
	} from '#lib/icons/index.js';
	import TabbedPageLayout from '#lib/layouts/tabbed-page-layout.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { podmanQuadletQuery } from '#lib/query/podman.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { podmanService } from '#lib/services/podman-service.js';
	import type { PodmanQuadletAction } from '#lib/types/ui/podman.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { environmentHref } from '#lib/utils/environments.js';
	import { podmanStateVariant } from '#lib/utils/podman.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import ContainerLogsPanel from '../../../containers/components/container-logs-panel.svelte';
	import { getContainerStatusLabel, getStateBadgeVariant } from '../../../containers/container-table.helpers';
	import QuadletWorkspaceEditor, {
		createQuadletWorkspace,
		quadletWorkspaceFiles
	} from '../components/quadlet-workspace-editor.svelte';
	import {
		confirmRemoveQuadlet,
		quadletActionLabels,
		quadletActionPermissions,
		quadletActions,
		quadletStatusLabel,
		runQuadletAction
	} from '../quadlet-actions';

	let { data } = $props();

	const queryClient = useQueryClient();
	const envId = $derived(data.envId);
	const status = $derived(data.podmanStatuses[data.envId]);
	const systemdAvailable = $derived(status?.systemdAvailable === true);

	const quadletQuery = createQuery(() => ({
		...podmanQuadletQuery(envId, data.quadlet.name),
		initialData: data.quadlet,
		retry: false
	}));
	const quadlet = $derived(quadletQuery.data ?? data.quadlet);
	const containers = $derived(quadlet.containers ?? []);
	const podNames = $derived([
		...new Set(containers.map((container) => container.podName).filter((name): name is string => !!name))
	]);

	const canEdit = $derived(hasPermission('podman-quadlets:update', envId));
	const canLifecycle = $derived(
		!quadlet.template && quadletActions.some((action) => hasPermission(quadletActionPermissions[action], envId))
	);
	const canViewLogs = $derived(hasPermission('containers:logs', envId));
	const canViewJournal = $derived(canViewLogs && quadlet.journalAvailable === true && !quadlet.template);

	let content = $derived(data.file.content);
	let savedContent = $derived(data.file.content);
	let workspace = $state.raw(createQuadletWorkspace());
	const dirty = $derived(content !== savedContent || workspace.files.length > 0);
	const leaveGuard = useUnsavedChangesGuard(() => dirty);
	let saving = $state(false);
	let pendingAction = $state<PodmanQuadletAction | null>(null);
	let previous = $state<{ name: string; env: string; content: string }>();
	const savedAnalysis = $derived(analyzeQuadlet(savedContent, quadlet.type));
	const analysis = $derived(content === savedContent ? savedAnalysis : analyzeQuadlet(content, quadlet.type));
	const canSave = $derived(
		dirty && !saving && pendingAction === null && !analysis.diagnostics.some((d) => d.severity === 'error')
	);
	const settings = $derived(savedAnalysis.settings);
	const dependencies = $derived(
		[...settings].filter(([key]) =>
			['Image', 'Network', 'Volume', 'Pod', 'Yaml', 'Requires', 'Wants', 'After', 'Secret'].includes(key)
		)
	);
	let selectedContainerId = $state('');
	let autoScrollLogs = $state(true);
	const selectedContainer = $derived(
		containers.find((container) => container.id === selectedContainerId) ?? containers[0]
	);

	const urlTab = useUrlTab({
		tabs: () => [
			{ value: 'overview', label: m.common_overview(), icon: InfoIcon },
			{ value: 'files', label: m.podman_quadlet_files(), icon: CodeIcon },
			{ value: 'containers', label: m.containers(), icon: ContainersIcon },
			{ value: 'dependencies', label: m.dependencies(), icon: LayersIcon },
			{ value: 'inspect', label: m.common_inspect(), icon: InspectIcon },
			{
				value: 'journal',
				label: m.systemd_journal(),
				icon: TerminalIcon,
				visible: canViewJournal
			},
			{ value: 'logs', label: m.common_logs(), icon: FileTextIcon, visible: canViewLogs && containers.length > 0 }
		],
		defaultTab: () => 'overview'
	});

	const journal = createQuery(() => ({
		queryKey: [...queryKeys.podman.quadlet(envId, quadlet.name), 'journal'],
		queryFn: () => podmanService.getQuadletJournal(quadlet.name, envId),
		enabled: canViewJournal && urlTab.value === 'journal',
		retry: false,
		gcTime: 0
	}));

	// Once opened, logs stay mounted (hidden by Tabs.Content) so the search term and buffer survive tab switches.
	const quadletName = $derived(quadlet.name);
	let logsOpened = $derived.by(() => {
		void [envId, quadletName];
		return false;
	});

	function onTabChange(value: string) {
		// Leaving also counts, which covers direct links and the container row's Logs button.
		if (value === 'logs' || urlTab.value === 'logs') logsOpened = true;
		urlTab.select(value);
	}

	async function refresh() {
		await queryClient.invalidateQueries({ queryKey: queryKeys.podman.quadlet(envId, quadlet.name) });
	}

	async function handleSave(restart: boolean) {
		const target = { name: quadlet.name, env: envId, content: savedContent };
		const extraFiles = quadletWorkspaceFiles(workspace);
		const submitted = content;
		saving = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(
				podmanService.updateQuadlet(
					quadlet.name,
					{ content: submitted, extraFiles: extraFiles.length > 0 ? extraFiles : undefined },
					envId
				)
			),
			message: m.common_update_failed({ resource: quadlet.name }),
			setLoadingState: (value) => (saving = value),
			onSuccess: async (report) => {
				const errors = Object.entries(report.quadletErrors ?? {});
				if (errors.length > 0) {
					toast.error(m.common_update_failed({ resource: quadlet.name }), {
						description: errors.map(([name, error]) => `${name}: ${error}`).join('\n')
					});
					return;
				}
				toast.success(m.common_update_success({ resource: quadlet.name }));
				queryClient.setQueryData(queryKeys.podman.quadletFile(target.env, target.name), {
					name: target.name,
					content: submitted
				});
				if (target.name === quadlet.name && target.env === envId) {
					previous = target;
					savedContent = submitted;
					workspace = createQuadletWorkspace();
				}
				if (restart) await runQuadletAction(target.name, 'restart', target.env, refresh);
				await queryClient.invalidateQueries({ queryKey: queryKeys.podman.quadletsAll });
				if (!restart) await refresh();
			}
		});
	}

	function lifecycleButton(action: PodmanQuadletAction, placement: 'primary' | 'secondary'): ActionButton[] {
		if (quadlet.template || !hasPermission(quadletActionPermissions[action], envId)) return [];
		return [
			{
				id: action,
				action,
				group: 'lifecycle',
				placement,
				label: quadletActionLabels[action](),
				loading: pendingAction === action,
				disabled: saving || pendingAction !== null || !systemdAvailable,
				disabledReason: systemdAvailable ? undefined : status?.systemdReason,
				onclick: () =>
					runQuadletAction(quadlet.name, action, envId, refresh, (loading) => (pendingAction = loading ? action : null))
			}
		];
	}

	const isActive = $derived(podmanStateVariant(quadlet.unitStatus?.activeState ?? quadlet.status) === 'green');

	const actions: ActionButton[] = $derived.by(() => {
		const buttons = [
			...lifecycleButton(isActive ? 'stop' : 'start', 'primary'),
			...lifecycleButton('restart', 'secondary')
		];
		if (hasPermission('podman-quadlets:delete', envId)) {
			buttons.push({
				id: 'remove',
				action: 'remove',
				group: 'danger',
				destructive: true,
				placement: 'menu',
				label: m.common_remove(),
				onclick: () =>
					confirmRemoveQuadlet(quadlet.name, envId, async () => {
						if (leaveGuard.allowLeave()) await goto(resolve('/(app)/podman/quadlets'));
					})
			});
		}
		return buttons;
	});

	const unitStatusItems = $derived.by(() => {
		if (!quadlet.unitStatus) {
			return [];
		}
		return [
			{ label: m.podman_unit_load_state(), value: quadlet.unitStatus.loadState },
			{
				label: m.podman_unit_active_state(),
				value: `${quadlet.unitStatus.activeState} (${quadlet.unitStatus.subState})`
			}
		];
	});

	const metaItems = $derived([
		{ icon: InfoIcon, label: m.podman_unit(), value: quadlet.unitName || '-', mono: true },
		...unitStatusItems,
		...(quadlet.app ? [{ icon: ContainersIcon, label: m.podman_quadlet_app(), value: quadlet.app }] : [])
	]);
</script>

<TabbedPageLayout
	backUrl={resolve('/(app)/podman/quadlets')}
	backLabel={m.common_back()}
	tabItems={urlTab.items}
	selectedTab={urlTab.value}
	{onTabChange}
>
	{#snippet headerInfo()}
		<div class="flex flex-wrap items-center gap-x-2 gap-y-1">
			<div class="flex min-h-9 min-w-0 items-center">
				<EnvironmentDestinationSelect value={envId} variant="prefix" readonly />
				<h1
					class="max-w-40 min-w-0 truncate text-sm font-semibold sm:max-w-56 md:max-w-72 lg:max-w-88"
					title={quadlet.name}
				>
					{quadlet.name}
				</h1>
			</div>
			<Badge variant={podmanStateVariant(quadlet.status)} minWidth="20" title={quadlet.status}>
				{quadletStatusLabel(quadlet.status)}
			</Badge>
			{#if quadlet.template}
				<Badge variant="gray" size="sm">{m.podman_quadlet_template()}</Badge>
			{/if}
			{#each podNames as podName (podName)}
				<Badge variant="purple" size="sm" href={environmentHref(`/podman/pods/${encodeURIComponent(podName)}`, envId)}>
					{podName}
				</Badge>
			{/each}
		</div>
	{/snippet}

	{#snippet headerActions()}
		{#if actions.length > 0}
			<ActionButtonGroup buttons={actions} />
		{/if}
	{/snippet}

	{#snippet subHeader()}
		{#if quadletQuery.isError}
			<Alert.Root variant="destructive" class="mt-3">
				<AlertIcon class="size-4" />
				<Alert.Title>{m.podman_updates_paused()}</Alert.Title>
				<Alert.Description>{extractApiErrorMessage(quadletQuery.error)}</Alert.Description>
			</Alert.Root>
		{/if}
		{#if canLifecycle && !systemdAvailable && status?.systemdReason}
			<p class="mt-2 text-sm text-muted-foreground">{status.systemdReason}</p>
		{/if}
	{/snippet}

	{#snippet tabContent(activeTab)}
		<Tabs.Content value="overview" class="h-full">
			<div class="space-y-4">
				<DetailMetaStrip items={metaItems} />
				<DetailSection title={m.podman_unit()} icon={InfoIcon}>
					<KeyValueGrid>
						{#if quadlet.unitStatus?.description}
							<KeyValueCard label={m.common_description()}>{quadlet.unitStatus.description}</KeyValueCard>
						{/if}
						<KeyValueCard label={m.podman_quadlet_path()}>{quadlet.path}</KeyValueCard>
						{#if quadlet.app}
							<KeyValueCard label={m.podman_quadlet_app()}>{quadlet.app}</KeyValueCard>
						{/if}
						<KeyValueCard label={m.common_type()}>.{quadlet.type}</KeyValueCard>
						{#each
							[
								{ key: 'Image', label: m.common_image() },
								{ key: 'PublishPort', label: m.common_ports() },
								{ key: 'WantedBy', label: m.boot_target() },
								{ key: 'Restart', label: m.common_restart_policy() }
							] as field (field.key)
						}
							{#if settings.has(field.key)}
								<KeyValueCard label={field.label}>
									{settings.get(field.key)?.join(', ')}
								</KeyValueCard>
							{/if}
						{/each}
					</KeyValueGrid>
				</DetailSection>
			</div>
		</Tabs.Content>

		<Tabs.Content value="dependencies" class="h-full">
			<DetailSection title={m.dependencies()} icon={LayersIcon}>
				{#if dependencies.length}
					<p class="mb-3 text-sm text-muted-foreground">{m.file_reference_hint()}</p>
					<KeyValueGrid>
						{#each dependencies as [key, values] (key)}
							<KeyValueCard label={key}>
								{#each [...new Set(values)] as value (value)}
									{const file = $derived(
										value.match(/^([\w@.-]+\.(?:network|pod|volume|image|build|container|kube|artifact))(?::|$)/)?.[1]
									)}
									{#if file}
										<a
											class="block font-mono text-sm hover:underline"
											href={resolve(`/(app)/podman/quadlets/[name]?env=${encodeURIComponent(envId)}`, {
												name: encodeURIComponent(file)
											})}
										>
											{value}
										</a>
									{:else}
										<span class="block font-mono text-sm break-all">{value}</span>
									{/if}
								{/each}
							</KeyValueCard>
						{/each}
					</KeyValueGrid>
				{:else}
					<EmptyState icon={LayersIcon} title={m.no_dependencies()} />
				{/if}
			</DetailSection>
		</Tabs.Content>
		<Tabs.Content value="inspect" class="h-full">
			<InspectJsonCard description={quadlet.name} json={JSON.stringify(quadlet, null, 2)} />
		</Tabs.Content>
		{#if canViewJournal}
			<Tabs.Content value="journal" class="h-full">
				<DetailSection title={m.systemd_journal()} icon={TerminalIcon}>
					<div class="mb-3 flex items-center justify-between gap-3">
						<p class="text-sm text-muted-foreground">{m.journal_hint({ unit: quadlet.unitName })}</p>
						<ArcaneButton
							action="base"
							tone="outline"
							customLabel={m.common_refresh()}
							loading={journal.isFetching}
							onclick={() => journal.refetch()}
						/>
					</div>
					{#if journal.isError}
						<p role="alert" class="text-sm text-destructive">{extractApiErrorMessage(journal.error)}</p>
					{:else if journal.isLoading}
						<p>{m.common_loading()}</p>
					{:else}
						<pre class="max-h-128 overflow-auto rounded-md bg-muted p-4 text-xs break-all whitespace-pre-wrap">{
							journal.data || m.environments_update_all_no_logs()
						}</pre>
					{/if}
				</DetailSection>
			</Tabs.Content>
		{/if}

		<Tabs.Content value="files" class="h-full">
			<div class="flex h-full min-h-128 flex-col gap-3">
				{#if canEdit}
					<div class="flex shrink-0 flex-wrap items-center gap-3">
						<p class="min-w-48 flex-1 text-sm text-muted-foreground">
							{isActive ? m.restart_to_apply() : m.podman_quadlet_update_files_description()}
						</p>
						{#if
							previous &&
							previous.env === envId &&
							previous.name === quadlet.name &&
							previous.content !== savedContent &&
							!dirty
						}
							<ArcaneButton
								action="base"
								tone="ghost"
								customLabel={m.restore_previous_draft()}
								disabled={saving}
								onclick={() => {
									if (previous) content = previous.content;
								}}
							/>
						{/if}
						<ArcaneButton
							action="save"
							customLabel={m.common_save()}
							onclick={() => handleSave(false)}
							loading={saving}
							disabled={!canSave}
						/>
						{#if !quadlet.template && systemdAvailable && hasPermission(quadletActionPermissions.restart, envId)}
							<ArcaneButton
								action="restart"
								tone="outline"
								customLabel={m.save_and_restart()}
								onclick={() => handleSave(true)}
								disabled={!canSave}
							/>
						{/if}
					</div>
				{/if}
				<QuadletWorkspaceEditor
					{analysis}
					{workspace}
					mainFileName={quadlet.name}
					version={status?.version}
					originalValue={savedContent}
					bind:content
					fileId={`podman:quadlets:${envId}:${quadlet.name}`}
					environmentId={envId}
					disabled={saving}
					readOnly={!canEdit}
				/>
			</div>
		</Tabs.Content>

		<Tabs.Content value="containers" class="h-full">
			{#if containers.length === 0}
				<EmptyState icon={ContainersIcon} title={m.podman_quadlet_no_containers()} />
			{:else}
				<Card.Root>
					<div class="divide-y">
						{#each containers as container (container.id)}
							<div class="flex items-center justify-between gap-3 px-4 py-3">
								<div class="flex min-w-0 items-center gap-3">
									<ContainersIcon class="size-4 shrink-0 text-muted-foreground" />
									<div class="min-w-0">
										<a
											class="block truncate font-medium hover:underline"
											href={resolve(`/(app)/containers/[containerId]?env=${encodeURIComponent(envId)}`, {
												containerId: container.id
											})}
										>
											{container.names[0] ?? container.id.slice(0, 12)}
										</a>
										<p class="truncate font-mono text-xs text-muted-foreground">{container.image}</p>
									</div>
								</div>
								<div class="flex shrink-0 items-center gap-2">
									{#if container.podName}
										<Badge
											variant="purple"
											size="sm"
											href={environmentHref(`/podman/pods/${encodeURIComponent(container.podName)}`, envId)}
										>
											<ContainersIcon class="size-3" />
											{container.podName}
										</Badge>
									{/if}
									<Badge variant={getStateBadgeVariant(container.state)} size="sm">
										{getContainerStatusLabel(container.state)}
									</Badge>
									{#if canViewLogs}
										<ArcaneButton
											action="base"
											tone="ghost"
											customLabel={m.common_logs()}
											onclick={() => {
												selectedContainerId = container.id;
												urlTab.select('logs');
											}}
										/>
									{/if}
								</div>
							</div>
						{/each}
					</div>
				</Card.Root>
			{/if}
		</Tabs.Content>

		{#if canViewLogs && selectedContainer}
			<Tabs.Content value="logs" class="h-full">
				<div class="flex h-full flex-col gap-3">
					{#if containers.length > 1}
						<Select.Root type="single" bind:value={() => selectedContainer.id, (id) => (selectedContainerId = id)}>
							<Select.Trigger class="h-8 w-64">
								<span class="truncate">{selectedContainer.names[0] ?? selectedContainer.id.slice(0, 12)}</span>
							</Select.Trigger>
							<Select.Content>
								{#each containers as container (container.id)}
									<Select.Item value={container.id}>{container.names[0] ?? container.id.slice(0, 12)}</Select.Item>
								{/each}
							</Select.Content>
						</Select.Root>
					{/if}
					{#if activeTab === 'logs' || logsOpened}
						{#key `${envId}:${selectedContainer.id}`}
							<ContainerLogsPanel
								containerId={selectedContainer.id}
								environmentId={envId}
								isRunning={selectedContainer.state === 'running'}
								bind:autoScroll={autoScrollLogs}
							/>
						{/key}
					{/if}
				</div>
			</Tabs.Content>
		{/if}
	{/snippet}
</TabbedPageLayout>
