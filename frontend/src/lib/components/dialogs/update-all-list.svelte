<script lang="ts">
	import type { UpgradeJobResult } from '@getarcaneapp/types';
	import { cn } from '@getarcaneapp/ui/utils';

	import { m } from '#lib/paraglide/messages.js';
	import { MANAGER_ENVIRONMENT_ID } from '#lib/stores/upgrade-job.store.svelte.js';

	import { createTabOutlineAttachment } from './tab-outline';
	import UpdateAllElapsed from './update-all-elapsed.svelte';
	import { upgradeResultLabel } from './upgrade-job';
	import UpgradeLogViewer from './upgrade-log-viewer.svelte';
	import UpgradeProgress from './upgrade-progress.svelte';

	let {
		results,
		selected,
		onselect,
		expanded,
		ontoggle
	}: {
		results: UpgradeJobResult[];
		selected?: UpgradeJobResult;
		onselect: (environmentId: string) => void;
		expanded: boolean;
		ontoggle: () => void;
	} = $props();

	const glowId = $props.id();
	const outline = createTabOutlineAttachment(() => [results, selected?.environmentId]);
</script>

<div {@attach outline} class="relative flex min-h-0 flex-1 flex-col md:flex-row">
	<ul class={cn('flex shrink-0 overflow-auto px-3 md:w-56 md:flex-col md:pr-0', expanded && 'hidden')}>
		{#each results as result (result.environmentId)}
			{const current = $derived(result.environmentId === selected?.environmentId)}
			<li
				class={cn(
					'shrink-0 max-md:w-44',
					current && 'sticky inset-0 z-1 rounded-t-lg data-stuck:bg-background md:rounded-l-lg md:rounded-tr-none'
				)}
			>
				<button
					type="button"
					aria-current={current}
					class={cn(
						'flex h-full w-full flex-col gap-1.5 p-3 text-left text-sm transition-colors',
						!current && 'text-muted-foreground hover:text-foreground'
					)}
					onclick={() => onselect(result.environmentId)}
				>
					<span class="flex w-full items-baseline gap-2">
						<span class="min-w-0 flex-1 truncate font-medium">{result.environmentName}</span>
						{#if result.status === 'updating'}
							<span class="shrink-0 text-xs text-muted-foreground tabular-nums">{result.percent}%</span>
						{/if}
					</span>
					{#if result.status !== 'pending'}<UpgradeProgress {result} />{/if}
					<span class="flex w-full items-baseline gap-2 text-xs text-muted-foreground">
						<span class={cn('min-w-0 flex-1', result.status === 'failed' && 'text-destructive')}>
							{result.status === 'pending' && result.environmentId === MANAGER_ENVIRONMENT_ID
								? m.manager_goes_last()
								: upgradeResultLabel(result)}
						</span>
						{#if result.status === 'updating' && result.stageStartedAt}
							<UpdateAllElapsed since={result.stageStartedAt} short class="shrink-0 tabular-nums" />
						{/if}
					</span>
				</button>
			</li>
		{/each}
	</ul>
	<div class="flex min-h-0 min-w-0 flex-1 flex-col">
		{#if selected}
			{#key selected.environmentId}
				<UpgradeLogViewer
					logs={selected.logs ?? []}
					active={selected.status === 'updating'}
					{expanded}
					{ontoggle}
					class="flex-1 bg-transparent"
					contentClass="flex-1"
					toolbarClass="items-start pl-5"
				>
					{#snippet heading()}
						<div class="flex max-h-24 flex-wrap items-baseline gap-x-3 overflow-y-auto py-1">
							{#if expanded}
								<span class="truncate font-semibold">{selected.environmentName}</span>
								{#if selected.status === 'updating' && selected.stageStartedAt}
									<UpdateAllElapsed
										since={selected.stageStartedAt}
										short
										class="text-xs text-muted-foreground tabular-nums"
									/>
								{/if}
							{/if}
							{#if selected.status === 'failed' && selected.error}
								<p class="min-w-0 wrap-anywhere text-destructive">{selected.error}</p>
							{/if}
						</div>
					{/snippet}
				</UpgradeLogViewer>
			{/key}
		{/if}
	</div>
	<svg class="pointer-events-none absolute inset-0 z-2 size-full overflow-visible rounded-lg" aria-hidden="true">
		<defs>
			<radialGradient id={glowId} gradientUnits="userSpaceOnUse">
				<stop offset="0" stop-color="var(--primary)" stop-opacity="0.7" />
				<stop offset="0.45" stop-color="var(--primary)" stop-opacity="0.55" />
				<stop offset="1" stop-color="var(--primary)" stop-opacity="0" />
			</radialGradient>
		</defs>
		<path class="fill-none stroke-border" />
		<path class="tab-glow fill-none" stroke="url(#{glowId})" />
	</svg>
</div>

<style>
	.tab-glow {
		filter: drop-shadow(0 0 2px color-mix(in oklab, var(--primary) 55%, transparent))
			drop-shadow(0 0 8px var(--primary));
	}
</style>
