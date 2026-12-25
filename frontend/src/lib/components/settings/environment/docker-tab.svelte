<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';

	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import PruneModePicker from '#lib/components/prune/prune-mode-picker.svelte';
	import SettingsPanels from '#lib/components/settings/settings-panels.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { toolsImageVersionsQuery } from '#lib/query/container-registries.js';
	import type { UpdateCheckRegistry } from '#lib/types/settings.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import {
		arcaneImageRegistryOptions,
		arcaneToolsImage,
		arcaneUpdateCheckImage,
		arcaneUpdateCheckRegistryOptions
	} from '#lib/utils/registry.js';

	import type { DockerTabProps } from './tab-props';

	let { formInputs = $bindable(), environmentId, mixed }: DockerTabProps = $props();

	const shellOptions = [
		{
			value: 'auto',
			label: m.auto(),
			description: m.auto_shell_description()
		},
		{
			value: '/bin/sh',
			label: '/bin/sh',
			description: m.docker_shell_sh_description()
		},
		{
			value: '/bin/bash',
			label: '/bin/bash',
			description: m.docker_shell_bash_description()
		},
		{
			value: '/bin/ash',
			label: '/bin/ash',
			description: m.docker_shell_ash_description()
		},
		{
			value: '/bin/zsh',
			label: '/bin/zsh',
			description: m.docker_shell_zsh_description()
		}
	];

	let customShell = $state(false);
	const shellSelectValue = $derived.by(() => {
		if (customShell) return 'custom';
		if (mixed('defaultShell')) return '';
		if (!shellOptions.some((option) => option.value === formInputs.defaultShell.value)) return 'custom';
		return formInputs.defaultShell.value;
	});

	function handleShellSelectChange(value: string) {
		customShell = value === 'custom';
		if (!customShell) formInputs.defaultShell.value = value;
	}

	const deployPullPolicyOptions = [
		{ value: 'missing', label: 'Missing', description: m.deploy_pull_policy_missing() },
		{ value: 'always', label: m.common_always(), description: m.deploy_pull_policy_always() },
		{ value: 'never', label: m.common_never(), description: m.deploy_pull_policy_never() }
	];

	const registryOptions = arcaneImageRegistryOptions();
	const toolsVersions = createQuery(() => ({
		...toolsImageVersionsQuery(environmentId, formInputs.toolsImageRegistry.value),
		enabled: !!environmentId && !!formInputs.toolsImageVersion && !mixed('toolsImageRegistry')
	}));
	const toolsVersionOptions = $derived.by(() => {
		const versions = toolsVersions.data?.versions ?? [];
		const selected = formInputs.toolsImageVersion.value;
		const options = versions.map((version) => ({ value: version, label: version }));
		if (selected && selected !== 'latest' && !versions.includes(selected))
			options.push({ value: selected, label: selected });
		return [{ value: 'latest', label: m.images_tag_latest(), badge: toolsVersions.data?.latest }, ...options];
	});
	const updateCheckRegistryOptions = arcaneUpdateCheckRegistryOptions();
	const updateCheckImage = $derived(
		arcaneUpdateCheckImage(formInputs.updateCheckRegistry.value, environmentId === '0')
	);

	const pruneContainerModes = [
		{ value: 'none', label: m.none() },
		{ value: 'stopped', label: m.prune_stopped_containers() },
		{ value: 'olderThan', label: m.prune_mode_older_than() }
	];
	const pruneImageModes = [
		{ value: 'none', label: m.none() },
		{ value: 'dangling', label: m.prune_images_mode_dangling() },
		{ value: 'all', label: m.all_unused() },
		{ value: 'olderThan', label: m.prune_mode_older_than() }
	];
	const pruneVolumeModes = [
		{ value: 'none', label: m.none() },
		{ value: 'anonymous', label: m.prune_volumes_mode_anonymous() },
		{ value: 'all', label: m.all_unused(), destructive: true }
	];
	const pruneNetworkModes = [
		{ value: 'none', label: m.none() },
		{ value: 'unused', label: m.unused_networks() },
		{ value: 'olderThan', label: m.prune_mode_older_than() }
	];
	const pruneBuildCacheModes = [
		{ value: 'none', label: m.none() },
		{ value: 'unused', label: m.prune_build_cache_mode_unused() },
		{ value: 'all', label: m.prune_build_cache_mode_all() },
		{ value: 'olderThan', label: m.prune_mode_older_than() }
	];
</script>

{#snippet updateCheckImageHelp()}
	<span class="font-mono">{updateCheckImage}</span>
{/snippet}

{#snippet defaultsPanel()}
	<SettingsSection title={m.environments_docker_settings_title()}>
		<SettingsRow
			for="shellSelectValue"
			label={m.docker_default_shell_label()}
			info={m.docker_default_shell_description()}
			error={formInputs.defaultShell.error}
			helpText={shellSelectValue === 'custom' ? m.docker_shell_custom_path_help() : undefined}
			mixed={mixed('defaultShell')}
		>
			{#snippet children({ describedBy, errorId })}
				<SelectWithLabel
					id="shellSelectValue"
					name="shellSelectValue"
					hideLabel
					value={shellSelectValue}
					onValueChange={handleShellSelectChange}
					label={m.docker_default_shell_label()}
					placeholder={mixed('defaultShell') ? m.mixed() : m.select_shell_placeholder()}
					options={[
						...shellOptions,
						{ value: 'custom', label: m.custom(), description: m.docker_shell_custom_description() }
					]}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
				{#if shellSelectValue === 'custom'}
					<Input
						class="mt-2"
						bind:value={formInputs.defaultShell.value}
						placeholder={mixed('defaultShell') ? m.mixed() : m.bin_sh_placeholder()}
						aria-label={m.custom()}
						aria-invalid={!!formInputs.defaultShell.error}
						aria-describedby={describedBy}
						aria-errormessage={errorId}
					/>
				{/if}
			{/snippet}
		</SettingsRow>

		<SettingsRow
			for="defaultDeployPullPolicy"
			label={m.settings_default_deploy_pull_policy()}
			info={m.settings_default_deploy_pull_policy_description()}
			mixed={mixed('defaultDeployPullPolicy')}
		>
			{#snippet children({ describedBy })}
				<SelectWithLabel
					id="defaultDeployPullPolicy"
					name="defaultDeployPullPolicy"
					hideLabel
					bind:value={formInputs.defaultDeployPullPolicy.value}
					label={m.settings_default_deploy_pull_policy()}
					options={deployPullPolicyOptions}
					onValueChange={(v) => (formInputs.defaultDeployPullPolicy.value = v as 'missing' | 'always' | 'never')}
					placeholder={mixed('defaultDeployPullPolicy') ? m.mixed() : undefined}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>

		<SettingsRow
			for="toolsImageRegistry"
			label={m.tools_image_registry_label()}
			info={m.tools_image_registry_description()}
			mixed={mixed('toolsImageRegistry')}
		>
			{#snippet children({ describedBy })}
				<SelectWithLabel
					id="toolsImageRegistry"
					name="toolsImageRegistry"
					hideLabel
					bind:value={formInputs.toolsImageRegistry.value}
					label={m.tools_image_registry_label()}
					options={registryOptions}
					onValueChange={(v) => (formInputs.toolsImageRegistry.value = v as 'ghcr.io' | 'docker.io')}
					placeholder={mixed('toolsImageRegistry') ? m.mixed() : undefined}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>

		{#if formInputs.toolsImageVersion && formInputs.toolsImageAlwaysPull}
			<SettingsRow
				for="toolsImageVersion"
				label={m.tools_image_version()}
				info={m.tools_image_version_description()}
				mixed={mixed('toolsImageVersion')}
			>
				{#snippet children({ describedBy })}
					<SelectWithLabel
						id="toolsImageVersion"
						name="toolsImageVersion"
						hideLabel
						bind:value={formInputs.toolsImageVersion.value}
						label={m.tools_image_version()}
						options={toolsVersionOptions}
						placeholder={mixed('toolsImageVersion') ? m.mixed() : undefined}
						aria-describedby={describedBy}
					/>
				{/snippet}
				{#snippet helpText()}
					{#if !mixed('toolsImageRegistry') && !mixed('toolsImageVersion')}
						<span class="font-mono">
							{arcaneToolsImage(formInputs.toolsImageRegistry.value, formInputs.toolsImageVersion.value)}
						</span>
					{/if}
					{#if toolsVersions.isError}
						<span role="alert" class="block text-destructive">{extractApiErrorMessage(toolsVersions.error)}</span>
					{:else if toolsVersions.isLoading}
						<span class="block">{m.image_update_querying_registry()}</span>
					{/if}
				{/snippet}
			</SettingsRow>

			<SettingsRow
				for="toolsImageAlwaysPull"
				label={m.always_pull_tools_image()}
				description={m.always_pull_tools_image_description()}
				layout="switch"
				mixed={mixed('toolsImageAlwaysPull')}
			>
				{#snippet children({ describedBy })}
					<Switch
						id="toolsImageAlwaysPull"
						bind:checked={formInputs.toolsImageAlwaysPull.value}
						aria-describedby={describedBy}
						data-mixed={!!mixed('toolsImageAlwaysPull') || undefined}
					/>
				{/snippet}
			</SettingsRow>
		{/if}

		<SettingsRow
			for="updateCheckRegistry"
			label={m.update_check_registry_label()}
			info={m.update_check_registry_description()}
			helpText={updateCheckImage ? updateCheckImageHelp : undefined}
			mixed={mixed('updateCheckRegistry')}
		>
			{#snippet children({ describedBy })}
				<SelectWithLabel
					id="updateCheckRegistry"
					name="updateCheckRegistry"
					hideLabel
					bind:value={formInputs.updateCheckRegistry.value}
					label={m.update_check_registry_label()}
					options={updateCheckRegistryOptions}
					onValueChange={(v) => (formInputs.updateCheckRegistry.value = v as UpdateCheckRegistry)}
					placeholder={mixed('updateCheckRegistry') ? m.mixed() : undefined}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>

		<SettingsRow
			for="base-server-url"
			label={m.general_base_url_label()}
			info={m.general_base_url_help()}
			error={formInputs.baseServerUrl.error}
			mixed={mixed('baseServerUrl')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="base-server-url"
					bind:value={formInputs.baseServerUrl.value}
					aria-invalid={!!formInputs.baseServerUrl.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
					placeholder={mixed('baseServerUrl') ? m.mixed() : undefined}
				/>
			{/snippet}
		</SettingsRow>
	</SettingsSection>
{/snippet}
{#snippet projectsPanel()}
	<SettingsSection title={m.projects_title()}>
		{#if formInputs.composeHistoryLimit}
			<SettingsRow
				for="composeHistoryLimit"
				label={m.compose_history_limit()}
				info={m.compose_history_limit_description()}
				error={formInputs.composeHistoryLimit.error}
				mixed={mixed('composeHistoryLimit')}
			>
				{#snippet children({ describedBy, errorId })}
					<Input
						id="composeHistoryLimit"
						type="number"
						min={0}
						max={100}
						placeholder={mixed('composeHistoryLimit') ? m.mixed() : '10'}
						bind:value={formInputs.composeHistoryLimit.value}
						aria-invalid={!!formInputs.composeHistoryLimit.error}
						aria-describedby={describedBy}
						aria-errormessage={errorId}
					/>
				{/snippet}
			</SettingsRow>
		{/if}

		<SettingsRow
			for="auto-inject-env"
			label={m.docker_auto_inject_env_label()}
			description={m.docker_auto_inject_env_description()}
			layout="switch"
			mixed={mixed('autoInjectEnv')}
		>
			{#snippet children({ describedBy })}
				<Switch
					id="auto-inject-env"
					bind:checked={formInputs.autoInjectEnv.value}
					aria-describedby={describedBy}
					data-mixed={!!mixed('autoInjectEnv') || undefined}
				/>
			{/snippet}
		</SettingsRow>
	</SettingsSection>
{/snippet}
{#snippet prunePanel()}
	<!-- Reset replaces the form inputs. Discard the pickers' temporary age values with them. -->
	{#key formInputs.pruneContainerMode}
		<SettingsSection title={m.prune_options_title()} description={m.prune_options_description()}>
			<SettingsRow
				label={m.containers()}
				info={m.scheduled_prune_containers_description()}
				layout="default"
				mixed={mixed('pruneContainerMode') || mixed('pruneContainerUntil')}
			>
				<PruneModePicker
					modeOptions={pruneContainerModes}
					bind:value={formInputs.pruneContainerMode.value}
					bind:untilValue={formInputs.pruneContainerUntil.value}
				/>
			</SettingsRow>
			<SettingsRow
				label={m.images()}
				info={m.scheduled_prune_images_description()}
				layout="default"
				mixed={mixed('pruneImageMode') || mixed('pruneImageUntil')}
			>
				<PruneModePicker
					modeOptions={pruneImageModes}
					bind:value={formInputs.pruneImageMode.value}
					bind:untilValue={formInputs.pruneImageUntil.value}
				/>
			</SettingsRow>
			<SettingsRow
				label={m.resource_volumes_cap()}
				info={m.scheduled_prune_volumes_description()}
				layout="default"
				mixed={mixed('pruneVolumeMode')}
			>
				<PruneModePicker
					modeOptions={pruneVolumeModes}
					bind:value={formInputs.pruneVolumeMode.value}
					warningTitle={m.prune_volumes_warning_title()}
					warningDescription={m.scheduled_prune_volumes_warning()}
				/>
			</SettingsRow>
			<SettingsRow
				label={m.resource_networks_cap()}
				info={m.scheduled_prune_networks_description()}
				layout="default"
				mixed={mixed('pruneNetworkMode') || mixed('pruneNetworkUntil')}
			>
				<PruneModePicker
					modeOptions={pruneNetworkModes}
					bind:value={formInputs.pruneNetworkMode.value}
					bind:untilValue={formInputs.pruneNetworkUntil.value}
				/>
			</SettingsRow>
			<SettingsRow
				label={m.build_cache()}
				info={m.scheduled_prune_build_cache_description()}
				layout="default"
				mixed={mixed('pruneBuildCacheMode') || mixed('pruneBuildCacheUntil')}
			>
				<PruneModePicker
					modeOptions={pruneBuildCacheModes}
					bind:value={formInputs.pruneBuildCacheMode.value}
					bind:untilValue={formInputs.pruneBuildCacheUntil.value}
				/>
			</SettingsRow>
		</SettingsSection>
	{/key}
{/snippet}
<SettingsPanels
	panels={[
		{ title: m.environments_docker_settings_title(), content: defaultsPanel },
		{ title: m.projects_title(), content: projectsPanel },
		{
			title: m.prune_options_title(),
			content: prunePanel
		}
	]}
/>
