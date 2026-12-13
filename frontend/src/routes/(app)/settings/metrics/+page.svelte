<script lang="ts">
	import EnvironmentSettingsPage from '#lib/components/settings/environment/environment-settings-page.svelte';
	import MetricsTab from '#lib/components/settings/environment/metrics-tab.svelte';
	import { m } from '#lib/paraglide/messages.js';
</script>

<EnvironmentSettingsPage
	title={m.containers_nav_metrics()}
	description={m.metrics_settings_description()}
	keys={[
		'metricsEnabled',
		'metricsSampleInterval',
		'metricsRetentionDays',
		'metricsAlertsEnabled',
		'metricsAlertCpuPercent',
		'metricsAlertMemoryPercent',
		'metricsAlertDiskPercent',
		'metricsAlertCpuTemperature',
		'metricsAlertDurationMinutes'
	]}
>
	{#snippet content({ formInputs, mixed, lock })}
		<MetricsTab {formInputs} {mixed} {lock} />
	{/snippet}
</EnvironmentSettingsPage>
