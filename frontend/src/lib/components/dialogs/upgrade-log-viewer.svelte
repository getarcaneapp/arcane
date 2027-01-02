<script lang="ts">
	import { cn } from '@getarcaneapp/ui/utils';
	import type { Snippet } from 'svelte';

	import { m } from '#lib/paraglide/messages.js';
	import { withOccurrenceKeys } from '#lib/utils/formatting.js';

	import { createLogTailAttachment, parseUpgradeLogLine } from './upgrade-job';
	import UpgradeLogLine from './upgrade-log-line.svelte';
	import UpgradeLogToolbar from './upgrade-log-toolbar.svelte';

	let {
		logs,
		active,
		class: className,
		contentClass,
		expanded,
		ontoggle,
		heading = title,
		toolbarClass = 'border-y border-border/60 bg-muted/15'
	}: {
		logs: string[];
		active: boolean;
		class?: string;
		contentClass?: string;
		expanded?: boolean;
		ontoggle?: () => void;
		heading?: Snippet;
		toolbarClass?: string;
	} = $props();

	let raw = $state(false);
	const parsedLogs = $derived(
		withOccurrenceKeys(logs).map(({ value, key }) => ({ key, ...parseUpgradeLogLine(value) }))
	);
	const followLogTail = createLogTailAttachment(() => logs.length);
</script>

{#snippet title()}
	<h4 class="font-semibold">{m.common_logs()}</h4>
{/snippet}

<div class={cn('flex min-h-0 flex-col bg-muted/10', className)}>
	<UpgradeLogToolbar text={logs.join('\n')} bind:raw {expanded} {ontoggle} {heading} class={toolbarClass} />
	{#if parsedLogs.length}
		<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
		<div
			{@attach followLogTail}
			tabindex={0}
			class={cn('min-h-0 overflow-y-auto px-3 py-3 font-mono text-xs-plus leading-relaxed wrap-anywhere', contentClass)}
		>
			{#each parsedLogs as entry, index (entry.key)}
				<UpgradeLogLine
					{entry}
					{raw}
					live={active && index === parsedLogs.length - 1 && (entry.level === 'info' || entry.level === 'pull')}
				/>
			{/each}
		</div>
	{:else}
		<p class="p-5 text-sm text-muted-foreground">{m.environments_update_all_no_logs()}</p>
	{/if}
</div>
