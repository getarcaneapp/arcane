<script lang="ts">
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { m } from '#lib/paraglide/messages.js';

	import SettingsPanels from '../settings-panels.svelte';
	import type { LockableFormTabProps } from './tab-props';

	let { formInputs = $bindable(), lock, mixed }: LockableFormTabProps = $props();

	type MetricsSwitchKey = 'metricsEnabled' | 'metricsAlertsEnabled';
	type MetricsNumberKey =
		| 'metricsSampleInterval'
		| 'metricsRetentionDays'
		| 'metricsAlertCpuPercent'
		| 'metricsAlertMemoryPercent'
		| 'metricsAlertDiskPercent'
		| 'metricsAlertCpuTemperature'
		| 'metricsAlertDurationMinutes';
</script>

{#snippet switchRow(key: MetricsSwitchKey, id: string, label: string, description: string)}
	<SettingsRow for={id} {label} {description} layout="switch" lock={lock(key)} mixed={mixed(key)}>
		{#snippet children({ describedBy })}
			<Switch {id} bind:checked={formInputs[key].value} aria-describedby={describedBy} data-mixed={!!mixed(key) || undefined} />
		{/snippet}
	</SettingsRow>
{/snippet}

{#snippet numberRow(key: MetricsNumberKey, id: string, label: string, description: string, min: number, max: number)}
	<SettingsRow
		for={id}
		{label}
		layout="switch"
		info={description}
		error={formInputs[key].error}
		lock={lock(key)}
		mixed={mixed(key)}
	>
		{#snippet children({ describedBy, errorId })}
			<Input
				{id}
				class="w-28"
				type="number"
				{min}
				{max}
				bind:value={formInputs[key].value}
				aria-invalid={!!formInputs[key].error}
				placeholder={mixed(key) ? m.mixed() : undefined}
				aria-describedby={describedBy}
				aria-errormessage={errorId}
			/>
		{/snippet}
	</SettingsRow>
{/snippet}

{#snippet history()}
	<!-- Agents on older versions do not report these settings. -->
	{#if formInputs.metricsEnabled}
		<SettingsSection>
			{@render switchRow('metricsEnabled', 'metrics-enabled', m.common_enabled(), m.metrics_history_description())}
			{@render numberRow(
				'metricsSampleInterval',
				'metrics-sample-interval',
				m.metrics_sample_interval(),
				m.metrics_sample_interval_description(),
				10,
				3600
			)}
			{@render numberRow(
				'metricsRetentionDays',
				'metrics-retention-days',
				m.metrics_retention(),
				m.metrics_retention_description(),
				1,
				90
			)}
		</SettingsSection>
	{/if}
{/snippet}
{#snippet alerts()}
	{#if formInputs.metricsAlertsEnabled}
		<SettingsSection>
			{@render switchRow(
				'metricsAlertsEnabled',
				'metrics-alerts-enabled',
				m.common_enabled(),
				`${m.metrics_alerts_description()} ${m.threshold_zero_hint()}`
			)}
			{@render numberRow(
				'metricsAlertCpuPercent',
				'metrics-alert-cpu-percent',
				m.metrics_alert_cpu_percent(),
				m.metrics_alert_cpu_percent_description(),
				0,
				100
			)}
			{@render numberRow(
				'metricsAlertMemoryPercent',
				'metrics-alert-memory-percent',
				m.metrics_alert_memory_percent(),
				m.metrics_alert_memory_percent_description(),
				0,
				100
			)}
			{@render numberRow(
				'metricsAlertDiskPercent',
				'metrics-alert-disk-percent',
				m.metrics_alert_disk_percent(),
				m.metrics_alert_disk_percent_description(),
				0,
				100
			)}
			{#if formInputs.metricsAlertCpuTemperature}
				{@render numberRow(
					'metricsAlertCpuTemperature',
					'metrics-alert-cpu-temperature',
					m.cpu_temperature_threshold(),
					m.cpu_temperature_threshold_description(),
					0,
					150
				)}
			{/if}
			{@render numberRow(
				'metricsAlertDurationMinutes',
				'metrics-alert-duration-minutes',
				m.metrics_alert_duration_minutes(),
				m.metrics_alert_duration_minutes_description(),
				1,
				1440
			)}
		</SettingsSection>
	{/if}
{/snippet}
<SettingsPanels
	panels={[
		{
			title: m.metrics_history(),
			content: history,
			available: !!formInputs.metricsEnabled
		},
		{
			title: m.metrics_alerts(),
			content: alerts,
			available: !!formInputs.metricsAlertsEnabled
		}
	]}
/>
