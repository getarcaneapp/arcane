<script lang="ts">
	import { page } from '$app/state';
	import type { ContainerSummary, JobScheduleConfig } from '@getarcaneapp/types';
	import { Input } from '@getarcaneapp/ui/input';
	import { Switch } from '@getarcaneapp/ui/switch';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import type { Snippet } from 'svelte';

	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import JobScheduleButton from '#lib/components/job-card/job-schedule-button.svelte';
	import JobScheduleDialog from '#lib/components/job-card/job-schedule-dialog.svelte';
	import { scheduleLabel } from '#lib/components/job-card/job-status.js';
	import MixedValuesPopover from '#lib/components/settings/mixed-values-popover.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { ClockIcon, EditIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { containerListQuery } from '#lib/query/containers.js';
	import { jobAutomationsQuery, jobSchedulesQuery } from '#lib/query/jobs.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { jobScheduleService } from '#lib/services/job-schedule-service.js';
	import { featureStore } from '#lib/stores/features.store.svelte.js';
	import type { FormInput } from '#lib/types/ui/form.js';
	import type { MixedSettingValue } from '#lib/types/ui/settings.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { AUTO_UPDATE_LABEL, UPDATE_CHECK_LABEL, UPDATE_DELAY_LABEL } from '#lib/utils/container-auto-update.js';
	import { AUTO_HEAL_LABEL, isContainerLabelDisabled, isContainerLabelEnabled } from '#lib/utils/container-labels.js';
	import { actAcrossEnvironments, limitEnvironments, listScopes, throwIfAllFailed } from '#lib/utils/environments.js';
	import { trySync } from '#lib/utils/try-catch.js';

	import SettingsSidebar, { sidebarItem } from '../settings-sidebar.svelte';
	import AutomationScope from './automation-scope.svelte';
	import NumberSettingRow from './number-setting-row.svelte';
	import type { AutomationsTabProps } from './tab-props';

	type ScheduleKey = keyof Pick<
		JobScheduleConfig,
		| 'pollingInterval'
		| 'autoUpdateInterval'
		| 'scheduledPruneInterval'
		| 'vulnerabilityScanInterval'
		| 'imageAutoPatchInterval'
		| 'autoHealInterval'
	>;

	type Automation = {
		key:
			| 'pollingEnabled'
			| 'autoUpdate'
			| 'scheduledPruneEnabled'
			| 'vulnerabilityScanEnabled'
			| 'imageAutoPatchEnabled'
			| 'autoHealEnabled';
		schedule: ScheduleKey;
		id: string;
		label: string;
		description: string;
		options?: Snippet;
		visible?: boolean;
		error?: string | null;
	};

	type ContainerListKey = 'autoUpdateExcludedContainers' | 'autoHealExcludedContainers';
	type ContainerModeKey = 'autoUpdateMode' | 'autoHealMode';
	type ContainerMode = 'exclude' | 'include';
	type ClearedList = { list: string; mode: ContainerMode | null };

	type LabelState = {
		hint: string;
		selected: boolean;
	};

	let { formInputs = $bindable(), mixed, lock, environments, containerModes }: AutomationsTabProps = $props();

	const queryClient = useQueryClient();
	const vulnerabilityManagementEnabled = $derived(
		environments.some((environment) => featureStore.isEnabled('vulnerabilityManagement', environment.id))
	);

	const scheduleQuery = createQuery(() => jobSchedulesQuery(environments));
	const schedulesByEnvironment = $derived(
		new Map((scheduleQuery.data?.byEnvironment ?? []).map(({ environment, data }) => [environment.id, data]))
	);

	const jobListEnvironments = $derived(
		environments.filter((environment) => hasPermission('jobs:list', environment.id))
	);
	const jobListQuery = createQuery(() => ({
		...jobAutomationsQuery(jobListEnvironments),
		enabled: jobListEnvironments.length > 0
	}));
	const scheduleTimezone = $derived(
		[
			...new Set((jobListQuery.data?.byEnvironment ?? []).flatMap(({ data }) => (data.timezone ? [data.timezone] : [])))
		].join(', ')
	);

	const canEditSchedules = $derived(environments.every((environment) => hasPermission('jobs:update', environment.id)));
	const containerEnvironments = $derived(
		environments.filter((environment) => hasPermission('containers:list', environment.id))
	);

	// Keep independently locked or mixed settings editable through their own controls.
	const combineDeployment = $derived(
		!!formInputs.imageAutoPatchApproval &&
			!!formInputs.imageAutoPatchDeploy &&
			!lock('imageAutoPatchDeploy')?.locked &&
			!lock('imageAutoPatchApproval')?.locked &&
			!mixed('imageAutoPatchDeploy') &&
			!mixed('imageAutoPatchApproval')
	);
	const deploymentMode = $derived.by(() => {
		if (!formInputs.imageAutoPatchDeploy?.value) return 'build';
		return formInputs.imageAutoPatchApproval?.value ? 'approval' : 'automatic';
	});
	const deploymentOptions = [
		{ value: 'build', label: m.patch_only(), description: m.patch_only_description() },
		{ value: 'approval', label: m.require_approval(), description: m.require_patch_approval_description() },
		{ value: 'automatic', label: m.deploy_automatically(), description: m.deploy_patched_images_description() }
	];
	const jobs = $derived<Automation[]>([
		{
			key: 'pollingEnabled',
			id: 'image-update-watcher',
			label: m.image_update_watcher(),
			description: m.image_update_watcher_description(),
			schedule: 'pollingInterval',
			options: pollingOptions,
			error: formInputs.githubToken.error
		},
		{
			key: 'autoUpdate',
			id: 'auto-update',
			label: m.auto_update(),
			description: m.auto_update_description(),
			schedule: 'autoUpdateInterval',
			options: autoUpdateOptions,
			error: formInputs.autoUpdateDelay.error
		},
		{
			key: 'scheduledPruneEnabled',
			id: 'scheduled-prune',
			label: m.scheduled_prune(),
			description: m.scheduled_prune_description(),
			schedule: 'scheduledPruneInterval'
		},
		{
			key: 'vulnerabilityScanEnabled',
			id: 'vulnerability-scan',
			label: m.activity_type_vulnerability_scan(),
			description: m.vulnerability_scan_description(),
			schedule: 'vulnerabilityScanInterval',
			visible: vulnerabilityManagementEnabled,
			error: formInputs.vulnerabilityRiskAlertThreshold?.error
		},
		{
			key: 'imageAutoPatchEnabled',
			id: 'image-patching',
			label: m.security_image_auto_patch_enabled_label(),
			description: m.security_image_auto_patch_enabled_description(),
			schedule: 'imageAutoPatchInterval',
			visible: vulnerabilityManagementEnabled && !!formInputs.imageAutoPatchEnabled,
			options: patchOptions
		},
		{
			key: 'autoHealEnabled',
			id: 'auto-heal',
			label: m.notifications_test_auto_heal_notification(),
			description: m.auto_heal_description(),
			schedule: 'autoHealInterval',
			options: autoHealOptions,
			error: formInputs.autoHealMaxRestarts.error || formInputs.autoHealRestartWindow.error
		}
	]);
	const visibleJobs = $derived(jobs.filter((job) => job.visible !== false));
	const selected = $derived(visibleJobs.find((job) => page.url.hash === `#${job.id}`) ?? visibleJobs[0]);
	let updateOpen = $state(false);
	let healOpen = $state(false);
	const containersQuery = createQuery(() => ({
		...containerListQuery(containerEnvironments.map((environment) => environment.id).join(','), containerEnvironments, {
			pagination: { page: 1, limit: -1 }
		}),
		enabled: containerEnvironments.length > 0 && (updateOpen || healOpen)
	}));

	const containersError = $derived(
		containersQuery.error ??
			trySync(() =>
				throwIfAllFailed(
					containersQuery.data?.failedEnvironments ?? [],
					limitEnvironments(containerEnvironments).included.length
				)
			).error
	);

	const containers = $derived([
		...new Map((containersQuery.data?.data ?? []).map((container) => [containerName(container), container])).values()
	]);
	// Rows merge same-named containers from several environments, so a label only decides a row when all of them carry it.
	const containersByName = $derived(Map.groupBy(containersQuery.data?.data ?? [], containerName));

	let scheduleTarget = $state.raw<{ key: ScheduleKey; name: string; value?: string } | null>(null);
	let scheduleOpen = $state(false);

	// Agents that predate the mode settings do not report them, so their inputs can be missing.
	const autoUpdateMode = $derived<FormInput<ContainerMode | null> | undefined>(formInputs.autoUpdateMode);
	const autoHealMode = $derived<FormInput<ContainerMode | null> | undefined>(formInputs.autoHealMode);
	const autoUpdateIncludeMode = $derived(autoUpdateMode?.value === 'include');
	const autoHealIncludeMode = $derived(autoHealMode?.value === 'include');
	// Older agents read a shared list as an exclusion list, so the mode is only offered when every selected
	// environment supports it, and the list stays read-only then while any environment uses include mode.
	const modesPartlySupported = $derived(!containerModes.every && containerModes.some);
	// While the selected environments use different modes the list means different things for them.
	const autoUpdateModeMixed = $derived(containerModes.every && autoUpdateMode?.value == null);
	const autoHealModeMixed = $derived(containerModes.every && autoHealMode?.value == null);
	const autoUpdateListLocked = $derived(
		autoUpdateModeMixed || (modesPartlySupported && containerModes.autoUpdateInclude)
	);
	const autoHealListLocked = $derived(autoHealModeMixed || (modesPartlySupported && containerModes.autoHealInclude));
	const containerModeOptions = [
		{ value: 'exclude', label: m.all_except_the_listed_ones() },
		{ value: 'include', label: m.only_the_listed_ones() }
	];
	// Switching the mode gives a list the opposite meaning, so it is cleared and restored if the switch is undone.
	let clearedLists = $state.raw<Partial<Record<ContainerListKey, ClearedList>>>({});
	// A list that differs between environments or is set by an environment variable cannot be cleared with the
	// mode change, so the mode stays as it is until the list can change too.
	const autoUpdateModeBlocked = $derived(modeBlocked('autoUpdateExcludedContainers'));
	const autoHealModeBlocked = $derived(modeBlocked('autoHealExcludedContainers'));
	const autoUpdateListInfo = $derived(
		[
			m.auto_update_check_label_hint({ label: `${UPDATE_CHECK_LABEL}=false` }),
			autoUpdateIncludeMode ? m.dependent_containers_restart_hint() : ''
		]
			.filter(Boolean)
			.join('\n\n')
	);
	const autoUpdateListHelp = $derived(
		[
			clearedHint('autoUpdateExcludedContainers', autoUpdateMode?.value),
			autoUpdateModeMixed ? m.mixed_modes_list_hint() : ''
		]
			.filter(Boolean)
			.join(' ') || undefined
	);
	const autoHealListHelp = $derived(
		[clearedHint('autoHealExcludedContainers', autoHealMode?.value), autoHealModeMixed ? m.mixed_modes_list_hint() : '']
			.filter(Boolean)
			.join(' ') || undefined
	);

	function containerName(container: ContainerSummary): string {
		return container.names[0] || container.id.substring(0, 12);
	}

	function allNamed(container: ContainerSummary, test: (labels?: Record<string, string>) => boolean): boolean {
		return (containersByName.get(containerName(container)) ?? [container]).every((entry) => test(entry.labels));
	}

	function autoUpdateLabelState(container: ContainerSummary): LabelState | undefined {
		// updater=false keeps a container out, so it counts as listed in exclude mode and as unlisted in include mode.
		if (allNamed(container, (labels) => isContainerLabelDisabled(labels, AUTO_UPDATE_LABEL)))
			return { hint: m.jobs_container_label_excluded(), selected: !autoUpdateIncludeMode };
		if (autoUpdateIncludeMode && allNamed(container, (labels) => isContainerLabelEnabled(labels, AUTO_UPDATE_LABEL)))
			return { hint: m.included_by_label(), selected: true };
		return undefined;
	}

	function autoHealLabelState(container: ContainerSummary): LabelState | undefined {
		if (autoHealIncludeMode && allNamed(container, (labels) => isContainerLabelEnabled(labels, AUTO_HEAL_LABEL)))
			return { hint: m.included_by_label(), selected: true };
		return undefined;
	}

	function modeBlocked(listKey: ContainerListKey): boolean {
		return !!mixed(listKey) || (!!lock(listKey)?.locked && !!formInputs[listKey].value.trim());
	}

	// A list cleared while the environments used different modes cannot be restored by switching back.
	function clearedHint(listKey: ContainerListKey, mode: ContainerMode | null | undefined): string {
		const cleared = clearedLists[listKey];
		if (!cleared || cleared.mode === mode || formInputs[listKey].value.trim()) return '';
		return cleared.mode === null ? m.list_cleared_mixed_modes_hint() : m.list_cleared_hint();
	}

	// The mixed popover sets one environment's mode directly, so it is routed through changeMode to clear the list.
	function modeMixed(modeKey: ContainerModeKey, listKey: ContainerListKey): MixedSettingValue[] | undefined {
		if (modeBlocked(listKey)) return undefined;
		return mixed(modeKey)?.map((entry) => ({
			...entry,
			apply: () => {
				const input = formInputs[modeKey];
				const before = input.value;
				entry.apply();
				const target = input.value;
				input.value = before;
				if (target) changeMode(modeKey, listKey, target);
			}
		}));
	}

	// The saved copy belongs to the mode it was cleared from, so it is only restored when switching back to that
	// mode with the list still empty. A form reset or new entries leave it unused.
	function changeMode(modeKey: ContainerModeKey, listKey: ContainerListKey, mode: ContainerMode) {
		const modeInput = formInputs[modeKey];
		const listInput = formInputs[listKey];
		const previous = modeInput.value;
		if (previous === mode) return;
		modeInput.value = mode;
		const cleared = clearedLists[listKey];
		if (cleared?.mode === mode && !listInput.value.trim()) {
			listInput.value = cleared.list;
			clearedLists = { ...clearedLists, [listKey]: undefined };
			return;
		}
		clearedLists = {
			...clearedLists,
			[listKey]: listInput.value.trim() ? { list: listInput.value, mode: previous } : undefined
		};
		listInput.value = '';
	}

	function scheduleValues(key: ScheduleKey): string[] {
		return [...new Set(environments.flatMap((environment) => schedulesByEnvironment.get(environment.id)?.[key] ?? []))];
	}

	function mixedSchedules(key: ScheduleKey, name: string): MixedSettingValue[] {
		const groups = Map.groupBy(
			environments.flatMap((environment) => {
				const value = schedulesByEnvironment.get(environment.id)?.[key];
				return value ? [{ value, name: environment.name }] : [];
			}),
			(entry) => entry.value
		);
		return [...groups].map(([value, entries]) => ({
			label: scheduleLabel(value),
			environments: entries.map((entry) => entry.name),
			apply: () => openSchedule(key, name, value)
		}));
	}

	function openSchedule(key: ScheduleKey, name: string, value?: string) {
		scheduleTarget = { key, name, value };
		scheduleOpen = true;
	}

	async function saveSchedule(update: Record<string, string>) {
		await actAcrossEnvironments(environments, (scope, config) =>
			jobScheduleService.updateJobSchedules(update, scope, config)
		);
		await Promise.all(
			listScopes(environments.map((environment) => environment.id)).map((scope) =>
				queryClient.invalidateQueries({ queryKey: queryKeys.jobs.list(scope) })
			)
		);
	}
</script>

{#snippet scheduleControl(key: ScheduleKey, name: string)}
	{const values = $derived(scheduleValues(key))}
	{#if values.length > 1}
		<span class="inline-flex items-center gap-1.5 text-xs-plus text-muted-foreground">
			<ClockIcon class="size-3.5" />
			<span class="sr-only">{m.jobs_schedule()}:</span>
			<MixedValuesPopover
				values={mixedSchedules(key, name)}
				class="rounded-sm transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
			>
				{m.varies_by_agent()}
			</MixedValuesPopover>
			{#if canEditSchedules}
				<button
					type="button"
					title={m.jobs_edit_schedule()}
					class="rounded-sm transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
					onclick={() => openSchedule(key, name)}
				>
					<EditIcon class="size-3" />
				</button>
			{/if}
		</span>
	{:else if values[0]}
		<JobScheduleButton schedule={values[0]} disabled={!canEditSchedules} onclick={() => openSchedule(key, name)} />
	{:else}
		<span class="text-sm text-muted-foreground">
			{scheduleQuery.isLoading ? m.common_loading() : m.common_unavailable()}
		</span>
	{/if}
{/snippet}

{#snippet pollingOptions()}
	<SettingsRow
		for="image-event-watcher-enabled"
		label={m.jobs_image_event_watcher_label()}
		description={m.jobs_image_event_watcher_description()}
		warningText={m.jobs_image_event_watcher_warning()}
		layout="switch"
		class="p-0"
		lock={lock('imageEventWatcherEnabled')}
		mixed={mixed('imageEventWatcherEnabled')}
	>
		{#snippet children({ describedBy })}
			<Switch
				id="image-event-watcher-enabled"
				bind:checked={formInputs.imageEventWatcherEnabled.value}
				data-mixed={!!mixed('imageEventWatcherEnabled') || undefined}
				aria-describedby={describedBy}
			/>
		{/snippet}
	</SettingsRow>
	{#if formInputs.checkUnusedImages}
		<SettingsRow
			for="check-unused-images"
			label={m.check_unused_images()}
			description={m.check_unused_images_description()}
			layout="switch"
			class="p-0"
			lock={lock('checkUnusedImages')}
			mixed={mixed('checkUnusedImages')}
		>
			{#snippet children({ describedBy })}
				<Switch
					id="check-unused-images"
					bind:checked={formInputs.checkUnusedImages.value}
					data-mixed={!!mixed('checkUnusedImages') || undefined}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
	{/if}
{/snippet}

{#snippet autoUpdateOptions()}
	{#if modesPartlySupported}
		<p class="text-xs text-muted-foreground">{m.include_mode_unsupported_hint()}</p>
	{:else if autoUpdateMode}
		<SettingsRow
			for="auto-update-mode"
			label={m.containers_to_update()}
			description={m.choose_update_scope()}
			info={
				autoUpdateIncludeMode ? m.containers_to_update_description({ label: `${AUTO_UPDATE_LABEL}=true` }) : undefined
			}
			class="p-0"
			helpText={autoUpdateModeBlocked ? m.mode_change_blocked_hint() : undefined}
			lock={lock('autoUpdateMode')}
			mixed={modeMixed('autoUpdateMode', 'autoUpdateExcludedContainers')}
		>
			{#snippet children({ describedBy })}
				<SelectWithLabel
					id="auto-update-mode"
					name="autoUpdateMode"
					hideLabel
					value={autoUpdateMode.value ?? ''}
					label={m.containers_to_update()}
					options={containerModeOptions}
					onValueChange={(v) => changeMode('autoUpdateMode', 'autoUpdateExcludedContainers', v as ContainerMode)}
					placeholder={mixed('autoUpdateMode') ? m.mixed() : undefined}
					disabled={autoUpdateModeBlocked}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
	{/if}
	<SettingsRow
		for="auto-update-delay"
		label={m.auto_update_delay_label()}
		description={m.update_delay_summary()}
		info={m.auto_update_delay_description({ label: `${UPDATE_DELAY_LABEL}=<hours>` })}
		error={formInputs.autoUpdateDelay.error}
		class="p-0"
		lock={lock('autoUpdateDelay')}
		mixed={mixed('autoUpdateDelay')}
	>
		{#snippet children({ describedBy, errorId })}
			<Input
				id="auto-update-delay"
				type="number"
				min="0"
				max="8760"
				bind:value={formInputs.autoUpdateDelay.value}
				aria-invalid={!!formInputs.autoUpdateDelay.error}
				placeholder={mixed('autoUpdateDelay') ? m.mixed() : undefined}
				aria-describedby={describedBy}
				aria-errormessage={errorId}
			/>
		{/snippet}
	</SettingsRow>
	<SettingsRow
		label={autoUpdateIncludeMode ? m.included_containers() : m.excluded_containers()}
		description={autoUpdateIncludeMode ? m.choose_containers_to_update() : m.auto_update_exclude_description()}
		info={autoUpdateListInfo}
		helpText={autoUpdateListHelp}
		class="p-0"
		lock={lock('autoUpdateExcludedContainers')}
		mixed={autoUpdateListLocked ? undefined : mixed('autoUpdateExcludedContainers')}
	>
		{#snippet children({ describedBy })}
			<AutomationScope
				kind="containers"
				title={autoUpdateIncludeMode ? m.included_containers() : m.excluded_containers()}
				{environments}
				{describedBy}
				bind:open={updateOpen}
				bind:value={formInputs.autoUpdateExcludedContainers.value}
				mixed={!!mixed('autoUpdateExcludedContainers')}
				disabled={autoUpdateListLocked}
				loading={containersQuery.isLoading}
				error={containersError}
				containers={containers.map((item) => ({ name: containerName(item), labelState: autoUpdateLabelState(item) }))}
			/>
		{/snippet}
	</SettingsRow>
{/snippet}

{#snippet autoHealOptions()}
	{#if modesPartlySupported}
		<p class="text-xs text-muted-foreground">{m.include_mode_unsupported_hint()}</p>
	{:else if autoHealMode}
		<SettingsRow
			for="auto-heal-mode"
			label={m.containers_to_heal()}
			description={m.choose_heal_scope()}
			info={autoHealIncludeMode ? m.containers_to_heal_description({ label: `${AUTO_HEAL_LABEL}=true` }) : undefined}
			class="p-0"
			helpText={autoHealModeBlocked ? m.mode_change_blocked_hint() : undefined}
			lock={lock('autoHealMode')}
			mixed={modeMixed('autoHealMode', 'autoHealExcludedContainers')}
		>
			{#snippet children({ describedBy })}
				<SelectWithLabel
					id="auto-heal-mode"
					name="autoHealMode"
					hideLabel
					value={autoHealMode.value ?? ''}
					label={m.containers_to_heal()}
					options={containerModeOptions}
					onValueChange={(v) => changeMode('autoHealMode', 'autoHealExcludedContainers', v as ContainerMode)}
					placeholder={mixed('autoHealMode') ? m.mixed() : undefined}
					disabled={autoHealModeBlocked}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
	{/if}
	<SettingsRow
		for="auto-heal-max-restarts"
		label={m.auto_heal_max_restarts_label()}
		description={m.auto_heal_max_restarts_description()}
		error={formInputs.autoHealMaxRestarts.error}
		class="p-0"
		lock={lock('autoHealMaxRestarts')}
		mixed={mixed('autoHealMaxRestarts')}
	>
		{#snippet children({ describedBy, errorId })}
			<Input
				id="auto-heal-max-restarts"
				type="number"
				min="1"
				bind:value={formInputs.autoHealMaxRestarts.value}
				aria-invalid={!!formInputs.autoHealMaxRestarts.error}
				placeholder={mixed('autoHealMaxRestarts') ? m.mixed() : undefined}
				aria-describedby={describedBy}
				aria-errormessage={errorId}
			/>
		{/snippet}
	</SettingsRow>
	<SettingsRow
		for="auto-heal-restart-window"
		label={m.auto_heal_restart_window_label()}
		description={m.auto_heal_restart_window_description()}
		error={formInputs.autoHealRestartWindow.error}
		class="p-0"
		lock={lock('autoHealRestartWindow')}
		mixed={mixed('autoHealRestartWindow')}
	>
		{#snippet children({ describedBy, errorId })}
			<Input
				id="auto-heal-restart-window"
				type="number"
				min="1"
				bind:value={formInputs.autoHealRestartWindow.value}
				aria-invalid={!!formInputs.autoHealRestartWindow.error}
				placeholder={mixed('autoHealRestartWindow') ? m.mixed() : undefined}
				aria-describedby={describedBy}
				aria-errormessage={errorId}
			/>
		{/snippet}
	</SettingsRow>
	<SettingsRow
		label={autoHealIncludeMode ? m.included_containers() : m.excluded_containers()}
		description={autoHealIncludeMode ? m.choose_containers_to_heal() : m.auto_heal_exclude_description()}
		helpText={autoHealListHelp}
		class="p-0"
		lock={lock('autoHealExcludedContainers')}
		mixed={autoHealListLocked ? undefined : mixed('autoHealExcludedContainers')}
	>
		{#snippet children({ describedBy })}
			<AutomationScope
				kind="containers"
				title={autoHealIncludeMode ? m.included_containers() : m.excluded_containers()}
				{environments}
				{describedBy}
				bind:open={healOpen}
				bind:value={formInputs.autoHealExcludedContainers.value}
				mixed={!!mixed('autoHealExcludedContainers')}
				disabled={autoHealListLocked}
				loading={containersQuery.isLoading}
				error={containersError}
				containers={containers.map((item) => ({ name: containerName(item), labelState: autoHealLabelState(item) }))}
			/>
		{/snippet}
	</SettingsRow>
{/snippet}

{#snippet patchOptions()}
	{#each
		[
			{
				key: 'imageAutoPatchRefresh',
				label: m.refresh_upstream_images(),
				description: m.refresh_upstream_images_description()
			},
			{
				key: 'imageAutoPatchDeploy',
				label: m.deploy_patched_images(),
				description: m.deploy_patched_images_description()
			}
		] as const as option (option.key)
	}
		{#if formInputs[option.key] && !(combineDeployment && option.key === 'imageAutoPatchDeploy')}
			<SettingsRow
				for={option.key}
				label={option.label}
				description={option.description}
				layout="switch"
				class="p-0"
				lock={lock(option.key)}
				mixed={mixed(option.key)}
			>
				{#snippet children({ describedBy })}
					<Switch
						id={option.key}
						bind:checked={formInputs[option.key].value}
						data-mixed={!!mixed(option.key) || undefined}
						aria-describedby={describedBy}
					/>
				{/snippet}
			</SettingsRow>
		{/if}
	{/each}
	{#if combineDeployment}
		<SettingsRow
			for="patch-deployment-mode"
			label={m.after_verification()}
			description={deploymentOptions.find(({ value }) => value === deploymentMode)?.description}
			class="p-0"
		>
			{#snippet children({ describedBy })}
				<SelectWithLabel
					id="patch-deployment-mode"
					hideLabel
					label={m.after_verification()}
					aria-describedby={describedBy}
					options={deploymentOptions.map(({ value, label }) => ({ value, label }))}
					value={deploymentMode}
					onValueChange={(mode) => {
						formInputs.imageAutoPatchDeploy.value = mode !== 'build';
						if (mode !== 'build') formInputs.imageAutoPatchApproval.value = mode === 'approval';
					}}
				/>
			{/snippet}
		</SettingsRow>
	{:else if formInputs.imageAutoPatchDeploy?.value && formInputs.imageAutoPatchApproval}
		<SettingsRow
			for="imageAutoPatchApproval"
			label={m.require_patch_approval()}
			description={m.require_patch_approval_description()}
			class="p-0"
			layout="switch"
			lock={lock('imageAutoPatchApproval')}
			mixed={mixed('imageAutoPatchApproval')}
		>
			{#snippet children({ describedBy })}
				<Switch
					id="imageAutoPatchApproval"
					bind:checked={formInputs.imageAutoPatchApproval.value}
					data-mixed={!!mixed('imageAutoPatchApproval') || undefined}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
	{/if}
	{#if formInputs.imageAutoPatchDeploy?.value && formInputs.imageAutoPatchProjects}
		<SettingsRow
			label={m.project_patch_policies()}
			description={m.project_patch_policies_description()}
			class="p-0"
			lock={lock('imageAutoPatchProjects')}
		>
			{#snippet children({ describedBy })}
				{#if environments.length > 1}
					<p class="text-sm text-muted-foreground">{m.patch_policy_single_environment()}</p>
				{:else}
					<AutomationScope
						kind="projects"
						title={m.project_patch_policies()}
						{environments}
						{describedBy}
						bind:value={formInputs.imageAutoPatchProjects.value}
					/>
				{/if}
			{/snippet}
		</SettingsRow>
	{/if}
	{#if
		formInputs.imageAutoPatchSources &&
		(formInputs.imageAutoPatchRefresh?.value || formInputs.imageAutoPatchDeploy?.value)
	}
		<SettingsRow
			label={m.patch_automation_sources()}
			description={m.patch_automation_sources_description()}
			class="p-0"
			lock={lock('imageAutoPatchSources')}
			mixed={mixed('imageAutoPatchSources')}
		>
			{#snippet children({ describedBy })}
				<AutomationScope
					kind="images"
					title={m.patch_automation_sources()}
					{environments}
					{describedBy}
					bind:value={formInputs.imageAutoPatchSources.value}
					mixed={!!mixed('imageAutoPatchSources')}
				/>
			{/snippet}
		</SettingsRow>
	{/if}
{/snippet}

{#snippet pruneAfterUpdate()}
	{#if formInputs.pruneAfterUpdating}
		<SettingsRow
			for="prune-after-updating"
			label={m.prune_after_updating()}
			description={m.prune_after_updating_description()}
			layout="switch"
			lock={lock('pruneAfterUpdating')}
			mixed={mixed('pruneAfterUpdating')}
		>
			{#snippet children({ describedBy })}
				<Switch
					id="prune-after-updating"
					bind:checked={formInputs.pruneAfterUpdating.value}
					data-mixed={!!mixed('pruneAfterUpdating') || undefined}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
	{/if}
{/snippet}

{#snippet githubToken()}
	<SettingsRow
		for="github-token"
		label={m.github_token()}
		description={m.github_token_description()}
		error={formInputs.githubToken.error}
		lock={lock('githubToken')}
		mixed={mixed('githubToken')}
	>
		{#snippet children({ describedBy, errorId })}
			<Input
				id="github-token"
				type="password"
				autocomplete="new-password"
				bind:value={formInputs.githubToken.value}
				aria-invalid={!!formInputs.githubToken.error}
				placeholder={mixed('githubToken') ? m.mixed() : undefined}
				aria-describedby={describedBy}
				aria-errormessage={errorId}
			/>
		{/snippet}
	</SettingsRow>
{/snippet}

<div class="flex w-full flex-col gap-6 xl:flex-row xl:items-start">
	<SettingsSidebar label={m.jobs()}>
		{#each visibleJobs as job (job.key)}
			{const values = $derived(scheduleValues(job.schedule))}
			{const enabled = $derived(formInputs[job.key].value)}
			<a href={`#${job.id}`} aria-current={job === selected ? 'location' : undefined} class={sidebarItem}>
				<span class="text-sm font-semibold">{job.label}</span>
				<span class="flex items-center gap-1.5 text-xs text-muted-foreground">
					{#if mixed(job.key)}
						{m.enabled_on_some_agents()}
					{:else}
						{enabled ? m.on() : m.off()}
					{/if}
					{#if values[0]}
						<span aria-hidden="true" class="hidden sm:inline">·</span>
						<span class="hidden truncate sm:inline">
							{values.length > 1 ? m.varies_by_agent() : scheduleLabel(values[0])}
						</span>
					{/if}
				</span>
				{#if job.error}<span class="text-xs text-destructive">{job.error}</span>{/if}
			</a>
		{/each}
	</SettingsSidebar>
	{#if selected}
		{const { key, id, label, description, schedule, options } = $derived(selected)}
		{#key key}
			<h2 class="sr-only">{label}</h2>
			<SettingsSection class="min-w-0 xl:flex-1">
				<SettingsRow
					for="{id}-enabled"
					label={m.common_enabled()}
					{description}
					layout="switch"
					lock={lock(key)}
					mixed={mixed(key)}
					helpText={
						key === 'autoUpdate' && !formInputs.pollingEnabled.value ? m.auto_update_requires_watcher() : undefined
					}
				>
					{#snippet children({ describedBy })}
						<Switch
							id="{id}-enabled"
							aria-label={label}
							bind:checked={formInputs[key].value}
							disabled={key === 'autoUpdate' && !formInputs.pollingEnabled.value}
							data-mixed={!!mixed(key) || undefined}
							aria-describedby={describedBy}
						/>
					{/snippet}
				</SettingsRow>
				<SettingsRow label={m.jobs_schedule()} layout="switch">
					{@render scheduleControl(schedule, label)}
				</SettingsRow>
				{#if options}
					<div class="flex flex-col gap-5 px-5 py-4">{@render options()}</div>
				{/if}
				{#if key === 'pollingEnabled'}
					{@render githubToken()}
				{:else if key === 'autoUpdate'}
					{@render pruneAfterUpdate()}
				{:else if key === 'vulnerabilityScanEnabled' && formInputs.vulnerabilityRiskAlertThreshold}
					<NumberSettingRow
						id="vulnerability-risk-alert-threshold"
						label={m.risk_score_threshold()}
						info={m.risk_score_threshold_description()}
						min={0}
						max={100}
						bind:input={formInputs.vulnerabilityRiskAlertThreshold}
						lock={lock('vulnerabilityRiskAlertThreshold')}
						mixed={mixed('vulnerabilityRiskAlertThreshold')}
					/>
				{/if}
			</SettingsSection>
		{/key}
	{/if}
</div>

{#if scheduleTarget}
	{const values = $derived(scheduleValues(scheduleTarget.key))}
	{#key scheduleTarget}
		<JobScheduleDialog
			name={scheduleTarget.name}
			settingsKey={scheduleTarget.key}
			schedule={scheduleTarget.value ?? (values.length > 1 ? '' : (values[0] ?? ''))}
			mixed={!scheduleTarget.value && values.length > 1}
			timezone={scheduleTimezone}
			save={saveSchedule}
			bind:open={scheduleOpen}
			onUpdate={() => (scheduleOpen = false)}
		/>
	{/key}
{/if}
