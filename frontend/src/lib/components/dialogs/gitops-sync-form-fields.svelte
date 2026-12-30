<script lang="ts">
	import { resolve } from '$app/paths';
	import type { GitOpsSync } from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { Button } from '@getarcaneapp/ui/button';
	import * as Collapsible from '@getarcaneapp/ui/collapsible';
	import { Input } from '@getarcaneapp/ui/input';
	import { Label } from '@getarcaneapp/ui/label';
	import { Switch } from '@getarcaneapp/ui/switch';
	import type { Snippet } from 'svelte';
	import { toast } from 'svelte-sonner';

	import FormInput from '#lib/components/form/form-input.svelte';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import { ArrowRightIcon, CodeIcon, InfoIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';

	import type {
		GitOpsSyncBrowseTarget,
		GitOpsSyncFormState,
		GitOpsSyncTargetType,
		LockedLimits
	} from './gitops-sync-form.svelte';
	import GitOpsSyncScheduleFields from './gitops-sync-schedule-fields.svelte';

	type Props = {
		form: GitOpsSyncFormState;
		bidirectional: boolean;
		discover: boolean;
		isEditMode: boolean;
		selectedTargetType: GitOpsSyncTargetType;
		onTargetTypeChange: (value: GitOpsSyncTargetType) => void;
		projectOptions: { value: string; label: string }[];
		lockSyncDirectory: boolean;
		lockedLimits: LockedLimits;
		lifecycleEnabled: boolean;
		canManageLifecycle: boolean;
		missingPrunePermission: string | undefined;
		hookConfigured: boolean;
		source: Snippet<[boolean]>;
		browseButton: Snippet<[GitOpsSyncBrowseTarget]>;
	};

	let {
		form,
		bidirectional,
		discover,
		isEditMode,
		selectedTargetType,
		onTargetTypeChange,
		projectOptions,
		lockSyncDirectory,
		lockedLimits,
		lifecycleEnabled,
		canManageLifecycle,
		missingPrunePermission,
		hookConfigured,
		source,
		browseButton
	}: Props = $props();

	const inputs = $derived(form.inputs);

	let limitsOpen = $state(false);
	let lifecycleOpen = $state(false);
	const limitsInvalid = $derived(
		!!(inputs.maxSyncFiles.error || inputs.maxSyncTotalSizeMb.error || inputs.maxSyncBinarySizeMb.error)
	);

	let envFileInput = $state<HTMLInputElement>();

	async function loadEnvFile(event: Event & { currentTarget: HTMLInputElement }) {
		const input = event.currentTarget;
		const file = input.files?.[0];
		if (!file) return;
		try {
			const content = (await file.text()).trimEnd();
			const existing = inputs.envContent.value.trimEnd();
			inputs.envContent.value = existing ? `${existing}\n${content}` : content;
		} catch (error) {
			toast.error(m.failed_to_load_file(), { description: extractApiErrorMessage(error) });
		} finally {
			input.value = '';
		}
	}

	const targetTypeOptions = [
		{ value: 'project', label: m.project() },
		{ value: 'swarm_stack', label: m.swarm_stack() }
	] satisfies { value: GitOpsSyncTargetType; label: string }[];

	const allRedeployPolicyOptions = [
		{ value: 'running', label: m.when_running() },
		{ value: 'always', label: m.common_always() },
		{ value: 'never', label: m.never_files_only() }
	] satisfies { value: NonNullable<GitOpsSync['redeployPolicy']>; label: string }[];

	const redeployPolicyOptions = $derived(
		selectedTargetType === 'swarm_stack'
			? allRedeployPolicyOptions.filter((option) => option.value !== 'never')
			: allRedeployPolicyOptions
	);

	const redeployPolicyDescription = $derived.by(() => {
		switch (inputs.redeployPolicy.value) {
			case 'always':
				return bidirectional ? m.git_sync_redeploy_after_sync_description() : m.always_redeploy_description();
			case 'never':
				return m.redeploy_policy_never_description();
			default:
				return m.redeploy_policy_running_description();
		}
	});

	const newProjectOption = '__new__';
	const deployProjectOptions = $derived([
		{ value: newProjectOption, label: m.create_new_project() },
		...projectOptions
	]);
</script>

{#if !bidirectional}
	<div class="grid gap-3 sm:grid-cols-2">
		<FormInput
			label={m.git_sync_name()}
			type="text"
			placeholder={m.common_name_placeholder()}
			bind:input={inputs.name}
		/>

		<SelectWithLabel
			id="targetType"
			label={m.target_type()}
			value={selectedTargetType}
			options={targetTypeOptions}
			onValueChange={(value) => onTargetTypeChange(value as GitOpsSyncTargetType)}
		/>
	</div>

	{#if !discover && !isEditMode && selectedTargetType === 'project'}
		<SelectWithLabel
			id="deployProject"
			label={m.project()}
			description={m.link_existing_project_description()}
			value={inputs.projectId.value || newProjectOption}
			options={deployProjectOptions}
			error={inputs.projectId.error}
			onValueChange={(value) => (inputs.projectId.value = value === newProjectOption ? '' : value)}
		/>
	{/if}

	{@render source(!discover)}

	{#if discover}
		<FormInput
			label={m.git_sync_discover_path()}
			type="text"
			placeholder={m.git_sync_discover_path_placeholder()}
			helpText={m.git_sync_discover_path_help()}
			bind:input={inputs.discoverPath}
		/>

		<div class="grid gap-3 sm:grid-cols-2">
			<FormInput
				type="textarea"
				label={m.git_sync_discover_include()}
				placeholder={m.git_sync_discover_include_placeholder()}
				helpText={m.git_sync_discover_include_help()}
				bind:input={inputs.discoverInclude}
				class="[&_textarea]:font-mono [&_textarea]:text-xs"
			/>
			<FormInput
				type="textarea"
				label={m.git_sync_discover_exclude()}
				placeholder={m.git_sync_discover_exclude_placeholder()}
				helpText={m.git_sync_discover_exclude_help()}
				bind:input={inputs.discoverExclude}
				class="[&_textarea]:font-mono [&_textarea]:text-xs"
			/>
		</div>
	{/if}
{/if}

<div class="space-y-2">
	<FormInput
		type="textarea"
		label={m.common_environment_variables()}
		placeholder={m.git_sync_pre_deploy_env_placeholder()}
		helpText={m.env_merge_help()}
		bind:input={inputs.envContent}
		class="[&_textarea]:font-mono [&_textarea]:text-xs"
	/>
	<Button type="button" variant="outline" size="sm" onclick={() => envFileInput?.click()}>
		{m.load_env_file()}
	</Button>
	<input bind:this={envFileInput} type="file" accept=".env,text/plain" class="hidden" onchange={loadEnvFile} />
</div>

<div class="divide-y divide-border/50 border-y border-border/50">
	{#if !bidirectional}
		<GitOpsSyncScheduleFields
			{form}
			switchId="autoSyncSwitch"
			intervalId="syncInterval"
			label={m.git_sync_auto_sync()}
			description={m.common_auto_sync_description()}
			showAutoSyncError
		/>
	{/if}

	{#if discover}
		<div class="flex items-center justify-between gap-4 py-3">
			<div class="min-w-0">
				<Label for="discoverPruneSwitch" class="mb-0">{m.git_sync_discover_prune()}</Label>
				<p class="text-xs text-muted-foreground">
					{m.git_sync_discover_prune_description()}
					{#if missingPrunePermission}
						{m.git_sync_discover_prune_permission_required({ permission: missingPrunePermission })}
					{/if}
				</p>
			</div>
			<Switch
				id="discoverPruneSwitch"
				bind:checked={inputs.discoverPrune.value}
				disabled={!!missingPrunePermission && !inputs.discoverPrune.value}
			/>
		</div>
	{/if}

	<div class="flex items-center justify-between gap-4 py-3">
		<div class="min-w-0">
			<Label for="syncDirectorySwitch" class="mb-0">{m.git_sync_sync_files()}</Label>
			<p class="text-xs text-muted-foreground">
				{#if lockSyncDirectory}
					{m.git_sync_sync_files_locked_hint()}
				{:else if bidirectional}
					{m.git_sync_sync_files_bidirectional_description()}
				{:else}
					{m.git_sync_sync_files_description()}
				{/if}
			</p>
			{#if inputs.syncDirectory.error}
				<p class="text-xs font-medium text-destructive">{inputs.syncDirectory.error}</p>
			{/if}
		</div>
		<Switch id="syncDirectorySwitch" bind:checked={inputs.syncDirectory.value} disabled={lockSyncDirectory} />
	</div>

	<div class="flex items-center justify-between gap-4 py-3">
		<div class="min-w-0">
			<Label for="pullImageAfterSyncSwitch" class="mb-0">{m.git_sync_pull_image_after_sync()}</Label>
			<p class="text-xs text-muted-foreground">
				{inputs.redeployPolicy.value === 'always'
					? m.git_sync_pull_image_after_sync_redundant_description()
					: m.git_sync_pull_image_after_sync_description()}
			</p>
			{#if inputs.pullImageAfterSync.error}
				<p class="text-xs font-medium text-destructive">{inputs.pullImageAfterSync.error}</p>
			{/if}
		</div>
		<Switch
			id="pullImageAfterSyncSwitch"
			bind:checked={inputs.pullImageAfterSync.value}
			disabled={inputs.redeployPolicy.value === 'always'}
		/>
	</div>

	<div class="py-3">
		<SelectWithLabel
			id="redeployPolicySelect"
			label={m.git_sync_redeploy_after_sync()}
			description={redeployPolicyDescription}
			value={inputs.redeployPolicy.value}
			options={redeployPolicyOptions}
			error={inputs.redeployPolicy.error}
			onValueChange={(value) => (inputs.redeployPolicy.value = value as typeof inputs.redeployPolicy.value)}
		/>
	</div>
</div>

<Collapsible.Root
	bind:open={() => limitsOpen || limitsInvalid, (open) => (limitsOpen = open)}
	class="group/collapsible"
>
	<Collapsible.Trigger>
		{#snippet child({ props })}
			<button
				{...props}
				type="button"
				class="flex w-full items-center justify-between gap-3 py-1 text-left text-sm font-medium text-muted-foreground transition-colors hover:text-foreground"
			>
				{m.git_sync_per_sync_file_limits_title()}
				<ArrowRightIcon class="size-4 shrink-0 transition-transform group-data-[state=open]/collapsible:rotate-90" />
			</button>
		{/snippet}
	</Collapsible.Trigger>
	<Collapsible.Content>
		<div class="space-y-3 pt-3">
			<p class="text-xs text-muted-foreground">{m.git_sync_per_sync_file_limits_description()}</p>
			<div class={bidirectional ? 'grid gap-3 sm:grid-cols-2' : 'grid gap-3 sm:grid-cols-3'}>
				<FormInput
					label={m.git_sync_max_files_label()}
					type="number"
					placeholder="0"
					disabled={!!lockedLimits.files}
					helpText={m.git_sync_max_files_per_sync_help()}
					input={lockedLimits.files ?? inputs.maxSyncFiles}
				/>
				<FormInput
					label={m.git_sync_max_total_size_label()}
					type="number"
					placeholder="0"
					disabled={!!lockedLimits.total}
					helpText={m.git_sync_max_total_size_per_sync_help()}
					input={lockedLimits.total ?? inputs.maxSyncTotalSizeMb}
				/>
				{#if !bidirectional}
					<FormInput
						label={m.git_sync_max_binary_size_label()}
						type="number"
						placeholder="0"
						disabled={!!lockedLimits.binary}
						helpText={m.git_sync_max_binary_size_per_sync_help()}
						input={lockedLimits.binary ?? inputs.maxSyncBinarySizeMb}
					/>
				{/if}
			</div>
		</div>
	</Collapsible.Content>
</Collapsible.Root>

{#if lifecycleEnabled && canManageLifecycle && selectedTargetType === 'project'}
	<Collapsible.Root
		bind:open={() => lifecycleOpen || !!inputs.preDeployTimeoutSec.error, (open) => (lifecycleOpen = open)}
		class="group/collapsible"
	>
		<Collapsible.Trigger>
			{#snippet child({ props })}
				<button
					{...props}
					type="button"
					class="flex w-full items-center justify-between gap-3 py-1 text-left text-sm font-medium text-muted-foreground transition-colors hover:text-foreground"
				>
					{m.git_sync_pre_deploy_title()}
					<ArrowRightIcon class="size-4 shrink-0 transition-transform group-data-[state=open]/collapsible:rotate-90" />
				</button>
			{/snippet}
		</Collapsible.Trigger>
		<Collapsible.Content>
			<div class="space-y-3 pt-3">
				<Alert.Root variant="warning-subtle" size="sm">
					<InfoIcon class="size-4" />
					<Alert.Description>
						{m.git_sync_pre_deploy_acknowledgement()}
					</Alert.Description>
				</Alert.Root>

				<p class="text-xs text-muted-foreground">{m.git_sync_pre_deploy_description()}</p>

				<div class="space-y-2">
					<Label for="preDeployScriptPath">
						{m.git_sync_pre_deploy_script_path_label()}
					</Label>
					<div class="flex gap-2">
						<div class="flex-1">
							<Input
								id="preDeployScriptPath"
								type="text"
								placeholder={m.git_sync_pre_deploy_script_path_placeholder()}
								bind:value={inputs.preDeployScriptPath.value}
								aria-invalid={inputs.preDeployScriptPath.error ? 'true' : undefined}
							/>
						</div>
						{@render browseButton('preDeployScript')}
					</div>
					<p class="text-xs text-muted-foreground">{m.git_sync_pre_deploy_script_path_help()}</p>
					{#if inputs.preDeployScriptPath.error}
						<p class="text-xs font-medium text-destructive">{inputs.preDeployScriptPath.error}</p>
					{/if}
				</div>

				<FormInput
					label={m.git_sync_pre_deploy_runner_image_label()}
					type="text"
					placeholder={m.git_sync_pre_deploy_runner_image_placeholder()}
					helpText={m.git_sync_pre_deploy_runner_image_help()}
					bind:input={inputs.preDeployRunnerImage}
				/>

				<div class="grid gap-3 sm:grid-cols-2">
					<FormInput
						label={m.git_sync_pre_deploy_timeout_label()}
						type="number"
						placeholder="60"
						helpText={m.git_sync_pre_deploy_timeout_help()}
						bind:input={inputs.preDeployTimeoutSec}
					/>
					<FormInput
						label={m.resource_network_cap()}
						type="text"
						placeholder={m.git_sync_pre_deploy_network_mode_placeholder()}
						helpText={m.git_sync_pre_deploy_network_mode_help()}
						bind:input={inputs.preDeployNetworkMode}
					/>
				</div>

				<FormInput
					type="textarea"
					label={m.git_sync_pre_deploy_env_label()}
					placeholder={m.git_sync_pre_deploy_env_placeholder()}
					helpText={m.git_sync_pre_deploy_env_help()}
					bind:input={inputs.preDeployEnv}
					class="[&_textarea]:font-mono [&_textarea]:text-xs"
				/>

				<FormInput
					type="textarea"
					label={m.git_sync_pre_deploy_extra_mounts_label()}
					placeholder={m.git_sync_pre_deploy_extra_mounts_placeholder()}
					helpText={m.git_sync_pre_deploy_extra_mounts_help()}
					bind:input={inputs.preDeployExtraMounts}
					class="[&_textarea]:font-mono [&_textarea]:text-xs"
				/>
			</div>
		</Collapsible.Content>
	</Collapsible.Root>
{:else if lifecycleEnabled && canManageLifecycle}
	<p class="text-xs text-muted-foreground">
		<span class="font-medium">{m.git_sync_pre_deploy_title()}</span> · {m.git_sync_pre_deploy_swarm_unsupported()}
	</p>
{:else if lifecycleEnabled}
	<p class="flex items-center justify-between gap-3 text-xs text-muted-foreground">
		<span>
			<span class="font-medium">{m.git_sync_pre_deploy_title()}</span> · {m.git_sync_pre_deploy_managed_hint()}
		</span>
		<span class="inline-flex shrink-0 items-center gap-1.5">
			{#if hookConfigured}
				<CodeIcon class="size-3.5" />
				{m.common_configured()}
			{:else}
				{m.common_not_configured()}
			{/if}
		</span>
	</p>
{/if}

<p class="text-xs text-muted-foreground">
	{m.webhook_hint_description()}
	<a href={resolve('/(app)/system/webhooks')} class="text-foreground underline">{m.webhook_page_title()}</a>
	{m.git_sync_webhook_hint_suffix()}
</p>
