<script lang="ts">
	import type { FailoverWorkload } from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { Badge } from '@getarcaneapp/ui/badge';
	import { Spinner } from '@getarcaneapp/ui/spinner';
	import { Switch } from '@getarcaneapp/ui/switch';
	import { createQuery } from '@tanstack/svelte-query';

	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { AlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { failoverWorkloadsQuery } from '#lib/query/environments.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { formatDateTime } from '#lib/utils/formatting.js';

	interface Props {
		environmentId: string;
		enabled: boolean;
		saved: boolean;
		disabled: boolean;
	}

	let { environmentId, enabled = $bindable(), saved, disabled }: Props = $props();

	const workloadsQuery = createQuery(() => failoverWorkloadsQuery(environmentId));
	const workloads = $derived(workloadsQuery.data ?? []);

	function description(workload: FailoverWorkload): string {
		const detail = workload.detail ?? '';
		if (workload.status === 'failed') return detail || m.common_action_failed();
		switch (workload.reason) {
			case 'stopped':
				return m.failover_reason_stopped();
			case 'gitops':
				return m.failover_reason_gitops();
			case 'unmanaged':
				return m.failover_reason_unmanaged();
			case 'localImage':
				return m.failover_reason_local_image({ name: detail });
			case 'network':
				return m.failover_reason_network({ name: detail });
			case 'settings':
				return m.failover_reason_settings({ names: detail });
			case 'bindMount':
				return m.failover_reason_bind_mount({ path: detail });
			case 'writableBindMount':
				return m.failover_reason_writable_bind_mount({ path: detail });
			case 'volume':
				if (workload.kind === 'container') return m.failover_reason_container_volume({ name: detail });
				return m.failover_reason_volume({ name: detail });
			case 'tooLarge':
				return m.failover_reason_too_large();
			case 'failed':
				return detail || m.common_action_failed();
		}
		if (workload.backupAt) return m.failover_restores_backup({ date: formatDateTime(workload.backupAt) });
		return workload.kind === 'project' ? m.project() : m.container();
	}
</script>

<div class="space-y-6">
	<SettingsSection>
		<SettingsRow for="failover" label={m.failover()} description={m.failover_description()} layout="switch">
			{#snippet children({ describedBy })}
				<Switch id="failover" bind:checked={enabled} {disabled} aria-describedby={describedBy} />
			{/snippet}
		</SettingsRow>
	</SettingsSection>

	{#if workloadsQuery.isError}
		<Alert.Root variant="destructive">
			<AlertIcon class="size-4" />
			<Alert.Title>{m.common_load_failed({ resource: m.failover_workloads() })}</Alert.Title>
			<Alert.Description>{extractApiErrorMessage(workloadsQuery.error)}</Alert.Description>
		</Alert.Root>
	{:else if saved || workloads.length > 0}
		<SettingsSection title={m.failover_workloads()}>
			{#if workloadsQuery.isPending}
				<div class="flex items-center justify-center py-8">
					<Spinner class="size-6" />
				</div>
			{:else}
				{#each workloads as workload (`${workload.kind}/${workload.name}`)}
					<div class="flex items-start justify-between gap-4 px-5 py-4">
						<div class="min-w-0">
							<div class="truncate text-sm font-medium">{workload.name}</div>
							<div class="mt-1 text-xs break-words text-muted-foreground">{description(workload)}</div>
						</div>
						{#if workload.status === 'protected'}
							<Badge variant="green">{m.failover_protected()}</Badge>
						{:else if workload.status === 'unprotected'}
							<Badge variant="amber">{m.failover_not_protected()}</Badge>
						{:else if workload.status === 'failed'}
							<Badge variant="red">{m.common_failed()}</Badge>
						{:else if workload.status === 'moving'}
							<Badge variant="blue">
								{m.failover_moving({ agent: workload.targetEnvironmentName ?? m.failover_another_agent() })}
							</Badge>
						{:else}
							<Badge variant="blue">
								{m.failover_moved({ agent: workload.targetEnvironmentName ?? m.failover_another_agent() })}
							</Badge>
						{/if}
					</div>
				{:else}
					<p class="px-5 py-6 text-center text-sm text-muted-foreground">{m.failover_empty()}</p>
				{/each}
			{/if}
		</SettingsSection>
	{/if}
</div>
