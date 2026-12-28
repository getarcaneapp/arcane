<script lang="ts">
	import { ClockIcon, EditIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	import { scheduleLabel } from './job-status';

	let { schedule, disabled, onclick }: { schedule?: string; disabled: boolean; onclick: () => void } = $props();
</script>

<button
	type="button"
	title={schedule}
	class="inline-flex min-w-0 items-center gap-1.5 rounded-sm text-xs-plus text-muted-foreground transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
	{disabled}
	{onclick}
>
	<ClockIcon class="size-3.5" />
	<span class="sr-only">{m.jobs_schedule()}:</span>
	<span class="truncate">{schedule ? scheduleLabel(schedule) : m.default_schedule()}</span>
	{#if !disabled}
		<EditIcon class="size-3" />
	{/if}
</button>
