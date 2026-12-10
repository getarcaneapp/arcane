<script lang="ts">
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		providerId: string;
		eventImageUpdate: boolean;
		eventContainerUpdate: boolean;
		eventVulnerabilityFound: boolean;
		eventPruneReport: boolean;
		eventAutoHeal: boolean;
		eventMetricsAlert: boolean;
		eventContainerOom: boolean;
		eventContainerDied: boolean;
		eventContainerUnhealthy: boolean;
		disabled?: boolean;
	}

	let {
		providerId,
		eventImageUpdate = $bindable(),
		eventContainerUpdate = $bindable(),
		eventVulnerabilityFound = $bindable(),
		eventPruneReport = $bindable(),
		eventAutoHeal = $bindable(),
		eventMetricsAlert = $bindable(),
		eventContainerOom = $bindable(),
		eventContainerDied = $bindable(),
		eventContainerUnhealthy = $bindable(),
		disabled = false
	}: Props = $props();
</script>

<!-- Rendered inside the provider section, so each event is its own row. -->
<SettingsRow
	for="{providerId}-event-image-update"
	label={m.notifications_event_image_update_label()}
	description={m.notifications_event_image_update_description()}
	layout="switch"
>
	{#snippet children({ describedBy })}
		<Switch id="{providerId}-event-image-update" bind:checked={eventImageUpdate} {disabled} aria-describedby={describedBy} />
	{/snippet}
</SettingsRow>
<SettingsRow
	for="{providerId}-event-container-update"
	label={m.notifications_event_container_update_label()}
	description={m.notifications_event_container_update_description()}
	layout="switch"
>
	{#snippet children({ describedBy })}
		<Switch
			id="{providerId}-event-container-update"
			bind:checked={eventContainerUpdate}
			{disabled}
			aria-describedby={describedBy}
		/>
	{/snippet}
</SettingsRow>
<SettingsRow
	for="{providerId}-event-prune-report"
	label={m.notifications_event_prune_report_label()}
	description={m.notifications_event_prune_report_description()}
	layout="switch"
>
	{#snippet children({ describedBy })}
		<Switch id="{providerId}-event-prune-report" bind:checked={eventPruneReport} {disabled} aria-describedby={describedBy} />
	{/snippet}
</SettingsRow>
<SettingsRow
	for="{providerId}-event-vulnerability-found"
	label={m.notifications_event_vulnerability_found_label()}
	description={m.notifications_event_vulnerability_found_description()}
	layout="switch"
>
	{#snippet children({ describedBy })}
		<Switch
			id="{providerId}-event-vulnerability-found"
			bind:checked={eventVulnerabilityFound}
			{disabled}
			aria-describedby={describedBy}
		/>
	{/snippet}
</SettingsRow>
<SettingsRow
	for="{providerId}-event-auto-heal"
	label={m.notifications_event_auto_heal_label()}
	description={m.notifications_event_auto_heal_description()}
	layout="switch"
>
	{#snippet children({ describedBy })}
		<Switch id="{providerId}-event-auto-heal" bind:checked={eventAutoHeal} {disabled} aria-describedby={describedBy} />
	{/snippet}
</SettingsRow>
<SettingsRow
	for="{providerId}-event-metrics-alert"
	label={m.notifications_event_metrics_alert_label()}
	description={m.notifications_event_metrics_alert_description()}
	layout="switch"
>
	{#snippet children({ describedBy })}
		<Switch id="{providerId}-event-metrics-alert" bind:checked={eventMetricsAlert} {disabled} aria-describedby={describedBy} />
	{/snippet}
</SettingsRow>
<SettingsRow
	for="{providerId}-event-container-oom"
	label={m.notifications_event_container_oom_label()}
	description={m.notifications_event_container_oom_description()}
	layout="switch"
>
	{#snippet children({ describedBy })}
		<Switch id="{providerId}-event-container-oom" bind:checked={eventContainerOom} {disabled} aria-describedby={describedBy} />
	{/snippet}
</SettingsRow>
<SettingsRow
	for="{providerId}-event-container-died"
	label={m.notifications_event_container_died_label()}
	description={m.notifications_event_container_died_description()}
	layout="switch"
>
	{#snippet children({ describedBy })}
		<Switch id="{providerId}-event-container-died" bind:checked={eventContainerDied} {disabled} aria-describedby={describedBy} />
	{/snippet}
</SettingsRow>
<SettingsRow
	for="{providerId}-event-container-unhealthy"
	label={m.notifications_event_container_unhealthy_label()}
	description={m.notifications_event_container_unhealthy_description()}
	layout="switch"
>
	{#snippet children({ describedBy })}
		<Switch
			id="{providerId}-event-container-unhealthy"
			bind:checked={eventContainerUnhealthy}
			{disabled}
			aria-describedby={describedBy}
		/>
	{/snippet}
</SettingsRow>
