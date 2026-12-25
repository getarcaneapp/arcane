<script lang="ts">
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { m } from '#lib/paraglide/messages.js';

	import SettingsPanels from '../settings-panels.svelte';
	import type { LockableFormTabProps } from './tab-props';

	let { formInputs = $bindable(), lock, mixed }: LockableFormTabProps = $props();
</script>

{#snippet history()}
	<SettingsSection>
		<SettingsRow
			for="activity-history-retention-days"
			label={m.activity_history_retention_days()}
			layout="switch"
			info={m.activity_history_retention_days_description()}
			helpText={m.activity_history_retention_days_help()}
			error={formInputs.activityHistoryRetentionDays.error}
			lock={lock('activityHistoryRetentionDays')}
			mixed={mixed('activityHistoryRetentionDays')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="activity-history-retention-days"
					type="number"
					placeholder={
						mixed('activityHistoryRetentionDays') ? m.mixed() : m.activity_history_retention_days_placeholder()
					}
					bind:value={formInputs.activityHistoryRetentionDays.value}
					aria-invalid={!!formInputs.activityHistoryRetentionDays.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow
			for="activity-history-max-entries"
			label={m.activity_history_max_entries()}
			layout="switch"
			info={m.activity_history_max_entries_description()}
			helpText={m.activity_history_max_entries_help()}
			error={formInputs.activityHistoryMaxEntries.error}
			lock={lock('activityHistoryMaxEntries')}
			mixed={mixed('activityHistoryMaxEntries')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="activity-history-max-entries"
					type="number"
					placeholder={mixed('activityHistoryMaxEntries') ? m.mixed() : m.activity_history_max_entries_placeholder()}
					bind:value={formInputs.activityHistoryMaxEntries.value}
					aria-invalid={!!formInputs.activityHistoryMaxEntries.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow
			for="activity-max-concurrent"
			label={m.activity_max_concurrent()}
			layout="switch"
			info={m.activity_max_concurrent_description()}
			helpText={m.activity_max_concurrent_help()}
			error={formInputs.maxConcurrentActivities.error}
			lock={lock('maxConcurrentActivities')}
			mixed={mixed('maxConcurrentActivities')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="activity-max-concurrent"
					type="number"
					placeholder={mixed('maxConcurrentActivities') ? m.mixed() : m.activity_max_concurrent_placeholder()}
					bind:value={formInputs.maxConcurrentActivities.value}
					aria-invalid={!!formInputs.maxConcurrentActivities.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
		</SettingsRow>
	</SettingsSection>
{/snippet}
{#snippet logs()}
	<SettingsSection>
		<SettingsRow
			for="upgrade-log-retention-days"
			label={m.upgrade_log_retention_days()}
			layout="switch"
			info={m.upgrade_log_retention_days_description()}
			helpText={m.upgrade_log_retention_days_help()}
			error={formInputs.upgradeLogRetentionDays.error}
			lock={lock('upgradeLogRetentionDays')}
			mixed={mixed('upgradeLogRetentionDays')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="upgrade-log-retention-days"
					type="number"
					bind:value={formInputs.upgradeLogRetentionDays.value}
					aria-invalid={!!formInputs.upgradeLogRetentionDays.error}
					placeholder={mixed('upgradeLogRetentionDays') ? m.mixed() : undefined}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
		</SettingsRow>
	</SettingsSection>
{/snippet}
<SettingsPanels
	panels={[
		{ title: m.activity_history_section_title(), content: history },
		{ title: m.upgrade_logs_section_title(), content: logs }
	]}
/>
