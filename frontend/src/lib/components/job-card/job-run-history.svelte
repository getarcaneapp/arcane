<script lang="ts">
	import { createQuery, createMutation } from '@tanstack/svelte-query';
	import { onMount } from 'svelte';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { jobRunQuery, jobRunsQuery } from '#lib/query/jobs.js';
	import { jobScheduleService } from '#lib/services/job-schedule-service.js';
	import { activityStore } from '#lib/stores/activity.store.svelte.js';
	import { cn } from '#lib/utils.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { formatDateTimeShort } from '#lib/utils/formatting.js';

	import { jobStatusLabel, jobStatusTone, jobStepLabel } from './job-status';

	let {
		jobId,
		environmentId,
		initialRunId,
		onUpdate,
		onOpenActivity
	}: {
		jobId: string;
		environmentId: string;
		initialRunId?: string;
		onUpdate?: () => void;
		onOpenActivity?: () => void;
	} = $props();

	function openActivity(activityId: string, activityEnvironmentId: string) {
		onOpenActivity?.();
		activityStore.openCenter(activityId, undefined, activityEnvironmentId);
	}
	let page = $state(1);
	let selected = $derived<string | undefined>(initialRunId);
	const runs = createQuery(() => jobRunsQuery(environmentId, jobId, page));
	const activeRunId = $derived(selected ?? runs.data?.runs[0]?.id);
	const detail = createQuery(() => ({
		...jobRunQuery(environmentId, jobId, activeRunId),
		enabled: !!activeRunId && hasPermission('jobs:read', environmentId)
	}));
	onMount(() => {
		let seen: string | undefined;
		return activityStore.subscribeActivities((activities) => {
			const next = activities
				.filter(
					(activity) =>
						activity.resourceType === 'job' &&
						activity.resourceId === jobId &&
						(activity.environmentId === environmentId || activity.sourceEnvironmentId === environmentId)
				)
				.map((activity) => `${activity.id}:${activity.status}:${activity.updatedAt}`)
				.join('|');
			if (seen !== undefined && next !== seen) {
				void runs.refetch();
				void detail.refetch();
			}
			seen = next;
		});
	});
	const action = createMutation(() => ({
		mutationFn: ({ runId, action }: { runId: string; action: 'retry' | 'cancel' }) =>
			jobScheduleService.updateRun(jobId, runId, action, environmentId),
		onSuccess: () => {
			void runs.refetch();
			void detail.refetch();
			void activityStore.refresh();
			onUpdate?.();
		}
	}));
	const selectedRun = $derived(activeRunId ? detail.data : undefined);
	const targets = $derived(selectedRun?.outcome.targets?.filter((target) => target.resourceType !== 'workflow') ?? []);
	const hasPrev = $derived(page > 1);
	const hasNext = $derived(!!runs.data && page * runs.data.limit < runs.data.total);
	const metadata = $derived(
		[
			{
				id: 'remote',
				visible: selectedRun?.status === 'waiting' && selectedRun.remoteOutcome,
				label: m.jobs_remote_status(),
				value: jobStatusLabel(selectedRun?.remoteOutcome?.status ?? '')
			},
			{
				id: 'message',
				visible: selectedRun?.outcome.message,
				label: '',
				value: selectedRun?.outcome.message,
				class: 'break-words whitespace-pre-wrap'
			},
			{
				id: 'confirmed',
				visible: selectedRun?.lastConfirmedAt,
				label: m.jobs_last_confirmed(),
				value: formatDateTimeShort(selectedRun?.lastConfirmedAt)
			},
			{
				id: 'retry',
				visible: selectedRun?.nextAttempt,
				label: m.jobs_next_retry(),
				value: formatDateTimeShort(selectedRun?.nextAttempt)
			}
		].filter((item) => item.visible)
	);
	const availableActions = $derived(
		[
			{
				id: 'retry' as const,
				visible:
					hasPermission('jobs:retry', environmentId) &&
					['failed', 'partial', 'needs_attention'].includes(selectedRun?.status ?? ''),
				action: 'refresh' as const,
				tone: 'outline-primary' as const,
				label: m.jobs_retry_run()
			},
			{
				id: 'cancel' as const,
				visible:
					hasPermission('jobs:cancel', environmentId) &&
					selectedRun?.status === 'queued' &&
					selectedRun.attemptCount === 0 &&
					!selectedRun.remoteDeliveryAttempted,
				action: 'cancel' as const,
				tone: 'outline' as const,
				label: m.jobs_cancel_run()
			}
		].filter((item) => item.visible)
	);

	function changePage(delta: number) {
		page += delta;
		selected = undefined;
	}
</script>

{#snippet outcomeMessage(message: string | undefined)}
	{#if message}
		<p class="break-words whitespace-pre-wrap text-muted-foreground">
			{message}
		</p>
	{/if}
{/snippet}

{#snippet outcomeActivity(
	activityId: string | undefined,
	label = m.jobs_activity_output(),
	activityEnvironmentId = environmentId
)}
	{#if activityId}
		<Button variant="link" size="inline" onclick={() => openActivity(activityId, activityEnvironmentId)}>
			{label}
		</Button>
	{/if}
{/snippet}

<div class="@container">
	<div class="grid gap-4 @3xl:grid-cols-aside-90">
		<div class="flex min-w-0 flex-col gap-4">
			{#if runs.error}
				<p class="text-sm text-destructive">
					{extractApiErrorMessage(runs.error)}
				</p>
			{/if}
			<div class="divide-y divide-border/50 overflow-hidden rounded-lg border border-border/60">
				{#each runs.data?.runs ?? [] as run (run.id)}
					<button
						type="button"
						class={cn(
							'flex w-full items-center justify-between gap-3 px-3 py-2 text-left text-sm transition-colors hover:bg-muted/40',
							activeRunId === run.id && 'bg-muted/50'
						)}
						aria-pressed={activeRunId === run.id}
						onclick={() => (selected = run.id)}
					>
						<span class="flex min-w-0 flex-col">
							<span class="truncate tabular-nums">{formatDateTimeShort(run.createdAt)}</span>
							<span class="truncate text-xs text-muted-foreground">{m.volume_backup_trigger()}: {run.trigger}</span>
						</span>
						<Badge variant={jobStatusTone(run.status)} size="sm">{jobStatusLabel(run.status)}</Badge>
					</button>
				{:else}
					<p class="px-3 py-6 text-center text-sm text-muted-foreground">
						{#if runs.isPending}<Spinner class="mx-auto size-4" />{:else}{m.jobs_run_empty()}{/if}
					</p>
				{/each}
			</div>
			{#if hasPrev || hasNext}
				<div class="flex justify-between gap-2">
					<ArcaneButton
						action="base"
						customLabel={m.jobs_run_previous()}
						disabled={!hasPrev || runs.isFetching}
						onclick={() => changePage(-1)}
					/>
					<ArcaneButton
						action="base"
						customLabel={m.jobs_run_next()}
						disabled={!hasNext || runs.isFetching}
						onclick={() => changePage(1)}
					/>
				</div>
			{/if}
		</div>
		<div class="order-first flex min-w-0 flex-col gap-4 @3xl:sticky @3xl:top-4 @3xl:order-none @3xl:self-start">
			{#if detail.error}
				<p class="text-sm text-destructive">
					{extractApiErrorMessage(detail.error)}
				</p>
			{/if}
			{#if selectedRun}
				{const run = $derived(selectedRun)}
				<div class="space-y-3 rounded-lg border border-border/60 p-4 text-sm">
					<div class="flex flex-wrap items-center gap-2">
						<Badge variant={jobStatusTone(run.status)}>{jobStatusLabel(run.status)}</Badge>
						<span class="font-mono text-xs break-all text-muted-foreground">{run.id}</span>
					</div>
					{#each metadata as item (item.id)}
						<p class={item.class}>{item.label ? `${item.label}: ` : ''}{item.value}</p>
					{/each}
					<div class="flex flex-wrap gap-4">
						{@render outcomeActivity(
							run.activityId,
							m.jobs_activity_summary(),
							run.activityEnvironmentId ?? environmentId
						)}
						{@render outcomeActivity(run.outcome.activityId)}
					</div>
					<h4 class="font-medium">{m.jobs_run_attempts()}: {run.attemptCount}</h4>
					{#each run.attempts ?? [] as attempt (attempt.number)}
						<div class="space-y-1 rounded-lg border border-border/60 p-2">
							<p>
								{attempt.number} · {formatDateTimeShort(attempt.startedAt)} · {jobStatusLabel(attempt.outcome.status)}
							</p>
							{@render outcomeMessage(attempt.outcome.message)}
						</div>
					{/each}
					{#if run.outcome.steps?.length}
						<h4 class="font-medium">{m.jobs_run_steps()}</h4>
						<ol class="divide-y divide-border/50 rounded-lg border border-border/60">
							{#each run.outcome.steps as step (step.name)}
								<li class="space-y-1 px-2 py-1.5">
									<div class="flex flex-wrap items-center justify-between gap-2">
										<span>{jobStepLabel(step.name)}</span>
										<span class="flex items-center gap-2 text-xs text-muted-foreground tabular-nums">
											{#if step.total}
												{m.jobs_step_progress({
													completed: step.completed ?? 0,
													total: step.total
												})}
											{/if}
											{#if step.failed}
												<span class="text-destructive">
													{m.jobs_step_failed({
														count: step.failed
													})}
												</span>
											{/if}
											<Badge variant={jobStatusTone(step.status)} size="sm">{jobStatusLabel(step.status)}</Badge>
										</span>
									</div>
									{@render outcomeMessage(step.message)}
								</li>
							{/each}
						</ol>
					{/if}
					{#if targets.length}
						<h4 class="font-medium">{m.jobs_run_targets()}</h4>
						{#each targets as target (target.id)}
							<div class="space-y-1 rounded-lg border border-border/60 p-2">
								<p class="break-all">{target.id} · {jobStatusLabel(target.status)}</p>
								{@render outcomeMessage(target.message)}
								{@render outcomeActivity(target.activityId)}
							</div>
						{/each}
					{/if}
					{#if action.error}
						<p class="text-destructive">
							{extractApiErrorMessage(action.error)}
						</p>
					{/if}
					{#if availableActions.length > 0}
						<div class="flex flex-wrap gap-2">
							{#each availableActions as item (item.id)}
								<ArcaneButton
									action={item.action}
									tone={item.tone}
									customLabel={item.label}
									disabled={action.isPending}
									onclick={() =>
										action.mutate({
											runId: run.id,
											action: item.id
										})
									}
								/>
							{/each}
						</div>
					{/if}
				</div>
			{/if}
		</div>
	</div>
</div>
