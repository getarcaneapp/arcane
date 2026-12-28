<script lang="ts">
	import type { Activity } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';

	import IfPermitted from '#lib/components/if-permitted.svelte';
	import JobRunHistory from '#lib/components/job-card/job-run-history.svelte';
	import { ClockIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let { activity }: { activity: Activity } = $props();
	let historyOpen = $state(false);

	const jobId = $derived(typeof activity.metadata?.['jobId'] === 'string' ? activity.metadata['jobId'] : undefined);
	const runId = $derived(typeof activity.metadata?.['runId'] === 'string' ? activity.metadata['runId'] : undefined);
	const environmentId = $derived.by(() => {
		const metadataEnvironmentId = activity.metadata?.['environmentId'];
		if (typeof metadataEnvironmentId === 'string') return metadataEnvironmentId;
		return activity.sourceEnvironmentId || activity.environmentId || '';
	});
</script>

{#if activity.type === 'job_run' && jobId && runId}
	<IfPermitted perm="jobs:read" envId={environmentId}>
		<ArcaneButton
			action="base"
			icon={ClockIcon}
			customLabel={m.jobs_run_history()}
			onclick={() => (historyOpen = true)}
		/>
		<ResponsiveDialog
			bind:open={historyOpen}
			title={m.jobs_run_history()}
			description={jobId}
			contentClass="sm:max-w-2xl"
		>
			{#if historyOpen}
				<div class="md:pb-6">
					<JobRunHistory {jobId} {environmentId} initialRunId={runId} onOpenActivity={() => (historyOpen = false)} />
				</div>
			{/if}
		</ResponsiveDialog>
	</IfPermitted>
{/if}
