<script lang="ts">
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import SettingsPanels from '#lib/components/settings/settings-panels.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as ButtonGroup from '#lib/components/ui/button-group/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { m } from '#lib/paraglide/messages.js';

	import type { LockableFormTabProps } from './tab-props';

	let { formInputs = $bindable(), lock, mixed }: LockableFormTabProps = $props();

	type TimeoutKey =
		| 'dockerApiTimeout'
		| 'dockerImagePullTimeout'
		| 'deployWaitTimeout'
		| 'jobRunTimeout'
		| 'trivyScanTimeout'
		| 'containerOperationTimeout'
		| 'imageOperationTimeout'
		| 'volumeOperationTimeout'
		| 'networkOperationTimeout'
		| 'swarmOperationTimeout'
		| 'projectOperationTimeout'
		| 'projectTransferTimeout'
		| 'gitOperationTimeout'
		| 'gitSyncTimeout'
		| 'httpClientTimeout'
		| 'registryTimeout'
		| 'registryTagTimeout'
		| 'proxyRequestTimeout';
</script>

{#snippet timeout(
	key: TimeoutKey,
	id: string,
	label: string,
	description: string,
	seconds: number,
	range: string,
	operations: string[]
)}
	{#if formInputs[key]}
		{const [min, max] = $derived(range.split('-').map(Number))}
		{const value = $derived(formInputs[key].value)}
		<SettingsRow
			for={id}
			{label}
			info={`${description}\n${m.timeouts_seconds_help({ range })}`}
			layout="switch"
			error={formInputs[key].error}
			lock={lock(key)}
			mixed={mixed(key)}
		>
			{#snippet infoExtra()}
				{#if operations.length}
					<ul class="mt-2 flex flex-wrap gap-1" aria-label={m.covers()}>
						{#each operations as operation (operation)}
							<li><Badge variant="gray" size="xs">{operation}</Badge></li>
						{/each}
					</ul>
				{/if}
			{/snippet}
			{#snippet children({ describedBy, errorId })}
				<div class="flex flex-wrap items-center justify-end gap-2">
					{#if !mixed(key) && formInputs[key].value !== seconds}
						<ArcaneButton
							action="base"
							tone="ghost"
							customLabel={m.common_reset()}
							title={m.timeout_default({ seconds })}
							aria-label={`${m.reset_to_default()}: ${label} (${seconds} ${m.seconds_unit()})`}
							onclick={() => (formInputs[key].value = seconds)}
						/>
					{/if}
					<ButtonGroup.Root class="w-40" aria-label={label}>
						<ArcaneButton
							action="base"
							size="icon"
							aria-label={m.decrease_timeout({ label })}
							disabled={!Number.isFinite(value) || value <= min!}
							onclick={() => (formInputs[key].value = value - 1)}
						>
							−
						</ArcaneButton>
						<Input
							{id}
							class="appearance-none text-center [&::-webkit-inner-spin-button]:appearance-none"
							{min}
							{max}
							type="number"
							placeholder={mixed(key) ? m.mixed() : String(seconds)}
							bind:value={formInputs[key].value}
							aria-invalid={!!formInputs[key].error}
							aria-describedby={describedBy}
							aria-errormessage={errorId}
						/>
						<ArcaneButton
							action="base"
							size="icon"
							aria-label={m.increase_timeout({ label })}
							disabled={!Number.isFinite(value) || value >= max!}
							onclick={() => (formInputs[key].value = value + 1)}
						>
							+
						</ArcaneButton>
					</ButtonGroup.Root>
				</div>
			{/snippet}
		</SettingsRow>
	{/if}
{/snippet}
{#snippet dockerOperations()}
	<SettingsSection title={m.timeouts_docker_operations()}>
		{@render timeout(
			'dockerApiTimeout',
			'docker-api-timeout',
			m.docker_api_timeout(),
			m.docker_api_timeout_description(),
			30,
			'1-3600',
			[
				m.system_info(),
				m.prune(),
				m.upgrade(),
				m.updater(),
				m.volumes_nav_backups(),
				m.vulnerability_scans(),
				m.update_checks()
			]
		)}
		{@render timeout(
			'dockerImagePullTimeout',
			'docker-image-pull-timeout',
			m.docker_image_pull_timeout(),
			m.docker_image_pull_timeout_description(),
			600,
			'30-7200',
			[m.pull(), m.upgrade(), m.updater(), m.vulnerability_scans()]
		)}
		{@render timeout(
			'deployWaitTimeout',
			'deploy-wait-timeout',
			m.deploy_wait_timeout(),
			m.deploy_wait_timeout_description(),
			600,
			'30-14400',
			[m.deploy(), m.common_update()]
		)}
		{@render timeout(
			'jobRunTimeout',
			'job-run-timeout',
			m.job_run_timeout(),
			m.job_run_timeout_description(),
			1800,
			'30-14400',
			[m.jobs()]
		)}
		{@render timeout(
			'trivyScanTimeout',
			'trivy-scan-timeout',
			m.trivy_scan_timeout(),
			m.trivy_scan_timeout_description(),
			900,
			'60-14400',
			[m.vulnerability_scans()]
		)}
	</SettingsSection>
{/snippet}
{#snippet resourceOperations()}
	<SettingsSection title={m.resource_operations()}>
		{@render timeout(
			'containerOperationTimeout',
			'container-operation-timeout',
			m.container_operation_timeout(),
			m.container_operation_timeout_description(),
			30,
			'1-3600',
			[
				m.common_create(),
				m.common_start(),
				m.common_pause(),
				m.common_unpause(),
				m.common_kill(),
				m.common_remove(),
				m.common_edit(),
				m.common_redeploy(),
				m.common_inspect(),
				m.containers_processes_title()
			]
		)}
		{@render timeout(
			'imageOperationTimeout',
			'image-operation-timeout',
			m.image_operation_timeout(),
			m.image_operation_timeout_description(),
			30,
			'1-3600',
			[
				m.common_inspect(),
				m.history(),
				m.tag(),
				m.common_remove(),
				m.search(),
				m.images_attestations_title(),
				m.images_patch()
			]
		)}
		{@render timeout(
			'volumeOperationTimeout',
			'volume-operation-timeout',
			m.volume_operation_timeout(),
			m.volume_operation_timeout_description(),
			30,
			'1-3600',
			[
				m.common_create(),
				m.common_remove(),
				m.rename(),
				m.common_inspect(),
				m.list(),
				m.common_usage(),
				m.registries_browse(),
				m.volumes_workspace_backup(),
				m.vuln_bulk_restore(),
				m.common_download(),
				m.images_export()
			]
		)}
		{@render timeout(
			'networkOperationTimeout',
			'network-operation-timeout',
			m.network_operation_timeout(),
			m.network_operation_timeout_description(),
			30,
			'1-3600',
			[
				m.common_create(),
				m.common_remove(),
				m.common_inspect(),
				m.list(),
				m.common_connect(),
				m.common_disconnect(),
				m.prune(),
				m.networks_topology_button()
			]
		)}
		{@render timeout(
			'swarmOperationTimeout',
			'swarm-operation-timeout',
			m.swarm_operation_timeout(),
			m.swarm_operation_timeout_description(),
			30,
			'1-3600',
			[
				m.services(),
				m.nodes(),
				m.swarm_stacks_title(),
				m.swarm_configs_title(),
				m.swarm_secrets_title(),
				m.tasks(),
				m.cluster(),
				m.swarm_cluster_join_tokens_title()
			]
		)}
	</SettingsSection>
{/snippet}
{#snippet projectOperations()}
	<SettingsSection title={m.project_operations()}>
		{@render timeout(
			'projectOperationTimeout',
			'project-operation-timeout',
			m.project_operation_timeout(),
			m.project_operation_timeout_description(),
			30,
			'1-3600',
			[m.common_restart(), m.lifecycle_scripts(), m.volumes_workspace_backup()]
		)}
		{@render timeout(
			'projectTransferTimeout',
			'project-transfer-timeout',
			m.project_transfer_timeout(),
			m.project_transfer_timeout_description(),
			1800,
			'60-14400',
			[m.transfer()]
		)}
	</SettingsSection>
{/snippet}
{#snippet gitOperations()}
	<SettingsSection title={m.timeouts_git_operations()}>
		{@render timeout(
			'gitOperationTimeout',
			'git-operation-timeout',
			m.git_operation_timeout(),
			m.git_operation_timeout_description(),
			300,
			'30-3600',
			[m.test_connection(), m.branches(), m.registries_browse()]
		)}
		{@render timeout(
			'gitSyncTimeout',
			'git-sync-timeout',
			m.git_sync_timeout(),
			m.git_sync_timeout_description(),
			300,
			'30-3600',
			[m.sync(), m.registries_browse(), m.volumes_workspace_backup(), m.history()]
		)}
	</SettingsSection>
{/snippet}
{#snippet networkOperations()}
	<SettingsSection title={m.timeouts_network_operations()}>
		{@render timeout(
			'httpClientTimeout',
			'http-client-timeout',
			m.http_client_timeout(),
			m.http_client_timeout_description(),
			30,
			'5-300',
			[]
		)}
		{@render timeout(
			'registryTimeout',
			'registry-timeout',
			m.registry_timeout(),
			m.registry_timeout_description(),
			30,
			'5-300',
			[m.update_checks(), m.images_attestations_digest()]
		)}
		{@render timeout(
			'registryTagTimeout',
			'registry-tag-timeout',
			m.registry_tag_timeout(),
			m.registry_tag_timeout_description(),
			120,
			'5-3600',
			[m.common_tags(), m.update_checks()]
		)}
		{@render timeout(
			'proxyRequestTimeout',
			'proxy-request-timeout',
			m.proxy_request_timeout(),
			m.proxy_request_timeout_description(),
			60,
			'10-600',
			[m.remote_environments()]
		)}
	</SettingsSection>
{/snippet}
<SettingsPanels
	panels={[
		{ title: m.timeouts_docker_operations(), content: dockerOperations },
		{
			title: m.resource_operations(),
			content: resourceOperations,
			available: !!(
				formInputs.containerOperationTimeout ||
				formInputs.imageOperationTimeout ||
				formInputs.volumeOperationTimeout ||
				formInputs.networkOperationTimeout ||
				formInputs.swarmOperationTimeout
			)
		},
		{
			title: m.project_operations(),
			content: projectOperations,
			available: !!(formInputs.projectOperationTimeout || formInputs.projectTransferTimeout)
		},
		{ title: m.timeouts_git_operations(), content: gitOperations },
		{
			title: m.timeouts_network_operations(),
			content: networkOperations
		}
	]}
/>
