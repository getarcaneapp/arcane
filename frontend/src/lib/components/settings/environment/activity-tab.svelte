<script lang="ts">
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { m } from '#lib/paraglide/messages.js';

	import type { LockableFormTabProps } from './tab-props';

	let { formInputs = $bindable(), lock, mixed }: LockableFormTabProps = $props();
</script>

<div class="space-y-8">
	<SettingsSection title={m.activity_history_section_title()}>
		<SettingsRow
			for="activity-history-retention-days"
			label={m.activity_history_retention_days()}
			description={m.activity_history_retention_days_description()}
			helpText={m.activity_history_retention_days_help()}
			error={formInputs.activityHistoryRetentionDays.error}
			lock={lock('activityHistoryRetentionDays')}
			mixed={mixed('activityHistoryRetentionDays')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="activity-history-retention-days"
					type="number"
					placeholder={mixed('activityHistoryRetentionDays') ? m.mixed() : m.activity_history_retention_days_placeholder()}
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
			description={m.activity_history_max_entries_description()}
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
			description={m.activity_max_concurrent_description()}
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
	<SettingsSection title={m.metrics_history()}>
		<SettingsRow
			for="metrics-enabled"
			label={m.metrics_history()}
			description={m.metrics_history_description()}
			layout="switch"
			lock={lock('metricsEnabled')}
			mixed={mixed('metricsEnabled')}
		>
			{#snippet children({ describedBy })}
				<Switch
					id="metrics-enabled"
					bind:checked={formInputs.metricsEnabled.value}
					aria-describedby={describedBy}
					data-mixed={!!mixed('metricsEnabled') || undefined}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow
			for="metrics-sample-interval"
			label={m.metrics_sample_interval()}
			description={m.metrics_sample_interval_description()}
			error={formInputs.metricsSampleInterval.error}
			lock={lock('metricsSampleInterval')}
			mixed={mixed('metricsSampleInterval')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="metrics-sample-interval"
					type="number"
					min={10}
					max={3600}
					bind:value={formInputs.metricsSampleInterval.value}
					aria-invalid={!!formInputs.metricsSampleInterval.error}
					placeholder={mixed('metricsSampleInterval') ? m.mixed() : undefined}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow
			for="metrics-retention-days"
			label={m.metrics_retention()}
			description={m.metrics_retention_description()}
			error={formInputs.metricsRetentionDays.error}
			lock={lock('metricsRetentionDays')}
			mixed={mixed('metricsRetentionDays')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="metrics-retention-days"
					type="number"
					min={1}
					max={90}
					bind:value={formInputs.metricsRetentionDays.value}
					aria-invalid={!!formInputs.metricsRetentionDays.error}
					placeholder={mixed('metricsRetentionDays') ? m.mixed() : undefined}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
		</SettingsRow>
	</SettingsSection>
	<SettingsSection title={m.upgrade_logs_section_title()}>
		<SettingsRow
			for="upgrade-log-retention-days"
			label={m.upgrade_log_retention_days()}
			description={m.upgrade_log_retention_days_description()}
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
</div>
