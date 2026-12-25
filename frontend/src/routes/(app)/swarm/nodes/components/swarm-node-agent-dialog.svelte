<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';

	import AgentCommandBlock from '#lib/components/agent-command-block.svelte';
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { KeyValueCard } from '#lib/components/resource-detail/index.js';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { CopyButton } from '#lib/components/ui/copy-button/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { AlertIcon, AgentConnectionIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { GLOBAL_SCOPE } from '#lib/types/role.js';
	import type { SwarmNodeAgentDeployment, SwarmNode } from '#lib/types/swarm.js';
	import { hasAnyPermission, hasPermission } from '#lib/utils/auth.js';

	import { getSwarmNodeAgentLabel, getSwarmNodeAgentVariant } from '../agent-status';

	type SwarmNodeAgentDialogProps = {
		open: boolean;
		node: SwarmNode | null;
		deployment: SwarmNodeAgentDeployment | null;
		errorMessage?: string;
		isLoading?: boolean;
		onRefresh?: () => void | Promise<void>;
		onGenerateEnrollmentToken?: () => void | Promise<void>;
		onProvision?: () => void | Promise<void>;
		onAttach?: (environmentId: string) => void | Promise<void>;
		onDetach?: () => void | Promise<void>;
		onRemoveDeployment?: () => void | Promise<void>;
	};

	let {
		open = $bindable(false),
		node = null,
		deployment = null,
		errorMessage = '',
		isLoading = false,
		onRefresh,
		onGenerateEnrollmentToken,
		onProvision,
		onAttach,
		onDetach,
		onRemoveDeployment
	}: SwarmNodeAgentDialogProps = $props();

	const agentStatus = $derived(node?.agent ?? deployment?.agent ?? { state: 'none' as const });
	const agentStatusLabel = $derived(getSwarmNodeAgentLabel(agentStatus.state));
	const isReady = $derived(!!deployment && !isLoading);
	const isVisibleEnvironment = $derived(agentStatus.bindingKind === 'environment' && !!agentStatus.environmentId);
	const isDedicated = $derived(agentStatus.bindingKind === 'dedicated');
	const canPair = $derived(hasPermission('environments:pair', GLOBAL_SCOPE));
	const canCreateEnvironment = $derived(canPair && !agentStatus.bindingKind && !agentStatus.candidates?.length);
	const canShowDeployment = $derived(canPair && (isVisibleEnvironment || isDedicated));
	const bindingLabel = $derived.by(() => {
		switch (agentStatus.bindingKind) {
			case 'local':
				return m.swarm_node_agent_binding_local();
			case 'environment':
				return m.swarm_node_agent_binding_environment();
			case 'dedicated':
				return m.swarm_node_agent_binding_dedicated();
			default:
				return m.swarm_node_agent_binding_none();
		}
	});

	async function navigateToResource(navigate: () => Promise<void>, permissions: string[]) {
		const environmentId = agentStatus.environmentId;
		if (!environmentId || !hasAnyPermission(permissions, environmentId)) return;
		await navigate();
		open = false;
	}
</script>

<ResponsiveDialog.Root
	bind:open
	variant="sheet"
	title={node ? m.swarm_node_agent_dialog_title({ name: node.hostname }) : m.swarm_node_agent_deploy()}
	description={m.swarm_node_agent_dialog_description()}
	contentClass="sm:max-w-3xl"
>
	<div class="space-y-5 px-6 py-6">
		<Alert.Root variant="primary-subtle">
			<AgentConnectionIcon class="size-4" />
			<Alert.Title>{m.swarm_node_agent_dialog_blurb_title()}</Alert.Title>
			<Alert.Description>{m.swarm_node_agent_dialog_blurb_description()}</Alert.Description>
		</Alert.Root>

		<div class="grid gap-x-6 sm:grid-cols-3">
			<KeyValueCard label={m.swarm_node_agent_binding_kind()} valueFormat="text">{bindingLabel}</KeyValueCard>
			<KeyValueCard label={m.common_status()} valueFormat="custom">
				<Badge variant={getSwarmNodeAgentVariant(agentStatus.state)} minWidth="20">{agentStatusLabel}</Badge>
			</KeyValueCard>
			<KeyValueCard label={m.swarm_node_agent_environment_id()}>
				{agentStatus.environmentName ?? deployment?.environmentId ?? agentStatus.environmentId ?? m.common_na()}
			</KeyValueCard>
		</div>

		{#if agentStatus.candidates?.length}
			<div class="space-y-3 rounded-lg border p-4">
				<div>
					<div class="font-medium">{m.swarm_node_agent_candidates_title()}</div>
					<div class="text-sm text-muted-foreground">{m.swarm_node_agent_candidates_description()}</div>
				</div>
				<div class="space-y-2">
					{#each agentStatus.candidates as candidate (candidate.environmentId)}
						<div class="flex items-center justify-between gap-3 rounded-md border bg-muted/30 px-3 py-2">
							<div>
								<div class="text-sm font-medium">{candidate.environmentName}</div>
								<div class="text-xs text-muted-foreground">{candidate.environmentType}</div>
							</div>
							<ArcaneButton
								action="save"
								customLabel={m.swarm_node_agent_attach_action()}
								onclick={() => onAttach?.(candidate.environmentId)}
								disabled={isLoading}
							/>
						</div>
					{/each}
				</div>
			</div>
		{/if}

		{#if isVisibleEnvironment && agentStatus.environmentId}
			<div class="space-y-3 rounded-lg border p-4">
				<div>
					<div class="font-medium">{m.swarm_node_agent_resources_title()}</div>
					<div class="text-sm text-muted-foreground">{m.swarm_node_agent_resources_description()}</div>
				</div>
				<div class="flex flex-wrap gap-2">
					{#if hasAnyPermission(['containers:list', 'containers:read'], agentStatus.environmentId)}
						<ArcaneButton
							action="base"
							tone="outline"
							customLabel={m.containers()}
							onclick={() =>
								navigateToResource(() => goto(resolve('/(app)/containers')), ['containers:list', 'containers:read'])
							}
						/>
					{/if}
					{#if hasAnyPermission(['images:list', 'images:read'], agentStatus.environmentId)}
						<ArcaneButton
							action="base"
							tone="outline"
							customLabel={m.images()}
							onclick={() => navigateToResource(() => goto(resolve('/(app)/images')), ['images:list', 'images:read'])}
						/>
					{/if}
					{#if hasAnyPermission(['volumes:list', 'volumes:read'], agentStatus.environmentId)}
						<ArcaneButton
							action="base"
							tone="outline"
							customLabel={m.resource_volumes_cap()}
							onclick={() =>
								navigateToResource(() => goto(resolve('/(app)/volumes')), ['volumes:list', 'volumes:read'])
							}
						/>
					{/if}
					{#if hasAnyPermission(['networks:list', 'networks:read'], agentStatus.environmentId)}
						<ArcaneButton
							action="base"
							tone="outline"
							customLabel={m.resource_networks_cap()}
							onclick={() =>
								navigateToResource(() => goto(resolve('/(app)/networks')), ['networks:list', 'networks:read'])
							}
						/>
					{/if}
				</div>
			</div>
		{/if}

		{#if errorMessage}
			<Alert.Root variant="destructive">
				<AlertIcon class="size-4" />
				<Alert.Title>{m.common_action_failed()}</Alert.Title>
				<Alert.Description>{errorMessage}</Alert.Description>
			</Alert.Root>
		{/if}

		{#if isLoading && !deployment}
			<div class="flex items-center justify-center py-10">
				<Spinner class="size-6" />
			</div>
		{:else if isReady && deployment}
			<div class="space-y-3">
				<p class="text-sm font-medium">{m.enrollment_token()}</p>
				<div class="flex items-center gap-2">
					<code class="flex-1 rounded-md bg-muted px-3 py-2 font-mono text-sm break-all">
						{deployment.enrollmentToken}
					</code>
					<CopyButton text={deployment.enrollmentToken} size="icon" class="size-8 shrink-0" />
				</div>
				<p class="text-sm text-muted-foreground">{m.enrollment_token_single_use_description()}</p>
				<AgentCommandBlock
					dockerRunLabel={m.docker_run_command()}
					dockerRun={deployment.dockerRun}
					dockerComposeLabel={m.common_docker_compose()}
					dockerCompose={deployment.dockerCompose}
					preClass="pr-12"
				/>
			</div>
		{:else if canCreateEnvironment}
			<div class="rounded-lg border border-dashed p-4">
				<div class="font-medium">{m.swarm_node_agent_create_environment_title()}</div>
				<div class="mt-1 text-sm text-muted-foreground">{m.swarm_node_agent_create_environment_description()}</div>
				<ArcaneButton
					class="mt-3"
					action="create"
					customLabel={m.swarm_node_agent_create_environment_action()}
					onclick={onProvision}
					disabled={isLoading}
				/>
			</div>
		{:else if canShowDeployment}
			<div class="rounded-lg border border-dashed p-4">
				<div class="font-medium">
					{isDedicated ? m.swarm_node_agent_legacy_deployment_title() : m.swarm_node_agent_deployment_title()}
				</div>
				<div class="mt-1 text-sm text-muted-foreground">
					{isDedicated
						? m.swarm_node_agent_legacy_deployment_description()
						: m.swarm_node_agent_deployment_description()}
				</div>
				<ArcaneButton
					class="mt-3"
					action="base"
					customLabel={m.generate_enrollment_token()}
					onclick={onGenerateEnrollmentToken}
					disabled={isLoading}
				/>
			</div>
		{/if}
	</div>

	{#snippet footer()}
		<div class="flex w-full flex-col gap-2 sm:flex-row sm:justify-end">
			{#if deployment}
				<ArcaneButton
					action="base"
					tone="outline"
					customLabel={m.generate_enrollment_token()}
					onclick={onGenerateEnrollmentToken}
					loading={isLoading}
					disabled={!node || isLoading}
				/>
				<ArcaneButton
					action="base"
					customLabel={m.swarm_node_agent_refresh_status()}
					onclick={onRefresh}
					loading={isLoading}
					disabled={!node || isLoading}
				/>
			{/if}
			{#if isVisibleEnvironment}
				<ArcaneButton
					action="remove"
					customLabel={m.swarm_node_agent_detach_action()}
					onclick={onDetach}
					disabled={isLoading}
				/>
			{/if}
			{#if isDedicated}
				<ArcaneButton
					action="remove"
					customLabel={m.swarm_node_agent_remove_deployment_action()}
					onclick={onRemoveDeployment}
					disabled={isLoading}
				/>
			{/if}
			<ArcaneButton action="base" customLabel={m.common_done()} onclick={() => (open = false)} />
		</div>
	{/snippet}
</ResponsiveDialog.Root>
