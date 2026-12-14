<script lang="ts">
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import SettingsPanels from '#lib/components/settings/settings-panels.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { m } from '#lib/paraglide/messages.js';

	import type { BuildsTabProps } from './tab-props';

	let { formInputs = $bindable(), settings, lock, mixed }: BuildsTabProps = $props();

	const supportsBuildHistoryRetention = $derived(settings.values.buildHistoryRetentionDays !== undefined);
	const providerOptions = $derived([
		{ label: m.local_docker(), value: 'local' },
		{ label: m.depot(), value: 'depot' }
	]);
</script>

{#snippet providerPanel()}
	<SettingsSection title={m.common_general()}>
		<SettingsRow
			for="build-provider"
			label={m.build_settings_default_provider_label()}
			info={m.build_settings_default_provider_description()}
			error={formInputs.buildProvider.error}
			lock={lock('buildProvider')}
			mixed={mixed('buildProvider')}
		>
			{#snippet children({ describedBy, errorId })}
				<SelectWithLabel
					id="build-provider"
					name="buildProvider"
					hideLabel
					bind:value={formInputs.buildProvider.value}
					label={m.build_settings_default_provider_label()}
					options={providerOptions}
					placeholder={mixed('buildProvider') ? m.mixed() : undefined}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
		</SettingsRow>
		{#if formInputs.buildProvider.value === 'depot'}
			{@render depotCredentials()}
		{/if}
		<SettingsRow
			for="build-timeout"
			label={m.build_settings_timeout_label()}
			info={m.build_settings_timeout_description()}
			helpText={m.build_settings_timeout_help()}
			error={formInputs.buildTimeout.error}
			lock={lock('buildTimeout')}
			mixed={mixed('buildTimeout')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="build-timeout"
					type="number"
					placeholder={mixed('buildTimeout') ? m.mixed() : m.build_settings_timeout_placeholder()}
					bind:value={formInputs.buildTimeout.value}
					aria-invalid={!!formInputs.buildTimeout.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
		</SettingsRow>
		{#if supportsBuildHistoryRetention}
			<SettingsRow
				for="build-history-retention-days"
				label={m.build_history_retention_days()}
				description={m.build_history_retention_days_description()}
				helpText={m.build_history_retention_days_help()}
				error={formInputs.buildHistoryRetentionDays.error}
				lock={lock('buildHistoryRetentionDays')}
				mixed={mixed('buildHistoryRetentionDays')}
			>
				{#snippet children({ describedBy, errorId })}
					<Input
						id="build-history-retention-days"
						type="number"
						placeholder={mixed('buildHistoryRetentionDays') ? m.mixed() : m.build_history_retention_days_placeholder()}
						bind:value={formInputs.buildHistoryRetentionDays.value}
						aria-invalid={!!formInputs.buildHistoryRetentionDays.error}
						aria-describedby={describedBy}
						aria-errormessage={errorId}
					/>
				{/snippet}
			</SettingsRow>
		{/if}
	</SettingsSection>
{/snippet}
{#snippet workspacePanel()}
	<SettingsSection title={m.build_workspace()}>
		<SettingsRow
			for="builds-directory"
			label={m.build_settings_directory_label()}
			info={m.build_settings_directory_description()}
			helpText={m.build_settings_directory_help()}
			error={formInputs.buildsDirectory.error}
			lock={lock('buildsDirectory')}
			mixed={mixed('buildsDirectory')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="builds-directory"
					placeholder={mixed('buildsDirectory') ? m.mixed() : m.build_settings_directory_placeholder()}
					bind:value={formInputs.buildsDirectory.value}
					aria-invalid={!!formInputs.buildsDirectory.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
		</SettingsRow>
		{#if formInputs.buildDefaultPlatforms}
			<SettingsRow
				for="build-default-platforms"
				label={m.platforms_label()}
				description={m.manual_build_defaults()}
				info={m.platforms_description()}
				lock={lock('buildDefaultPlatforms')}
				mixed={mixed('buildDefaultPlatforms')}
				error={formInputs.buildDefaultPlatforms.error}
			>
				{#snippet children({ describedBy, errorId })}
					<Input
						id="build-default-platforms"
						placeholder={mixed('buildDefaultPlatforms') ? m.mixed() : m.platforms_placeholder()}
						bind:value={formInputs.buildDefaultPlatforms.value}
						aria-describedby={describedBy}
						aria-invalid={!!formInputs.buildDefaultPlatforms.error}
						aria-errormessage={errorId}
					/>
				{/snippet}
			</SettingsRow>
		{/if}
		{#each ['buildDefaultPull', 'buildDefaultNoCache'] as const as key (key)}
			{#if formInputs[key]}
				<SettingsRow
					for={key}
					layout="switch"
					label={key === 'buildDefaultPull' ? m.build_pull_base_images_label() : m.build_no_cache_label()}
					info={key === 'buildDefaultPull' ? m.build_pull_base_images_description() : m.build_no_cache_description()}
					lock={lock(key)}
					mixed={mixed(key)}
				>
					<Switch id={key} bind:checked={formInputs[key].value} data-mixed={!!mixed(key) || undefined} />
				</SettingsRow>
			{/if}
		{/each}
	</SettingsSection>
{/snippet}
{#snippet depotCredentials()}
	<SettingsRow
		for="depot-project-id"
		label={m.build_settings_depot_project_id_label()}
		info={m.build_settings_depot_project_id_description()}
		error={formInputs.depotProjectId.error}
		lock={lock('depotProjectId')}
		mixed={mixed('depotProjectId')}
	>
		{#snippet children({ describedBy, errorId })}
			<Input
				id="depot-project-id"
				placeholder={mixed('depotProjectId') ? m.mixed() : m.build_settings_depot_project_id_placeholder()}
				autocomplete="off"
				bind:value={formInputs.depotProjectId.value}
				aria-invalid={!!formInputs.depotProjectId.error}
				aria-describedby={describedBy}
				aria-errormessage={errorId}
			/>
		{/snippet}
	</SettingsRow>
	<SettingsRow
		for="depot-token"
		label={m.build_settings_depot_token_label()}
		description={m.build_settings_depot_token_description()}
		error={formInputs.depotToken.error}
		lock={lock('depotToken')}
		mixed={mixed('depotToken')}
	>
		{#snippet children({ describedBy, errorId })}
			<Input
				id="depot-token"
				type="password"
				autocomplete="new-password"
				placeholder={mixed('depotToken') ? m.mixed() : m.build_settings_depot_token_placeholder()}
				bind:value={formInputs.depotToken.value}
				aria-invalid={!!formInputs.depotToken.error}
				aria-describedby={describedBy}
				aria-errormessage={errorId}
			/>
		{/snippet}
	</SettingsRow>
{/snippet}
<SettingsPanels
	panels={[
		{ title: m.common_general(), content: providerPanel },
		{ title: m.build_workspace(), content: workspacePanel }
	]}
/>
