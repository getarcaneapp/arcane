<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Label } from '@getarcaneapp/ui/label';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';
	import { SvelteSet } from 'svelte/reactivity';

	import ResourceList from '#lib/components/form/resource-list.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import { m } from '#lib/paraglide/messages.js';
	const events = $derived([
		{
			key: 'eventImageUpdate',
			label: m.notifications_event_image_update_label(),
			description: m.notifications_event_image_update_description()
		},
		{
			key: 'eventContainerUpdate',
			label: m.notifications_event_container_update_label(),
			description: m.notifications_event_container_update_description()
		},
		{
			key: 'eventDeploymentSuccessful',
			label: m.deployment_successful(),
			description: m.deployment_successful_description()
		},
		{ key: 'eventDeploymentFailed', label: m.progress_deploy_failed(), description: m.deployment_failed_description() },
		{
			key: 'eventPruneReport',
			label: m.notifications_event_prune_report_label(),
			description: m.notifications_event_prune_report_description()
		},
		{
			key: 'eventVulnerabilityFound',
			label: m.notifications_event_vulnerability_found_label(),
			description: m.notifications_event_vulnerability_found_description()
		},
		{
			key: 'eventAutoHeal',
			label: m.notifications_event_auto_heal_label(),
			description: m.notifications_event_auto_heal_description()
		},
		{
			key: 'eventMetricsAlert',
			label: m.notifications_event_metrics_alert_label(),
			description: m.notifications_event_metrics_alert_description()
		},
		{
			key: 'eventRiskAlert',
			label: m.risk_score_alert(),
			description: m.risk_score_alert_description()
		},
		{
			key: 'eventContainerOom',
			label: m.notifications_event_container_oom_label(),
			description: m.notifications_event_container_oom_description()
		},
		{
			key: 'eventContainerDied',
			label: m.notifications_event_container_died_label(),
			description: m.notifications_event_container_died_description()
		},
		{
			key: 'eventContainerUnhealthy',
			label: m.notifications_event_container_unhealthy_label(),
			description: m.notifications_event_container_unhealthy_description()
		}
	] as const);
	type EventKey = (typeof events)[number]['key'];
	let {
		values,
		disabled,
		onApply
	}: { values: Record<EventKey, boolean>; disabled: boolean; onApply: (selected: ReadonlySet<EventKey>) => void } =
		$props();
	let open = $state(false);
	const selected = new SvelteSet<EventKey>();
	const enabled = $derived(events.filter((event) => values[event.key]));
</script>

<SettingsRow
	label={m.notifications_events_title()}
	description={m.selected_count({ count: enabled.length })}
	layout="switch"
>
	<ArcaneButton
		action="base"
		customLabel={m.choose_events()}
		onclick={() => {
			selected.clear();
			for (const event of enabled) selected.add(event.key);
			open = true;
		}}
	/>
</SettingsRow>
<ResponsiveDialog bind:open variant="sheet" title={m.notifications_events_title()} contentClass="sm:max-w-xl">
	<ResourceList
		items={[...events]}
		placeholder={m.search()}
		searchText={(event) => event.label}
		filters={[{ value: 'selected', label: m.selected_only(), matches: (event) => selected.has(event.key) }]}
		selected={(event) => selected.has(event.key)}
		selectable={() => !disabled}
		toggle={(items, checked) => {
			for (const event of items) {
				if (checked) selected.add(event.key);
				else selected.delete(event.key);
			}
		}}
	>
		{#snippet row(event, id)}
			<Label for={id} class="block grow cursor-pointer">
				{event.label}<span class="mt-1 block text-xs font-normal text-muted-foreground">{event.description}</span>
			</Label>
		{/snippet}
	</ResourceList>
	{#snippet footer()}
		<div class="flex w-full flex-wrap items-center gap-2">
			<span class="mr-auto text-sm">{m.selected_count({ count: selected.size })}</span>
			<ArcaneButton
				action="base"
				tone="ghost"
				customLabel={m.common_clear()}
				disabled={disabled || !selected.size}
				onclick={() => selected.clear()}
			/>
			<ArcaneButton action="cancel" tone="outline" onclick={() => (open = false)} />
			<ArcaneButton
				action="confirm"
				customLabel={m.apply()}
				{disabled}
				onclick={() => {
					onApply(selected);
					open = false;
				}}
			/>
		</div>
	{/snippet}
</ResponsiveDialog>
