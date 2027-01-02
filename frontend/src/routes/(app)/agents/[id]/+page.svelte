<script lang="ts">
	import { refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import type { DeploymentSnippet, Environment, FeatureDisabledError } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { CopyButton } from '@getarcaneapp/ui/copy-button';
	import { Switch } from '@getarcaneapp/ui/switch';
	import * as Tabs from '@getarcaneapp/ui/tabs';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import { ActionButtonGroup, type ActionButton } from '#lib/components/action-button-group/index.js';
	import AgentCommandBlock from '#lib/components/agent-command-block.svelte';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import MetricsHistoryPanel from '#lib/components/metrics/metrics-history-panel.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import type { TabItem } from '#lib/components/tab-bar/index.js';
	import { featureDefinitions } from '#lib/config/features.js';
	import { useEasyJoinCandidates } from '#lib/hooks/use-easy-join-candidates.svelte.js';
	import { useUnsavedChangesGuard } from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import {
		AlertIcon,
		ResetIcon,
		ConnectionIcon,
		EnvironmentsIcon,
		SettingsIcon,
		InfoIcon,
		JobsIcon,
		StatsIcon
	} from '#lib/icons/index.js';
	import TabbedPageLayout from '#lib/layouts/tabbed-page-layout.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { environmentDetailQuery } from '#lib/query/environments.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { environmentVersionInfoQuery } from '#lib/query/system.js';
	import { environmentManagementService } from '#lib/services/env-mgmt-service.js';
	import { settingsService } from '#lib/services/settings-service.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import { featureStore } from '#lib/stores/features.store.svelte.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission, isGlobalAdmin } from '#lib/utils/auth.js';
	import { createDashboardWidget, pinDashboardAction } from '#lib/utils/dashboard-layout.js';
	import { getEnvironmentStatusLabel, isEnvironmentOnline, resolveEnvironmentStatus } from '#lib/utils/docker.js';
	import { changedFields } from '#lib/utils/payload.js';
	import { createSettingsForm } from '#lib/utils/settings-form.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import EditableName from '../../projects/components/editable-name.svelte';
	import EasyJoinDialog from '../../swarm/cluster/components/easy-join-dialog.svelte';
	import ConnectionAgentTab from './components/connection-agent-tab.svelte';
	import EngineInfoTab from './components/engine-info-tab.svelte';
	import { environmentFormSchema, type EnvironmentFormValues } from './components/environment-form-schema';
	import EnvironmentJobHistoryTab from './components/environment-job-history-tab.svelte';
	import EnvironmentStatusSummary from './components/environment-status-summary.svelte';
	import FailoverTab from './components/failover-tab.svelte';

	let { data } = $props();
	let { settings, versionInformation } = $derived(data);
	const swarmActive = $derived(data.swarmActive === true);
	let lastEnvironment: Environment | undefined;
	let loadedEnvironment = $derived((lastEnvironment = data.environment ?? lastEnvironment));
	const environmentQuery = createQuery(() => environmentDetailQuery(loadedEnvironment.id));
	const environment = $derived(environmentQuery.data ?? loadedEnvironment);
	const liveEnvironment = $derived(
		environment.id === '0' ? undefined : environmentStore.available.find((env) => env.id === environment.id)
	);
	let runtimeEnvironment: Environment = $derived.by(() => {
		if (!liveEnvironment) {
			return environment;
		}
		return {
			...liveEnvironment,
			agentMTLSCertificate: environment.agentMTLSCertificate
		};
	});
	const queryClient = useQueryClient();

	let isRefreshing = $state(false);
	let isTestingConnection = $state(false);
	let isSyncing = $state(false);
	let isRestartingTunnel = $state(false);
	let isGeneratingToken = $state(false);
	let generatedEnrollment = $state.raw<DeploymentSnippet | null>(null);
	let easyJoinDialogOpen = $state(false);
	let easyJoinSession = $state(0);
	let nameInputRef = $state<HTMLInputElement | null>(null);
	const easyJoinCandidates = useEasyJoinCandidates();

	let currentStatus = $derived(resolveEnvironmentStatus(runtimeEnvironment));
	let isCurrentlyOnline = $derived(isEnvironmentOnline(runtimeEnvironment));

	// The detail query can resolve before the agent appears in the live list.
	const onlineAgentId = $derived(liveEnvironment?.enabled && isCurrentlyOnline ? liveEnvironment.id : undefined);
	$effect(() => {
		const id = onlineAgentId;
		if (id) untrack(() => void featureStore.load([id]));
	});

	const versionQuery = createQuery(() => {
		const environmentId = environment.id;
		return {
			...environmentVersionInfoQuery(environmentId),
			enabled: environmentId !== '0' && isCurrentlyOnline,
			retry: false
		};
	});
	const remoteVersion = $derived(versionQuery.data ?? null);
	const isLoadingVersion = $derived(versionQuery.isFetching);

	let showSettingsAction = $derived(
		runtimeEnvironment.enabled && hasPermission('environment-settings:read', environment.id)
	);
	let showEngineTab = $derived(runtimeEnvironment.enabled && hasPermission('system:read', environment.id));
	let showHistoryTab = $derived(runtimeEnvironment.enabled && hasPermission('jobs:list', environment.id));
	const podmanStatus = $derived(
		hasPermission('podman:read', environment.id) ? data.podmanStatuses?.[environment.id] : undefined
	);
	const podmanUnavailableReason = $derived(
		hasPermission('podman:read', environment.id) ? data.podmanUnavailableReasons?.[environment.id] : undefined
	);
	let hasMTLSAssets = $derived(Boolean(runtimeEnvironment.agentMTLSCertificate));
	let canPairEnvironments = $derived(hasPermission('environments:pair', environment.id));
	let showMTLSDownloads = $derived(
		canPairEnvironments &&
			runtimeEnvironment.id !== '0' &&
			(runtimeEnvironment.agentSecurityMode === 'mtls' || hasMTLSAssets)
	);
	let canEasyJoin = $derived(
		runtimeEnvironment.id !== '0' &&
			runtimeEnvironment.enabled &&
			isCurrentlyOnline &&
			easyJoinCandidates.isCandidate(runtimeEnvironment.id)
	);
	let headerActions = $derived.by((): ActionButton[] => {
		const actions: ActionButton[] = [];
		if (hasChanges) {
			actions.push({
				id: 'reset',
				action: 'base',
				placement: 'primary',
				label: m.common_reset(),
				onclick: resetForm,
				disabled: settingsForm.isLoading,
				icon: ResetIcon
			});
		}
		actions.push({
			id: 'save',
			action: 'save',
			placement: 'primary',
			label: m.common_save(),
			loadingLabel: m.common_saving(),
			onclick: saveForm,
			disabled: !hasChanges || settingsForm.isLoading,
			loading: settingsForm.isLoading
		});
		if (showSettingsAction) {
			actions.push({
				id: 'settings',
				action: 'base',
				label: m.settings(),
				href: resolve(`/(app)/settings/docker?env=${encodeURIComponent(environment.id)}`),
				icon: SettingsIcon
			});
		}
		actions.push({
			id: 'test',
			action: 'test',
			label: m.test_connection(),
			onclick: testConnection,
			disabled: isTestingConnection,
			loading: isTestingConnection
		});
		if (
			environment.id !== '0' &&
			runtimeEnvironment.connected &&
			hasPermission('environments:restart', environment.id)
		) {
			actions.push({
				id: 'restart-tunnel',
				action: 'restart',
				label: m.restart_tunnel(),
				onclick: restartTunnel,
				disabled: isRestartingTunnel,
				loading: isRestartingTunnel
			});
		}
		actions.push({
			id: 'refresh',
			action: 'refresh',
			placement: 'secondary',
			iconOnly: true,
			label: m.common_refresh(),
			onclick: refreshEnvironment,
			disabled: isRefreshing,
			loading: isRefreshing
		});
		if (environment.id !== '0' && hasPermission('environments:sync', environment.id)) {
			actions.push({
				id: 'sync',
				action: 'sync',
				label: m.resource_sync_cap(),
				onclick: syncEnvironment,
				disabled: isSyncing,
				loading: isSyncing
			});
		}
		actions.push(
			pinDashboardAction('pin-dashboard', m.pin_to_dashboard(), () =>
				createDashboardWidget('environment', { environmentIds: [environment.id] })
			)
		);
		if (canEasyJoin) {
			actions.push({
				id: 'easy-join',
				action: 'create',
				label: m.swarm_easy_join_action(),
				onclick: () => {
					easyJoinSession += 1;
					easyJoinDialogOpen = true;
				},
				icon: ConnectionIcon
			});
		}

		return actions;
	});

	const tabItems = $derived.by((): TabItem[] => {
		const items: TabItem[] = [];

		// The local environment is the manager itself, so it has no connection to show.
		if (runtimeEnvironment.id !== '0') {
			items.push({
				value: 'connection',
				label: m.connection_agent(),
				icon: ConnectionIcon
			});
			items.push({
				value: 'failover',
				label: m.failover(),
				icon: EnvironmentsIcon
			});
		}
		items.push({
			value: 'features',
			label: m.features_title(),
			icon: SettingsIcon
		});

		if (showEngineTab) {
			items.push({ value: 'metrics', label: m.containers_nav_metrics(), icon: StatsIcon });
			items.push({ value: 'engine', label: m.engine(), icon: InfoIcon });
		}

		if (showHistoryTab) {
			items.push({ value: 'history', label: m.history(), icon: JobsIcon });
		}

		return items;
	});

	const urlTab = useUrlTab({
		validTabs: () => tabItems.map((tab) => tab.value),
		defaultTab: () => tabItems[0]?.value ?? 'features'
	});
	const activeTab = $derived(urlTab.value);

	const currentSettings = $derived<EnvironmentFormValues>({
		featureVulnerabilityManagementEnabled: Boolean(settings?.values.featureVulnerabilityManagementEnabled),
		featureSwarmEnabled: Boolean(settings?.values.featureSwarmEnabled),
		metricsEnabled: Boolean(settings?.values.metricsEnabled),
		dockerDiskUsageEnabled: Boolean(settings?.values.dockerDiskUsageEnabled),
		containerStatsEnabled: Boolean(settings?.values.containerStatsEnabled),
		name: environment.name,
		enabled: environment.enabled,
		failover: environment.failover
	});

	let lastEdits: Partial<EnvironmentFormValues> = {};
	let edits = $derived.by(() => {
		const pending = { ...lastEdits };
		if (pending.name === currentSettings.name) delete pending.name;
		if (pending.enabled === currentSettings.enabled) delete pending.enabled;
		if (pending.failover === currentSettings.failover) delete pending.failover;
		if (settings) {
			for (const { settingKey } of featureDefinitions) {
				if (pending[settingKey] === currentSettings[settingKey]) delete pending[settingKey];
			}
		}
		lastEdits = pending;
		return pending;
	});
	const formValues = $derived<EnvironmentFormValues>({ ...currentSettings, ...edits });
	const hasChanges = $derived(JSON.stringify(formValues) !== JSON.stringify(currentSettings));

	function setField<K extends keyof EnvironmentFormValues>(key: K, value: EnvironmentFormValues[K]) {
		const { [key]: _, ...otherEdits } = edits;
		lastEdits = value === currentSettings[key] ? otherEdits : { ...edits, [key]: value };
		edits = lastEdits;
	}

	async function saveEnvironmentSettings(formData: EnvironmentFormValues) {
		const environmentId = environment.id;
		const changedFeatures = featureDefinitions.filter(
			(feature) => formData[feature.settingKey] !== currentSettings[feature.settingKey]
		);
		if (
			changedFeatures.length > 0 &&
			(!hasPermission('environment-settings:update', environmentId) ||
				changedFeatures.some((feature) => !featureStore.isSupported(feature.id, environmentId)))
		) {
			throw new Error(m.features_unavailable());
		}
		const update = changedFields(environment, {
			name: formData.name,
			enabled: formData.enabled,
			failover: formData.failover
		});
		if (Object.keys(update).length > 0) {
			const result = await tryCatch(environmentManagementService.update(environmentId, update));
			if (result.error) {
				throw new Error(result.error.message);
			}
			queryClient.setQueryData(environmentDetailQuery(environmentId).queryKey, result.data);
			await queryClient.invalidateQueries({ queryKey: queryKeys.environments.failover(environmentId) });
		}
		if (settings && changedFeatures.length > 0) {
			await settingsService.updateSettingsForEnvironment(
				environmentId,
				settings,
				Object.fromEntries(changedFeatures.map((feature) => [feature.settingKey, formData[feature.settingKey]]))
			);
			await featureStore.refresh([environmentId]);
			if (featureStore.status(environmentId) !== 'ready') throw new Error(m.features_unavailable());
			const overridden = changedFeatures.find(
				(feature) => featureStore.isEnabled(feature.id, environmentId) !== formData[feature.settingKey]
			);
			if (overridden) throw new Error(featureOverrideMessage(overridden.id));
		}

		// The root load's refresh re-reads the environment list into the store.
		await queryClient.invalidateQueries({
			queryKey: queryKeys.environments.all
		});
		await refreshEnvironment();
	}

	function featureOverrideMessage(id: FeatureDisabledError['feature']): string {
		switch (id) {
			case 'dockerDiskUsage':
				return m.setting_lock_env_description({ envName: 'ARCANE_DOCKER_DISK_USAGE_ENABLED' });
			case 'containerStats':
				return m.setting_lock_env_description({ envName: 'ARCANE_CONTAINER_STATS_ENABLED' });
			case 'metricsHistory':
				return m.metrics_environment_override();
			case 'swarm':
				return m.features_swarm_environment_override();
			case 'vulnerabilityManagement':
				return m.features_environment_override();
		}
	}

	function featureSwitchDisabled(id: FeatureDisabledError['feature']): boolean {
		return (
			!isCurrentlyOnline ||
			!settings ||
			settings.readOnly ||
			!hasPermission('environment-settings:update', environment.id) ||
			!featureStore.isSupported(id, environment.id)
		);
	}

	const { form, formInputs, settingsForm, resetForm, onSubmit } = untrack(() =>
		createSettingsForm({
			schema: environmentFormSchema,
			currentSettings,
			getCurrentSettings: () => currentSettings,
			onSave: saveEnvironmentSettings,
			successMessage: m.common_update_success({
				resource: m.resource_environment_cap()
			}),
			errorMessage: m.common_update_failed({
				resource: m.resource_environment()
			}),
			onSuccess: () => {
				const { name: _, ...unsavedEdits } = edits;
				lastEdits = unsavedEdits;
				edits = lastEdits;
			},
			onReset: () => {
				lastEdits = {};
				edits = lastEdits;
				toast.info(m.changes_reset());
			}
		})
	);

	function saveForm() {
		form.reset(formValues);
		return onSubmit();
	}

	useUnsavedChangesGuard(() => hasChanges);

	async function reloadEnvironmentData() {
		await featureStore.refresh([environment.id]);
		if (environment.id !== '0' && isCurrentlyOnline) await versionQuery.refetch();
		await refreshAll();
	}

	async function refreshEnvironment() {
		if (isRefreshing) return;
		try {
			isRefreshing = true;
			const reloaded = await tryCatch(reloadEnvironmentData());
			if (reloaded.error !== null) {
				console.error('Failed to refresh environment:', reloaded.error);
				toast.error(
					m.common_refresh_failed({
						resource: m.resource_environment()
					})
				);
			}
		} finally {
			isRefreshing = false;
		}
	}

	async function syncEnvironment() {
		if (isSyncing) return;
		try {
			isSyncing = true;
			const synced = await tryCatch(environmentManagementService.sync(environment.id));
			if (synced.error !== null) {
				console.error('Failed to sync environment:', synced.error);
				toast.error(m.sync_environment_failed(), { description: extractApiErrorMessage(synced.error) });
				return;
			}
			toast.success(m.sync_environment_success());
		} finally {
			isSyncing = false;
		}
	}

	async function runConnectionTest() {
		const result = await environmentManagementService.testConnection(environment.id);

		if (result.status === 'online') {
			toast.success(m.environments_test_connection_success());
		} else {
			toast.error(m.environments_test_connection_error());
		}

		await refreshAll();
	}

	async function testConnection() {
		if (isTestingConnection) return;
		try {
			isTestingConnection = true;
			const tested = await tryCatch(runConnectionTest());
			if (tested.error !== null) {
				toast.error(m.environments_test_connection_failed(), {
					description: extractApiErrorMessage(tested.error)
				});
			}
		} finally {
			isTestingConnection = false;
		}
	}

	function restartTunnel() {
		if (isRestartingTunnel) return;
		openConfirmDialog({
			title: m.restart_tunnel(),
			message: m.restart_tunnel_confirm_description(),
			confirm: {
				label: m.restart_tunnel(),
				destructive: true,
				button: 'restart',
				action: async () => {
					isRestartingTunnel = true;
					const result = await tryCatch(environmentManagementService.restartTunnel(environment.id));
					isRestartingTunnel = false;
					if (result.error !== null) {
						toast.error(m.restart_tunnel_failed(), {
							description: extractApiErrorMessage(result.error)
						});
						return;
					}
					if (result.data.reconnected) {
						toast.success(m.restart_tunnel_success());
					} else {
						toast.info(m.restart_tunnel_pending());
					}
					await refreshAll();
				}
			}
		});
	}

	function generateEnrollmentToken() {
		openConfirmDialog({
			title: m.generate_enrollment_token(),
			message: m.generate_enrollment_token_dialog_message(),
			confirm: {
				label: m.generate_enrollment_token(),
				destructive: true,
				button: 'confirm',
				action: async () => {
					isGeneratingToken = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(environmentManagementService.generateDeploymentSnippets(environment.id)),
						message: m.common_action_failed(),
						setLoadingState: (value) => (isGeneratingToken = value),
						onSuccess: (snippets) => {
							generatedEnrollment = snippets;
						}
					});
				}
			}
		});
	}
</script>

{#snippet settingsOffline()}
	<EmptyState
		icon={ConnectionIcon}
		title={m.environments_settings_offline_title()}
		description={m.environments_settings_offline_description()}
		actionLabel={isTestingConnection ? undefined : m.test_connection()}
		onAction={testConnection}
	/>
{/snippet}

{#snippet enabledIndicator()}
	<label for="env-enabled-header" class="flex shrink-0 cursor-pointer items-center gap-2 text-sm">
		<span class="hidden sm:inline">{formValues.enabled ? m.common_enabled() : m.common_disabled()}</span>
		<Switch id="env-enabled-header" bind:checked={() => formValues.enabled, (value) => setField('enabled', value)} />
	</label>
{/snippet}

{#snippet environmentHeader()}
	<div class="flex min-w-0 flex-col gap-1">
		<div class="flex min-h-9 min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
			<EditableName
				bind:value={() => formValues.name, (value) => setField('name', value)}
				bind:ref={nameInputRef}
				variant="inline"
				error={formInputs.name.error ?? undefined}
				originalValue={environment.name}
				placeholder={m.environments_name_placeholder()}
				class="max-w-56 min-w-0 sm:max-w-80 md:max-w-104"
			/>
			<EnvironmentStatusSummary
				environment={runtimeEnvironment}
				{currentStatus}
				{isLoadingVersion}
				{remoteVersion}
				{versionInformation}
			/>
		</div>
		{#if formInputs.name.error}
			<p class="px-1 text-xs font-medium text-destructive">{formInputs.name.error}</p>
		{/if}
		{@render apiUrlLine()}
	</div>
{/snippet}

{#snippet apiUrlLine()}
	<div class="flex min-w-0 items-center gap-1">
		<span class="block min-w-0 truncate px-1 font-mono text-xs text-muted-foreground">{environment.apiUrl}</span>
		<CopyButton text={environment.apiUrl} size="icon" class="size-6 shrink-0" />
		<span class="shrink-0 font-mono text-xs text-muted-foreground/70">#{environment.id}</span>
	</div>
{/snippet}

{#snippet environmentHeaderActions()}
	{#if hasChanges}
		<span class="hidden text-xs text-warning md:inline">{m.common_unsaved_changes()}</span>
	{/if}
	{#if environment.id !== '0'}
		{@render enabledIndicator()}
	{/if}
	<ActionButtonGroup buttons={headerActions} />
{/snippet}

{#snippet environmentSubHeader()}
	{#if !environment.enabled || !isCurrentlyOnline || !settings}
		<div class="flex items-start gap-3 rounded-lg border border-warning/30 bg-warning/10 p-4 text-warning">
			<AlertIcon class="mt-0.5 size-5 shrink-0 text-warning" />
			<div class="flex-1 space-y-1">
				<p class="text-sm font-medium">
					{#if !environment.enabled}
						{m.environments_warning_disabled()}
					{:else if !isCurrentlyOnline}
						{m.common_status()}: {getEnvironmentStatusLabel(currentStatus)}
					{:else if !settings}
						{m.environments_warning_no_settings()}
					{/if}
				</p>
			</div>
		</div>
	{/if}
	{#if generatedEnrollment}
		{const commands = $derived((showMTLSDownloads && generatedEnrollment.mtls) || generatedEnrollment)}
		<div class="rounded-lg border border-success/30 bg-success/10 p-4 text-success">
			<div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
				<div class="min-w-0 flex-1 space-y-2">
					<p class="text-sm font-medium">{m.enrollment_token()}</p>
					<div class="flex items-center gap-2">
						<code class="flex-1 rounded-md bg-background/70 px-3 py-2 font-mono text-sm break-all">
							{generatedEnrollment.enrollmentToken}
						</code>
						<CopyButton text={generatedEnrollment.enrollmentToken} size="icon" class="size-8 shrink-0" />
					</div>
					<p class="text-sm">{m.enrollment_token_single_use_description()}</p>
					<AgentCommandBlock
						dockerRunLabel={m.docker_run_command()}
						dockerRun={commands.dockerRun}
						dockerComposeLabel={m.common_docker_compose()}
						dockerCompose={commands.dockerCompose}
						installCommandLabel={m.interactive_installer()}
						installCommand={commands.installCommand}
					/>
				</div>

				<ArcaneButton
					action="base"
					tone="outline"
					onclick={() => (generatedEnrollment = null)}
					customLabel={m.common_dismiss()}
					class="shrink-0"
				/>
			</div>
		</div>
	{/if}
{/snippet}

<!-- The compact header stays sticky; the floating pill would leave an empty band in its place. -->
<TabbedPageLayout
	backUrl={resolve('/(app)/agents')}
	backLabel={m.common_back()}
	{tabItems}
	selectedTab={activeTab}
	onTabChange={urlTab.select}
	showFloatingHeader={false}
>
	{#snippet headerInfo()}
		{@render environmentHeader()}
	{/snippet}

	{#snippet headerActions()}
		{@render environmentHeaderActions()}
	{/snippet}

	{#snippet subHeader()}
		{@render environmentSubHeader()}
	{/snippet}

	{#snippet tabContent()}
		<Tabs.Content value="features">
			<SettingsSection
				id="features"
				title={m.features_title()}
				description={
					featureDefinitions.some((feature) => !featureStore.isSupported(feature.id, environment.id))
						? m.features_unsupported()
						: undefined
				}
			>
				{#if featureStore.status(environment.id) === 'ready'}
					<SettingsRow
						for="vulnerability-management"
						label={m.features_vulnerability_management()}
						description={m.features_vulnerability_description()}
						error={formInputs.featureVulnerabilityManagementEnabled.error}
						layout="switch"
					>
						{#snippet children({ describedBy, errorId })}
							<Switch
								id="vulnerability-management"
								bind:checked={
									() => formValues.featureVulnerabilityManagementEnabled,
									(value) => setField('featureVulnerabilityManagementEnabled', value)
								}
								disabled={featureSwitchDisabled('vulnerabilityManagement')}
								aria-invalid={!!formInputs.featureVulnerabilityManagementEnabled.error}
								aria-describedby={describedBy}
								aria-errormessage={errorId}
							/>
						{/snippet}
					</SettingsRow>
					<SettingsRow
						for="metrics-enabled"
						label={m.metrics_history()}
						description={m.metrics_history_description()}
						error={formInputs.metricsEnabled.error}
						layout="switch"
					>
						{#snippet children({ describedBy, errorId })}
							<Switch
								id="metrics-enabled"
								bind:checked={() => formValues.metricsEnabled, (value) => setField('metricsEnabled', value)}
								disabled={featureSwitchDisabled('metricsHistory')}
								aria-invalid={!!formInputs.metricsEnabled.error}
								aria-describedby={describedBy}
								aria-errormessage={errorId}
							/>
						{/snippet}
					</SettingsRow>
					{#each
						featureDefinitions.filter(
							(feature) => feature.id === 'dockerDiskUsage' || feature.id === 'containerStats'
						) as feature (feature.id)
					}
						<SettingsRow
							for={feature.id}
							label={feature.id === 'dockerDiskUsage' ? m.docker_disk_usage() : m.container_stats()}
							description={
								feature.id === 'dockerDiskUsage' ? m.docker_disk_usage_description() : m.container_stats_description()
							}
							lock={settings?.meta[feature.settingKey]}
							error={formInputs[feature.settingKey].error}
							layout="switch"
						>
							{#snippet children({ describedBy, errorId })}
								<Switch
									id={feature.id}
									bind:checked={() => formValues[feature.settingKey], (value) => setField(feature.settingKey, value)}
									disabled={featureSwitchDisabled(feature.id)}
									aria-invalid={!!formInputs[feature.settingKey].error}
									aria-describedby={describedBy}
									aria-errormessage={errorId}
								/>
							{/snippet}
						</SettingsRow>
					{/each}
					{#if swarmActive}
						<!-- An active cluster keeps Swarm on, so the stored toggle is shown locked. -->
						<SettingsRow for="swarm" label={m.swarm()} description={m.features_swarm_locked()} layout="switch">
							{#snippet children({ describedBy })}
								<Switch id="swarm" checked={true} disabled aria-describedby={describedBy} />
							{/snippet}
						</SettingsRow>
					{:else}
						<SettingsRow
							for="swarm"
							label={m.swarm()}
							description={m.features_swarm_description()}
							error={formInputs.featureSwarmEnabled.error}
							layout="switch"
						>
							{#snippet children({ describedBy, errorId })}
								<Switch
									id="swarm"
									bind:checked={() => formValues.featureSwarmEnabled, (value) => setField('featureSwarmEnabled', value)}
									disabled={featureSwitchDisabled('swarm')}
									aria-invalid={!!formInputs.featureSwarmEnabled.error}
									aria-describedby={describedBy}
									aria-errormessage={errorId}
								/>
							{/snippet}
						</SettingsRow>
					{/if}
				{:else}
					<div class="flex flex-col items-start gap-3 px-5 py-4">
						<p role="status" class="text-sm text-muted-foreground">
							{m.features_unavailable()}
						</p>
						<ArcaneButton action="base" customLabel={m.common_retry()} onclick={refreshEnvironment} />
					</div>
				{/if}
			</SettingsSection>
		</Tabs.Content>

		{#if showEngineTab}
			<Tabs.Content value="metrics">
				{#if activeTab === 'metrics'}
					{#if isCurrentlyOnline}
						<MetricsHistoryPanel environmentId={environment.id} target={{ kind: 'host' }} />
					{:else}
						{@render settingsOffline()}
					{/if}
				{/if}
			</Tabs.Content>

			<Tabs.Content value="engine">
				{#if isCurrentlyOnline}
					<EngineInfoTab environmentId={environment.id} {podmanStatus} {podmanUnavailableReason} />
				{:else}
					{@render settingsOffline()}
				{/if}
			</Tabs.Content>
		{/if}

		{#if showHistoryTab}
			<Tabs.Content value="history">
				<EnvironmentJobHistoryTab environmentId={environment.id} />
			</Tabs.Content>
		{/if}

		{#if runtimeEnvironment.id !== '0'}
			<Tabs.Content value="connection">
				<ConnectionAgentTab
					environment={runtimeEnvironment}
					{currentStatus}
					{showMTLSDownloads}
					{isGeneratingToken}
					onGenerateEnrollmentToken={generateEnrollmentToken}
				/>
			</Tabs.Content>
			<Tabs.Content value="failover">
				<FailoverTab
					environmentId={environment.id}
					saved={environment.failover}
					disabled={!isGlobalAdmin()}
					bind:enabled={() => formValues.failover, (value) => setField('failover', value)}
				/>
			</Tabs.Content>
		{/if}
	{/snippet}
</TabbedPageLayout>

{#key `${easyJoinSession}:${easyJoinCandidates.managerFor(runtimeEnvironment.id)}`}
	<EasyJoinDialog
		bind:open={easyJoinDialogOpen}
		managerEnvironmentId={easyJoinCandidates.managerFor(runtimeEnvironment.id)}
		targetEnvironmentId={runtimeEnvironment.id}
		onComplete={easyJoinCandidates.refresh}
	/>
{/key}
