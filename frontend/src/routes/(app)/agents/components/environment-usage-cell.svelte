<script lang="ts">
	import { Progress } from '#lib/components/ui/progress/index.js';
	import { m } from '#lib/paraglide/messages.js';

	import { getUsageTone } from '../../containers/container-table.helpers';

	interface Props {
		/** Undefined when the environment reports no host stats. */
		percent: number | undefined;
	}

	let { percent }: Props = $props();
</script>

{#if percent === undefined}
	<span class="text-sm text-muted-foreground" title={m.host_stats_unavailable()}>—</span>
	<span class="sr-only">{m.host_stats_unavailable()}</span>
{:else}
	<div class="flex min-w-32 items-center gap-2">
		<span class="w-12 shrink-0 text-sm tabular-nums">{percent.toFixed(1)}%</span>
		<Progress value={Math.min(percent, 100)} tone={getUsageTone(percent)} class="h-1.5" aria-label={`${percent.toFixed(1)}%`} />
	</div>
{/if}
