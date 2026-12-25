<script lang="ts">
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import IfPermitted from '#lib/components/if-permitted.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { activityStore } from '#lib/stores/activity.store.svelte.js';
	import type { Activity, ActivityStatus } from '#lib/types/activity.js';

	import { confirmCancelActivity } from './activity-cancel';
	import { isActiveActivityStatus } from './activity-groups';
	import ActivityJobHistoryButton from './activity-job-history-button.svelte';

	let {
		activity,
		status,
		canCancel = true
	}: {
		activity: Activity;
		status: ActivityStatus;
		/** Batches are cancelled per member, so their summary header omits cancel. */
		canCancel?: boolean;
	} = $props();

	const cancelable = $derived(canCancel && activity.type !== 'job_run' && isActiveActivityStatus(status));
</script>

{#if cancelable || activity.type === 'job_run'}
	<div class="flex flex-wrap items-center gap-2 empty:hidden">
		{#if cancelable}
			<IfPermitted perm="activities:cancel" envId={activity.sourceEnvironmentId || activity.environmentId}>
				<ArcaneButton
					action="cancel"
					tone="outline"
					customLabel={m.activity_cancel()}
					disabled={activityStore.isCancelling(activity.id)}
					onclick={() => confirmCancelActivity(activity.id)}
				/>
			</IfPermitted>
		{/if}
		<ActivityJobHistoryButton {activity} />
	</div>
{/if}
