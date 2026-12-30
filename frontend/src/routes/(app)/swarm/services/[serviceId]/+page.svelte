<script lang="ts">
	import { goto, refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import type {
		SwarmServiceInspect,
		SwarmServiceMount,
		SwarmServiceNetworkDetail,
		SwarmServicePort
	} from '@getarcaneapp/types';
	import { Badge } from '@getarcaneapp/ui/badge';
	import { Input } from '@getarcaneapp/ui/input';
	import { Label } from '@getarcaneapp/ui/label';
	import * as ResponsiveDialog from '@getarcaneapp/ui/responsive-dialog';
	import * as Tabs from '@getarcaneapp/ui/tabs';
	import { createQuery } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import { ActionButtonGroup, type ActionButton } from '#lib/components/action-button-group/index.js';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import ServiceEditorDialog from '#lib/components/dialogs/service-editor-dialog.svelte';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import { LabelsList } from '#lib/components/labels/index.js';
	import ResourceNotFound from '#lib/components/resource-not-found.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import { type TabItem } from '#lib/components/tab-bar/index.js';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import {
		ContainersIcon,
		FileTextIcon,
		JobsIcon,
		SettingsIcon,
		NetworksIcon,
		VolumesIcon,
		EditIcon,
		LayersIcon,
		RedeployIcon,
		TagIcon,
		TrashIcon,
		UpdateIcon
	} from '#lib/icons/index.js';
	import TabbedPageLayout from '#lib/layouts/tabbed-page-layout.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { swarmServiceQuery } from '#lib/query/swarm.js';
	import { swarmService } from '#lib/services/swarm-service.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { confirmAndRun } from '#lib/utils/bulk-actions.js';
	import {
		getSwarmServiceModeFromSpec,
		getSwarmServiceModeLabel,
		getSwarmServiceModeVariant,
		isSwarmServiceModeScalable
	} from '#lib/utils/docker.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import ServiceConfiguration from '../components/service-configuration.svelte';
	import ServiceLogsPanel from '../components/service-logs-panel.svelte';
	import ServiceNetwork from '../components/service-network.svelte';
	import ServiceOverview from '../components/service-overview.svelte';
	import ServiceStorage from '../components/service-storage.svelte';
	import ServiceTasksPanel from '../components/service-tasks-panel.svelte';
	import { confirmDeleteService } from '../delete-service';

	let { data } = $props();
	const serviceQuery = createQuery(() => swarmServiceQuery(data.envId, data.serviceId));
	const service = $derived<SwarmServiceInspect>(serviceQuery.data ?? data.service);

	let scaleDialogOpen = $state(false);
	const isLoading = $state({ update: false, rollback: false, forceUpdate: false, remove: false, scale: false });

	let editOpen = $state(false);

	const spec = $derived(service?.spec);
	const containerSpec = $derived(spec?.TaskTemplate?.ContainerSpec);
	const serviceName = $derived(spec?.Name || '');
	const serviceImage = $derived(containerSpec?.Image || '');

	const serviceMode = $derived(getSwarmServiceModeFromSpec(spec?.Mode));
	const showsReplicas = $derived(isSwarmServiceModeScalable(serviceMode));

	const desiredReplicas = $derived.by(() => {
		if (serviceMode === 'global') return 0;
		if (serviceMode === 'global-job') return 0;
		if (serviceMode === 'replicated-job') {
			return spec?.Mode?.ReplicatedJob?.TotalCompletions ?? spec?.Mode?.ReplicatedJob?.MaxConcurrent ?? 1;
		}
		return spec?.Mode?.Replicated?.Replicas ?? 1;
	});
	const nonNegativeInteger = { error: () => m.non_negative_integer() };
	const scaleSchema = z.object({ replicas: z.int(nonNegativeInteger).min(0, nonNegativeInteger) });
	// Starts from the current count for each service and each time the dialog opens.
	const scaleForm = $derived.by(() => {
		void [data.envId, service?.id, scaleDialogOpen];
		return createForm(scaleSchema, { replicas: untrack(() => desiredReplicas) });
	});

	const envVars = $derived(containerSpec?.Env || []);
	const labels = $derived(spec?.Labels || {});

	const mounts = $derived<SwarmServiceMount[]>(
		service?.mounts ??
			(containerSpec?.Mounts ?? []).map((mount) => ({
				type: mount.Type ?? 'volume',
				source: mount.Source ?? '',
				target: mount.Target ?? '',
				readOnly: mount.ReadOnly ?? false
			}))
	);
	const command = $derived(containerSpec?.Command || []);
	const args = $derived(containerSpec?.Args || []);
	const workingDir = $derived(containerSpec?.Dir || '');
	const user = $derived(containerSpec?.User || '');
	const hostname = $derived(containerSpec?.Hostname || '');

	const endpointPorts = $derived<SwarmServicePort[]>(
		(service?.endpoint?.Ports ?? []).map((port) => ({
			protocol: port.Protocol ?? 'tcp',
			targetPort: port.TargetPort ?? 0,
			publishedPort: port.PublishedPort,
			publishMode: port.PublishMode
		}))
	);
	const specNetworks = $derived(spec?.TaskTemplate?.Networks ?? []);
	const virtualIPs = $derived(service?.endpoint?.VirtualIPs ?? []);
	const networkDetails = $derived<Record<string, SwarmServiceNetworkDetail>>(service?.networkDetails ?? {});

	const hasEnvVars = $derived(envVars.length > 0);
	const hasLabels = $derived(Object.keys(labels).length > 0);
	const hasAdvancedConfig = $derived(command.length > 0 || args.length > 0 || !!workingDir || !!user || !!hostname);
	const showConfiguration = $derived(hasEnvVars || hasAdvancedConfig);
	const hasPorts = $derived(endpointPorts.length > 0);
	const hasNetworks = $derived(specNetworks.length > 0 || virtualIPs.length > 0);
	const showNetworkTab = $derived(hasPorts || hasNetworks);
	const hasMounts = $derived(mounts.length > 0);

	const envId = $derived(data.envId);
	const canUpdateService = $derived(hasPermission('swarm-services:update', envId));
	const canDeleteService = $derived(hasPermission('swarm-services:delete', envId));
	const canScaleService = $derived(canUpdateService && showsReplicas);

	const serviceActions = $derived.by(() => {
		const actions: ActionButton[] = [];
		if (canScaleService) {
			actions.push({
				id: 'scale',
				action: 'base',
				placement: 'primary',
				label: m.swarm_service_scale(),
				icon: LayersIcon,
				disabled: isLoading.scale,
				onclick: () => (scaleDialogOpen = true)
			});
		}
		if (canUpdateService) {
			actions.push(
				{
					id: 'edit',
					action: 'edit',
					placement: canScaleService ? 'secondary' : 'primary',
					label: m.common_edit(),
					icon: EditIcon,
					disabled: isLoading.update,
					onclick: openEdit
				},
				{
					id: 'force-update',
					action: 'update',
					group: 'deploy',
					label: m.force_update(),
					icon: UpdateIcon,
					loading: isLoading.forceUpdate,
					disabled: isLoading.forceUpdate,
					onclick: handleForceUpdate
				},
				{
					id: 'rollback',
					action: 'redeploy',
					group: 'deploy',
					label: m.swarm_service_rollback(),
					icon: RedeployIcon,
					disabled: isLoading.rollback,
					onclick: handleRollback
				}
			);
		}
		if (canDeleteService) {
			actions.push({
				id: 'delete',
				action: 'remove',
				group: 'danger',
				destructive: true,
				label: m.common_delete(),
				icon: TrashIcon,
				disabled: isLoading.remove,
				onclick: handleDelete
			});
		}
		return actions;
	});
	const canViewServiceLogs = $derived(hasPermission('swarm-services:logs', envId));

	const tabItems = $derived<TabItem[]>([
		{ value: 'overview', label: m.common_overview(), icon: ContainersIcon },
		...(canViewServiceLogs ? [{ value: 'logs', label: m.common_logs(), icon: FileTextIcon }] : []),
		{ value: 'tasks', label: m.tasks(), icon: JobsIcon },
		...(showConfiguration ? [{ value: 'config', label: m.common_configuration(), icon: SettingsIcon }] : []),
		...(hasLabels ? [{ value: 'labels', label: m.common_labels(), icon: TagIcon }] : []),
		...(showNetworkTab ? [{ value: 'network', label: m.resource_networks_cap(), icon: NetworksIcon }] : []),
		...(hasMounts ? [{ value: 'storage', label: m.storage(), icon: VolumesIcon }] : [])
	]);

	const urlTab = useUrlTab({
		validTabs: () => tabItems.map((tab) => tab.value),
		defaultTab: () => 'overview'
	});
	const selectedTab = $derived(urlTab.value);

	// Once opened, logs stay mounted (hidden by Tabs.Content) so the search term and buffer survive tab switches.
	const logsServiceId = $derived(service?.id);
	let logsOpened = $derived.by(() => {
		void [envId, logsServiceId];
		return false;
	});

	function onTabChange(value: string) {
		// Leaving also counts, which covers direct links to the Logs tab.
		if (value === 'logs' || selectedTab === 'logs') logsOpened = true;
		urlTab.select(value);
	}

	async function refreshData() {
		await refreshAll();
	}

	const editVersion = $derived(service?.version?.Index ?? 0);
	const editSpec = $derived(JSON.stringify(spec ?? {}, null, 2));

	function openEdit() {
		editOpen = true;
	}

	async function handleUpdate(payload: { spec: Record<string, unknown>; options?: Record<string, unknown> }) {
		if (!service?.id) return;
		isLoading.update = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(swarmService.updateService(service.id, { version: editVersion, ...payload }, envId)),
			message: m.common_update_failed({ resource: `${m.swarm_service()} "${serviceName}"` }),
			setLoadingState: (v) => (isLoading.update = v),
			onSuccess: async () => {
				toast.success(m.common_update_success({ resource: `${m.swarm_service()} "${serviceName}"` }));
				editOpen = false;
				await refreshData();
			}
		});
	}

	function handleForceUpdate() {
		// Captured now: the dialog outlives navigation to another service.
		const target = { id: service.id, envId, name: serviceName };
		confirmAndRun({
			title: m.force_update(),
			message: m.force_update_service_confirm({ name: target.name }),
			confirmLabel: m.force_update(),
			setLoading: (v) => (isLoading.forceUpdate = v),
			run: () => swarmService.forceUpdateService(target.id, target.envId),
			failureMessage: m.force_update_failed({ name: target.name }),
			onSuccess: async () => {
				toast.success(m.force_update_started({ name: target.name }));
				await refreshData();
			}
		});
	}

	function handleRollback() {
		// Captured now: the dialog outlives navigation to another service.
		const target = { id: service.id, envId, name: serviceName };
		openConfirmDialog({
			title: m.swarm_service_rollback_title(),
			message: m.swarm_service_rollback_confirm({ name: target.name }),
			confirm: {
				label: m.swarm_service_rollback(),
				destructive: false,
				action: async () => {
					isLoading.rollback = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(swarmService.rollbackService(target.id, target.envId)),
						message: m.swarm_service_rollback_failed({ name: target.name }),
						setLoadingState: (v) => (isLoading.rollback = v),
						onSuccess: async () => {
							toast.success(m.swarm_service_rollback_success({ name: target.name }));
							await refreshData();
						}
					});
				}
			}
		});
	}

	function handleDelete() {
		// Captured now: the dialog outlives navigation to another service.
		const target = { id: service.id, environmentId: envId, name: serviceName };
		confirmDeleteService(
			target,
			(loading) => (isLoading.remove = loading),
			() => {
				if (service?.id === target.id) goto(resolve('/(app)/swarm/services'));
			}
		);
	}

	async function handleScale() {
		if (!service?.id || !canScaleService) return;
		const values = scaleForm.validate();
		if (!values) return;
		const { replicas } = values;
		isLoading.scale = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(swarmService.scaleService(service.id, { replicas }, envId)),
			message: m.common_update_failed({ resource: `${m.swarm_service()} "${serviceName}"` }),
			setLoadingState: (v) => (isLoading.scale = v),
			onSuccess: async () => {
				toast.success(
					replicas === 1
						? m.swarm_service_scale_success_one({ name: serviceName })
						: m.swarm_service_scale_success({ name: serviceName, replicas })
				);
				scaleDialogOpen = false;
				await refreshData();
			}
		});
	}
</script>

{#if service}
	<TabbedPageLayout
		backUrl={resolve('/(app)/swarm/services')}
		backLabel={m.common_back()}
		{tabItems}
		{selectedTab}
		{onTabChange}
	>
		{#snippet headerInfo()}
			<div class="flex flex-wrap items-center gap-x-2 gap-y-1">
				<div class="flex min-h-9 min-w-0 items-center @max-xl:flex-wrap">
					<EnvironmentDestinationSelect value={envId} variant="prefix" readonly />
					<h1 class="min-w-0 truncate text-sm font-semibold sm:max-w-56 md:max-w-72 lg:max-w-88" title={serviceName}>
						{serviceName}
					</h1>
				</div>
				<Badge variant={getSwarmServiceModeVariant(serviceMode)} minWidth="20">
					{getSwarmServiceModeLabel(serviceMode)}
				</Badge>
				{#if showsReplicas}
					<span class="font-mono text-sm text-muted-foreground">
						{desiredReplicas}
						{m.swarm_replicas()}
					</span>
				{/if}
			</div>
		{/snippet}

		{#snippet headerActions()}
			{#if serviceActions.length > 0}
				<ActionButtonGroup buttons={serviceActions} />
			{/if}
		{/snippet}

		{#snippet tabContent(_activeTab)}
			<Tabs.Content value="overview" class="h-full">
				<ServiceOverview {service} {serviceName} {serviceImage} {labels} />
			</Tabs.Content>

			<Tabs.Content value="logs" class="h-full">
				{#if selectedTab === 'logs' || logsOpened}
					{#key `${envId}:${service.id}`}
						<ServiceLogsPanel environmentId={envId} serviceId={service.id} />
					{/key}
				{/if}
			</Tabs.Content>

			<Tabs.Content value="tasks" class="h-full">
				{#if selectedTab === 'tasks'}
					<ServiceTasksPanel environmentId={envId} {serviceName} serviceId={service.id} />
				{/if}
			</Tabs.Content>

			{#if showConfiguration}
				<Tabs.Content value="config" class="h-full">
					<ServiceConfiguration
						{envVars}
						{command}
						{args}
						{workingDir}
						{user}
						{hostname}
						{hasEnvVars}
						{hasAdvancedConfig}
					/>
				</Tabs.Content>
			{/if}

			{#if hasLabels}
				<Tabs.Content value="labels" class="h-full">
					<LabelsList {labels} />
				</Tabs.Content>
			{/if}

			{#if showNetworkTab}
				<Tabs.Content value="network" class="h-full">
					<ServiceNetwork ports={endpointPorts} networks={specNetworks} {virtualIPs} {networkDetails} />
				</Tabs.Content>
			{/if}

			{#if hasMounts}
				<Tabs.Content value="storage" class="h-full">
					<ServiceStorage {mounts} />
				</Tabs.Content>
			{/if}
		{/snippet}
	</TabbedPageLayout>

	{#if canScaleService}
		<ResponsiveDialog.Root
			bind:open={scaleDialogOpen}
			title={m.swarm_service_scale()}
			description={m.swarm_service_scale_description({ name: serviceName })}
		>
			<form class="grid gap-2 py-4" onsubmit={preventDefault(handleScale)}>
				<Label for="swarm-service-scale-replicas">{m.swarm_replicas()}</Label>
				<Input
					id="swarm-service-scale-replicas"
					type="number"
					min="0"
					step="1"
					bind:value={scaleForm.inputs.replicas.value}
					disabled={isLoading.scale}
					aria-invalid={!!scaleForm.inputs.replicas.error}
				/>
				{#if scaleForm.inputs.replicas.error}
					<p class="text-xs font-medium text-destructive">{scaleForm.inputs.replicas.error}</p>
				{/if}
			</form>

			{#snippet footer()}
				<SheetFooterActions
					onCancel={() => (scaleDialogOpen = false)}
					submitAction="base"
					submitLabel={m.swarm_service_scale()}
					submitLoading={isLoading.scale}
					submitDisabled={isLoading.scale}
					onSubmit={() => void handleScale()}
				/>
			{/snippet}
		</ResponsiveDialog.Root>
	{/if}

	{#if editOpen}
		<ServiceEditorDialog
			bind:open={editOpen}
			title={`${m.common_edit()} ${m.swarm_service()}`}
			description={serviceName}
			submitLabel={m.common_save_changes()}
			initialSpec={editSpec}
			isLoading={isLoading.update}
			onSubmit={handleUpdate}
		/>
	{/if}
{:else}
	<ResourceNotFound
		resource={m.swarm_service()}
		resourceListTitle={m.services()}
		backHref={resolve('/(app)/swarm/services')}
		onRetry={refreshData}
	/>
{/if}
