<script lang="ts">
	import type { UpgradeJobResult } from '@getarcaneapp/types';
	import { cn } from '@getarcaneapp/ui/utils';

	import { SuccessIcon, ClockIcon, ArrowDownIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { MANAGER_ENVIRONMENT_ID } from '#lib/stores/upgrade-job.store.svelte.js';

	import UpdateAllElapsed from './update-all-elapsed.svelte';
	import { formatUpgradeVersions, upgradeStages, upgradeStatusDisplay } from './upgrade-job';
	import UpgradeLogViewer from './upgrade-log-viewer.svelte';

	let { result, expanded, ontoggle }: { result: UpgradeJobResult; expanded: boolean; ontoggle: () => void } = $props();
	let showStages = $state(false);

	const display = $derived(upgradeStatusDisplay[result.status] ?? upgradeStatusDisplay.pending);
	const isManager = $derived(result.environmentId === MANAGER_ENVIRONMENT_ID);
	const logs = $derived(result.logs ?? []);
	const stageIndex = $derived(upgradeStages.findIndex((entry) => entry.stage === result.stage));
	const versions = $derived(formatUpgradeVersions(result));
</script>

{#snippet stageLabel(entry: (typeof upgradeStages)[number])}
	{#if entry.stage === 'reconnecting' && isManager}
		{m.environments_update_all_stage_manager_restart()}
	{:else}
		{entry.label()}
	{/if}
{/snippet}

<div class="flex min-h-0 flex-1 flex-col text-sm">
	<div class="max-h-1/2 shrink-0 overflow-y-auto px-5 py-4">
		<div class="flex items-center gap-2">
			<h3 class="truncate text-base font-semibold">{result.environmentName}</h3>
			{#if isManager}<span class="rounded-xl border px-1 text-3xs text-muted-foreground">{m.manager()}</span>{/if}
		</div>
		{#if result.status === 'updating'}
			{const current = $derived(upgradeStages[stageIndex])}
			<button
				type="button"
				class="mt-1 flex items-center gap-2 text-left text-primary hover:underline"
				aria-expanded={showStages}
				onclick={() => (showStages = !showStages)}
			>
				<span class="size-2 shrink-0 rounded-full bg-primary"></span>
				{#if current}{@render stageLabel(current)}{:else}{display.label()}{/if}
				<ArrowDownIcon class={cn('size-4 shrink-0', showStages && 'rotate-180')} />
			</button>
		{:else}
			<span class={display.text}>{display.label()}</span>
		{/if}
		{#if result.status === 'failed' && result.error}
			<p class="wrap-anywhere text-destructive">{result.error}</p>
		{/if}
		{#if versions && (result.status !== 'updating' || showStages)}
			<p class="mt-1 text-xs text-muted-foreground">{versions}</p>
		{/if}
		{#if result.status === 'updating' && showStages}
			<ol class="mt-3 space-y-1.5">
				{#each upgradeStages as entry, index (entry.stage)}
					<li
						class={cn(
							'flex items-center gap-2',
							index < stageIndex && 'text-muted-foreground',
							index === stageIndex && 'font-medium',
							index > stageIndex && 'text-muted-foreground/60'
						)}
					>
						{#if index < stageIndex}
							<SuccessIcon class="size-3.5 shrink-0 text-success" />
						{:else if index === stageIndex}
							<span class="mx-0.75 size-2 shrink-0 rounded-full bg-primary"></span>
						{:else}
							<ClockIcon class="size-3.5 shrink-0" />
						{/if}
						<span class="min-w-0 flex-1 truncate">
							{@render stageLabel(entry)}
						</span>
						{#if index === stageIndex && result.stageStartedAt}
							<UpdateAllElapsed
								class="shrink-0 text-xs font-normal text-muted-foreground"
								since={result.stageStartedAt}
							/>
						{/if}
					</li>
				{/each}
			</ol>
		{/if}
	</div>
	<UpgradeLogViewer
		{logs}
		active={result.status === 'updating'}
		{expanded}
		{ontoggle}
		class="flex-1"
		contentClass="flex-1"
	/>
</div>
