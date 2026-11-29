<script lang="ts">
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { m } from '#lib/paraglide/messages.js';

	import type { LockableFormTabProps } from './tab-props';

	let { formInputs = $bindable(), lock, mixed }: LockableFormTabProps = $props();

	// Agents older than these settings omit them, so their rows and sections are skipped.
	const resourceKeys = [
		'containerOperationTimeout',
		'imageOperationTimeout',
		'volumeOperationTimeout',
		'networkOperationTimeout',
		'swarmOperationTimeout'
	] as const;
	const projectKeys = ['projectOperationTimeout', 'projectTransferTimeout'] as const;
</script>

{#snippet covers(operations: string[])}
	<ul class="mt-2 flex flex-wrap gap-1" aria-label={m.covers()}>
		{#each operations as operation (operation)}
			<li><Badge variant="gray" size="xs">{operation}</Badge></li>
		{/each}
	</ul>
{/snippet}

<div class="space-y-8">
	<SettingsSection title={m.timeouts_docker_operations()}>
		<SettingsRow
			for="docker-api-timeout"
			label={m.docker_api_timeout()}
			description={m.docker_api_timeout_description()}
			helpText={m.timeouts_seconds_help({ range: '1-3600' })}
			error={formInputs.dockerApiTimeout.error}
			lock={lock('dockerApiTimeout')}
			mixed={mixed('dockerApiTimeout')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="docker-api-timeout"
					type="number"
					placeholder={mixed('dockerApiTimeout') ? m.mixed() : '30'}
					bind:value={formInputs.dockerApiTimeout.value}
					aria-invalid={!!formInputs.dockerApiTimeout.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
			{#snippet labelExtra()}
				{@render covers([
					m.system_info(),
					m.prune(),
					m.upgrade(),
					m.updater(),
					m.volumes_nav_backups(),
					m.vulnerability_scans(),
					m.update_checks()
				])}
			{/snippet}
		</SettingsRow>
		<SettingsRow
			for="docker-image-pull-timeout"
			label={m.docker_image_pull_timeout()}
			description={m.docker_image_pull_timeout_description()}
			helpText={m.timeouts_seconds_help({ range: '30-7200' })}
			error={formInputs.dockerImagePullTimeout.error}
			lock={lock('dockerImagePullTimeout')}
			mixed={mixed('dockerImagePullTimeout')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="docker-image-pull-timeout"
					type="number"
					placeholder={mixed('dockerImagePullTimeout') ? m.mixed() : '600'}
					bind:value={formInputs.dockerImagePullTimeout.value}
					aria-invalid={!!formInputs.dockerImagePullTimeout.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
			{#snippet labelExtra()}
				{@render covers([m.pull(), m.upgrade(), m.updater(), m.vulnerability_scans()])}
			{/snippet}
		</SettingsRow>
		<SettingsRow
			for="deploy-wait-timeout"
			label={m.deploy_wait_timeout()}
			description={m.deploy_wait_timeout_description()}
			helpText={m.timeouts_seconds_help({ range: '30-14400' })}
			error={formInputs.deployWaitTimeout.error}
			lock={lock('deployWaitTimeout')}
			mixed={mixed('deployWaitTimeout')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="deploy-wait-timeout"
					type="number"
					placeholder={mixed('deployWaitTimeout') ? m.mixed() : '600'}
					bind:value={formInputs.deployWaitTimeout.value}
					aria-invalid={!!formInputs.deployWaitTimeout.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
			{#snippet labelExtra()}
				{@render covers([m.deploy(), m.common_update()])}
			{/snippet}
		</SettingsRow>
		<SettingsRow
			for="job-run-timeout"
			label={m.job_run_timeout()}
			description={m.job_run_timeout_description()}
			helpText={m.timeouts_seconds_help({ range: '30-14400' })}
			error={formInputs.jobRunTimeout.error}
			lock={lock('jobRunTimeout')}
			mixed={mixed('jobRunTimeout')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="job-run-timeout"
					type="number"
					placeholder={mixed('jobRunTimeout') ? m.mixed() : '1800'}
					bind:value={formInputs.jobRunTimeout.value}
					aria-invalid={!!formInputs.jobRunTimeout.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
			{#snippet labelExtra()}
				{@render covers([m.jobs()])}
			{/snippet}
		</SettingsRow>
		<SettingsRow
			for="trivy-scan-timeout"
			label={m.trivy_scan_timeout()}
			description={m.trivy_scan_timeout_description()}
			helpText={m.timeouts_seconds_help({ range: '60-14400' })}
			error={formInputs.trivyScanTimeout.error}
			lock={lock('trivyScanTimeout')}
			mixed={mixed('trivyScanTimeout')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="trivy-scan-timeout"
					type="number"
					placeholder={mixed('trivyScanTimeout') ? m.mixed() : '900'}
					bind:value={formInputs.trivyScanTimeout.value}
					aria-invalid={!!formInputs.trivyScanTimeout.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
			{#snippet labelExtra()}
				{@render covers([m.vulnerability_scans()])}
			{/snippet}
		</SettingsRow>
	</SettingsSection>
	{#if resourceKeys.some((key) => formInputs[key])}
		<SettingsSection title={m.resource_operations()}>
			{#if formInputs.containerOperationTimeout}
				<SettingsRow
					for="container-operation-timeout"
					label={m.container_operation_timeout()}
					description={m.container_operation_timeout_description()}
					helpText={m.timeouts_seconds_help({ range: '1-3600' })}
					error={formInputs.containerOperationTimeout.error}
					lock={lock('containerOperationTimeout')}
					mixed={mixed('containerOperationTimeout')}
				>
					{#snippet children({ describedBy, errorId })}
						<Input
							id="container-operation-timeout"
							type="number"
							placeholder={mixed('containerOperationTimeout') ? m.mixed() : '30'}
							bind:value={formInputs.containerOperationTimeout.value}
							aria-invalid={!!formInputs.containerOperationTimeout.error}
							aria-describedby={describedBy}
							aria-errormessage={errorId}
						/>
					{/snippet}
					{#snippet labelExtra()}
						{@render covers([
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
						])}
					{/snippet}
				</SettingsRow>
			{/if}
			{#if formInputs.imageOperationTimeout}
				<SettingsRow
					for="image-operation-timeout"
					label={m.image_operation_timeout()}
					description={m.image_operation_timeout_description()}
					helpText={m.timeouts_seconds_help({ range: '1-3600' })}
					error={formInputs.imageOperationTimeout.error}
					lock={lock('imageOperationTimeout')}
					mixed={mixed('imageOperationTimeout')}
				>
					{#snippet children({ describedBy, errorId })}
						<Input
							id="image-operation-timeout"
							type="number"
							placeholder={mixed('imageOperationTimeout') ? m.mixed() : '30'}
							bind:value={formInputs.imageOperationTimeout.value}
							aria-invalid={!!formInputs.imageOperationTimeout.error}
							aria-describedby={describedBy}
							aria-errormessage={errorId}
						/>
					{/snippet}
					{#snippet labelExtra()}
						{@render covers([
							m.common_inspect(),
							m.history(),
							m.tag(),
							m.common_remove(),
							m.search(),
							m.images_attestations_title(),
							m.images_patch()
						])}
					{/snippet}
				</SettingsRow>
			{/if}
			{#if formInputs.volumeOperationTimeout}
				<SettingsRow
					for="volume-operation-timeout"
					label={m.volume_operation_timeout()}
					description={m.volume_operation_timeout_description()}
					helpText={m.timeouts_seconds_help({ range: '1-3600' })}
					error={formInputs.volumeOperationTimeout.error}
					lock={lock('volumeOperationTimeout')}
					mixed={mixed('volumeOperationTimeout')}
				>
					{#snippet children({ describedBy, errorId })}
						<Input
							id="volume-operation-timeout"
							type="number"
							placeholder={mixed('volumeOperationTimeout') ? m.mixed() : '30'}
							bind:value={formInputs.volumeOperationTimeout.value}
							aria-invalid={!!formInputs.volumeOperationTimeout.error}
							aria-describedby={describedBy}
							aria-errormessage={errorId}
						/>
					{/snippet}
					{#snippet labelExtra()}
						{@render covers([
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
						])}
					{/snippet}
				</SettingsRow>
			{/if}
			{#if formInputs.networkOperationTimeout}
				<SettingsRow
					for="network-operation-timeout"
					label={m.network_operation_timeout()}
					description={m.network_operation_timeout_description()}
					helpText={m.timeouts_seconds_help({ range: '1-3600' })}
					error={formInputs.networkOperationTimeout.error}
					lock={lock('networkOperationTimeout')}
					mixed={mixed('networkOperationTimeout')}
				>
					{#snippet children({ describedBy, errorId })}
						<Input
							id="network-operation-timeout"
							type="number"
							placeholder={mixed('networkOperationTimeout') ? m.mixed() : '30'}
							bind:value={formInputs.networkOperationTimeout.value}
							aria-invalid={!!formInputs.networkOperationTimeout.error}
							aria-describedby={describedBy}
							aria-errormessage={errorId}
						/>
					{/snippet}
					{#snippet labelExtra()}
						{@render covers([
							m.common_create(),
							m.common_remove(),
							m.common_inspect(),
							m.list(),
							m.common_connect(),
							m.common_disconnect(),
							m.prune(),
							m.networks_topology_button()
						])}
					{/snippet}
				</SettingsRow>
			{/if}
			{#if formInputs.swarmOperationTimeout}
				<SettingsRow
					for="swarm-operation-timeout"
					label={m.swarm_operation_timeout()}
					description={m.swarm_operation_timeout_description()}
					helpText={m.timeouts_seconds_help({ range: '1-3600' })}
					error={formInputs.swarmOperationTimeout.error}
					lock={lock('swarmOperationTimeout')}
					mixed={mixed('swarmOperationTimeout')}
				>
					{#snippet children({ describedBy, errorId })}
						<Input
							id="swarm-operation-timeout"
							type="number"
							placeholder={mixed('swarmOperationTimeout') ? m.mixed() : '30'}
							bind:value={formInputs.swarmOperationTimeout.value}
							aria-invalid={!!formInputs.swarmOperationTimeout.error}
							aria-describedby={describedBy}
							aria-errormessage={errorId}
						/>
					{/snippet}
					{#snippet labelExtra()}
						{@render covers([
							m.services(),
							m.nodes(),
							m.swarm_stacks_title(),
							m.swarm_configs_title(),
							m.swarm_secrets_title(),
							m.tasks(),
							m.cluster(),
							m.swarm_cluster_join_tokens_title()
						])}
					{/snippet}
				</SettingsRow>
			{/if}
		</SettingsSection>
	{/if}
	{#if projectKeys.some((key) => formInputs[key])}
		<SettingsSection title={m.project_operations()}>
			{#if formInputs.projectOperationTimeout}
				<SettingsRow
					for="project-operation-timeout"
					label={m.project_operation_timeout()}
					description={m.project_operation_timeout_description()}
					helpText={m.timeouts_seconds_help({ range: '1-3600' })}
					error={formInputs.projectOperationTimeout.error}
					lock={lock('projectOperationTimeout')}
					mixed={mixed('projectOperationTimeout')}
				>
					{#snippet children({ describedBy, errorId })}
						<Input
							id="project-operation-timeout"
							type="number"
							placeholder={mixed('projectOperationTimeout') ? m.mixed() : '30'}
							bind:value={formInputs.projectOperationTimeout.value}
							aria-invalid={!!formInputs.projectOperationTimeout.error}
							aria-describedby={describedBy}
							aria-errormessage={errorId}
						/>
					{/snippet}
					{#snippet labelExtra()}
						{@render covers([m.common_restart(), m.lifecycle_scripts(), m.volumes_workspace_backup()])}
					{/snippet}
				</SettingsRow>
			{/if}
			{#if formInputs.projectTransferTimeout}
				<SettingsRow
					for="project-transfer-timeout"
					label={m.project_transfer_timeout()}
					description={m.project_transfer_timeout_description()}
					helpText={m.timeouts_seconds_help({ range: '60-14400' })}
					error={formInputs.projectTransferTimeout.error}
					lock={lock('projectTransferTimeout')}
					mixed={mixed('projectTransferTimeout')}
				>
					{#snippet children({ describedBy, errorId })}
						<Input
							id="project-transfer-timeout"
							type="number"
							placeholder={mixed('projectTransferTimeout') ? m.mixed() : '1800'}
							bind:value={formInputs.projectTransferTimeout.value}
							aria-invalid={!!formInputs.projectTransferTimeout.error}
							aria-describedby={describedBy}
							aria-errormessage={errorId}
						/>
					{/snippet}
					{#snippet labelExtra()}
						{@render covers([m.transfer()])}
					{/snippet}
				</SettingsRow>
			{/if}
		</SettingsSection>
	{/if}
	<SettingsSection title={m.timeouts_git_operations()}>
		<SettingsRow
			for="git-operation-timeout"
			label={m.git_operation_timeout()}
			description={m.git_operation_timeout_description()}
			helpText={m.timeouts_seconds_help({ range: '30-3600' })}
			error={formInputs.gitOperationTimeout.error}
			lock={lock('gitOperationTimeout')}
			mixed={mixed('gitOperationTimeout')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="git-operation-timeout"
					type="number"
					placeholder={mixed('gitOperationTimeout') ? m.mixed() : '300'}
					bind:value={formInputs.gitOperationTimeout.value}
					aria-invalid={!!formInputs.gitOperationTimeout.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
			{#snippet labelExtra()}
				{@render covers([m.test_connection(), m.branches(), m.registries_browse()])}
			{/snippet}
		</SettingsRow>
		{#if formInputs.gitSyncTimeout}
			<SettingsRow
				for="git-sync-timeout"
				label={m.git_sync_timeout()}
				description={m.git_sync_timeout_description()}
				helpText={m.timeouts_seconds_help({ range: '30-3600' })}
				error={formInputs.gitSyncTimeout.error}
				lock={lock('gitSyncTimeout')}
				mixed={mixed('gitSyncTimeout')}
			>
				{#snippet children({ describedBy, errorId })}
					<Input
						id="git-sync-timeout"
						type="number"
						placeholder={mixed('gitSyncTimeout') ? m.mixed() : '300'}
						bind:value={formInputs.gitSyncTimeout.value}
						aria-invalid={!!formInputs.gitSyncTimeout.error}
						aria-describedby={describedBy}
						aria-errormessage={errorId}
					/>
				{/snippet}
				{#snippet labelExtra()}
					{@render covers([m.sync(), m.registries_browse(), m.volumes_workspace_backup(), m.history()])}
				{/snippet}
			</SettingsRow>
		{/if}
	</SettingsSection>
	<SettingsSection title={m.timeouts_network_operations()}>
		<SettingsRow
			for="http-client-timeout"
			label={m.http_client_timeout()}
			description={m.http_client_timeout_description()}
			helpText={m.timeouts_seconds_help({ range: '5-300' })}
			error={formInputs.httpClientTimeout.error}
			lock={lock('httpClientTimeout')}
			mixed={mixed('httpClientTimeout')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="http-client-timeout"
					type="number"
					placeholder={mixed('httpClientTimeout') ? m.mixed() : '30'}
					bind:value={formInputs.httpClientTimeout.value}
					aria-invalid={!!formInputs.httpClientTimeout.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow
			for="registry-timeout"
			label={m.registry_timeout()}
			description={m.registry_timeout_description()}
			helpText={m.timeouts_seconds_help({ range: '5-300' })}
			error={formInputs.registryTimeout.error}
			lock={lock('registryTimeout')}
			mixed={mixed('registryTimeout')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="registry-timeout"
					type="number"
					placeholder={mixed('registryTimeout') ? m.mixed() : '30'}
					bind:value={formInputs.registryTimeout.value}
					aria-invalid={!!formInputs.registryTimeout.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
			{#snippet labelExtra()}
				{@render covers([m.update_checks(), m.images_attestations_digest()])}
			{/snippet}
		</SettingsRow>
		<SettingsRow
			for="registry-tag-timeout"
			label={m.registry_tag_timeout()}
			description={m.registry_tag_timeout_description()}
			helpText={m.timeouts_seconds_help({ range: '5-3600' })}
			error={formInputs.registryTagTimeout.error}
			lock={lock('registryTagTimeout')}
			mixed={mixed('registryTagTimeout')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="registry-tag-timeout"
					type="number"
					placeholder={mixed('registryTagTimeout') ? m.mixed() : '120'}
					bind:value={formInputs.registryTagTimeout.value}
					aria-invalid={!!formInputs.registryTagTimeout.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
			{#snippet labelExtra()}
				{@render covers([m.common_tags(), m.update_checks()])}
			{/snippet}
		</SettingsRow>
		<SettingsRow
			for="proxy-request-timeout"
			label={m.proxy_request_timeout()}
			description={m.proxy_request_timeout_description()}
			helpText={m.timeouts_seconds_help({ range: '10-600' })}
			error={formInputs.proxyRequestTimeout.error}
			lock={lock('proxyRequestTimeout')}
			mixed={mixed('proxyRequestTimeout')}
		>
			{#snippet children({ describedBy, errorId })}
				<Input
					id="proxy-request-timeout"
					type="number"
					placeholder={mixed('proxyRequestTimeout') ? m.mixed() : '60'}
					bind:value={formInputs.proxyRequestTimeout.value}
					aria-invalid={!!formInputs.proxyRequestTimeout.error}
					aria-describedby={describedBy}
					aria-errormessage={errorId}
				/>
			{/snippet}
			{#snippet labelExtra()}
				{@render covers([m.remote_environments()])}
			{/snippet}
		</SettingsRow>
	</SettingsSection>
</div>
