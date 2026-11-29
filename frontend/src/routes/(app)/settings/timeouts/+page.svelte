<script lang="ts">
	import EnvironmentSettingsPage from '#lib/components/settings/environment/environment-settings-page.svelte';
	import TimeoutsTab from '#lib/components/settings/environment/timeouts-tab.svelte';
	import { m } from '#lib/paraglide/messages.js';
</script>

<EnvironmentSettingsPage
	title={m.timeouts_settings()}
	description={m.timeouts_settings_description()}
	keys={[
		'dockerApiTimeout',
		'dockerImagePullTimeout',
		'deployWaitTimeout',
		'jobRunTimeout',
		'trivyScanTimeout',
		'gitOperationTimeout',
		'httpClientTimeout',
		'registryTimeout',
		'registryTagTimeout',
		'proxyRequestTimeout',
		'containerOperationTimeout',
		'imageOperationTimeout',
		'volumeOperationTimeout',
		'networkOperationTimeout',
		'swarmOperationTimeout',
		'projectOperationTimeout',
		'projectTransferTimeout',
		'gitSyncTimeout'
	]}
>
	{#snippet content({ formInputs, mixed, lock })}
		<TimeoutsTab {formInputs} {mixed} {lock} />
	{/snippet}
</EnvironmentSettingsPage>
