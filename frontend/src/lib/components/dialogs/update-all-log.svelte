<script lang="ts">
	import type { UpgradeJobResult } from '@getarcaneapp/types';
	import { cn } from '@getarcaneapp/ui/utils';

	import { m } from '#lib/paraglide/messages.js';
	import { environmentColor, environmentColorPalette } from '#lib/stores/environment-colors.store.svelte.js';
	import { MANAGER_ENVIRONMENT_ID } from '#lib/stores/upgrade-job.store.svelte.js';

	import UpdateAllElapsed from './update-all-elapsed.svelte';
	import {
		createCombinedUpgradeLog,
		foldExistingLayers,
		type CombinedLogEntry,
		type CombinedLogRow
	} from './upgrade-combined-log';
	import { createLogTailAttachment, upgradeResultLabel } from './upgrade-job';
	import UpgradeLogLine from './upgrade-log-line.svelte';
	import UpgradeLogToolbar from './upgrade-log-toolbar.svelte';
	import UpgradeProgress from './upgrade-progress.svelte';

	let { results, expanded, ontoggle }: { results: UpgradeJobResult[]; expanded: boolean; ontoggle: () => void } =
		$props();

	let raw = $state(false);
	let filterId = $state<string | null>(null);

	const merge = createCombinedUpgradeLog();
	const entries = $derived(merge(results));
	const visible = $derived(filterId ? entries.filter((entry) => entry.environmentId === filterId) : entries);
	const rows: CombinedLogRow[] = $derived(
		raw ? visible.map((entry) => ({ key: entry.key, entry })) : foldExistingLayers(visible)
	);
	const text = $derived(
		visible.map((entry) => (filterId ? entry.line : `${entry.environmentName} | ${entry.line}`)).join('\n')
	);
	const filtered = $derived(results.find((result) => result.environmentId === filterId));
	const colors = $derived(
		new Map(
			results.map(({ environmentId }, index) => [
				environmentId,
				environmentColor(environmentId) ?? environmentColorPalette[index % environmentColorPalette.length]
			])
		)
	);

	const compact = $derived(results.length > 6);
	const done = $derived(
		compact ? results.filter((result) => result.status === 'updated' || result.status === 'up_to_date') : []
	);
	const queued = $derived(compact ? results.filter((result) => result.status === 'pending') : []);
	const listed = $derived(results.filter((result) => !done.includes(result) && !queued.includes(result)));

	const followLogTail = createLogTailAttachment(() => visible.length);

	function toggleFilter(environmentId: string) {
		filterId = filterId === environmentId ? null : environmentId;
	}
</script>

{#snippet agentName(entry: CombinedLogEntry)}
	<span
		class="agent-name w-20 shrink-0 truncate sm:w-36"
		title={entry.environmentName}
		style:--agent-color={colors.get(entry.environmentId)}
	>
		{entry.environmentName}
	</span>
{/snippet}

{#snippet summary(label: string, group: UpgradeJobResult[])}
	<li class="flex flex-wrap gap-x-3 py-1 text-muted-foreground">
		<span>{label}</span>
		{#each group as result (result.environmentId)}
			<button
				type="button"
				class="agent-name hover:underline aria-pressed:underline"
				aria-pressed={filterId === result.environmentId}
				style:--agent-color={colors.get(result.environmentId)}
				onclick={() => toggleFilter(result.environmentId)}
			>
				{result.environmentName}
			</button>
		{/each}
	</li>
{/snippet}

<div class="flex min-h-0 flex-1 flex-col">
	<UpgradeLogToolbar {text} bind:raw {expanded} {ontoggle} class="pl-6">
		{#snippet heading()}
			{#if filtered}
				<span class="flex min-w-0 items-baseline gap-3">
					<span class="truncate font-semibold">{filtered.environmentName}</span>
					<button
						type="button"
						class="shrink-0 text-xs text-muted-foreground underline underline-offset-4 hover:text-foreground"
						onclick={() => (filterId = null)}
					>
						{m.show_all_agents()}
					</button>
				</span>
			{:else}
				<h4 class="font-semibold">{m.common_logs()}</h4>
			{/if}
		{/snippet}
	</UpgradeLogToolbar>
	{#if rows.length > 0}
		<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
		<div
			{@attach followLogTail}
			tabindex={0}
			class="min-h-0 flex-1 overflow-y-auto px-4 py-2 font-mono text-xs-plus leading-relaxed wrap-anywhere"
		>
			{#each rows as row (row.key)}
				{#if row.layers}
					<details class="px-2 py-1">
						<summary class="flex cursor-pointer items-baseline gap-3 rounded-sm hover:bg-muted/50 sm:gap-4">
							{@render agentName(row.entry)}
							<span class="min-w-0 text-muted-foreground underline decoration-dotted underline-offset-4">
								{row.layers.length === 1
									? m.layers_already_present_one()
									: m.layers_already_present({ count: row.layers.length })}
							</span>
						</summary>
						{#each row.layers as layer (layer.key)}
							<div class="-mx-2">
								<UpgradeLogLine entry={layer} {raw}>
									{#snippet source()}{@render agentName(layer)}{/snippet}
								</UpgradeLogLine>
							</div>
						{/each}
					</details>
				{:else}
					<UpgradeLogLine entry={row.entry} {raw}>
						{#snippet source()}{@render agentName(row.entry)}{/snippet}
					</UpgradeLogLine>
				{/if}
			{/each}
		</div>
	{:else}
		<p class="flex-1 px-6 py-4 text-sm text-muted-foreground">{m.environments_update_all_no_logs()}</p>
	{/if}
	<ul class="max-h-1/2 shrink-0 overflow-y-auto border-t border-border/60 px-6 py-3 font-mono text-xs-plus">
		{#if done.length > 0}
			{@render summary(m.environments_update_all_legend_done({ count: done.length }), done)}
		{/if}
		{#each listed as result (result.environmentId)}
			<li class="py-1">
				<button
					type="button"
					class={cn(
						'group flex w-full flex-wrap items-center gap-x-4 text-left transition-opacity',
						filterId && filterId !== result.environmentId && 'opacity-50 hover:opacity-100'
					)}
					aria-pressed={filterId === result.environmentId}
					onclick={() => toggleFilter(result.environmentId)}
				>
					<span
						class="agent-name w-28 shrink-0 truncate group-hover:underline sm:w-36"
						style:--agent-color={colors.get(result.environmentId)}
					>
						{result.environmentName}
					</span>
					<UpgradeProgress {result} color={colors.get(result.environmentId)} class="min-w-0 flex-1" />
					<span
						class={cn(
							'w-56 shrink-0 max-sm:order-last max-sm:w-full',
							result.status === 'failed' && 'text-destructive'
						)}
					>
						{result.status === 'pending' && result.environmentId === MANAGER_ENVIRONMENT_ID
							? m.manager_goes_last()
							: upgradeResultLabel(result)}
					</span>
					<span class="w-24 shrink-0 truncate text-right text-muted-foreground tabular-nums max-sm:hidden">
						{#if result.status === 'updating' && result.stageStartedAt}
							<UpdateAllElapsed since={result.stageStartedAt} short />
						{/if}
					</span>
				</button>
				{#if result.status === 'failed' && result.error}
					<p class="pt-1 wrap-anywhere text-destructive">{result.error}</p>
				{/if}
			</li>
		{/each}
		{#if queued.length > 0}
			{@render summary(m.environments_update_all_legend_queued({ count: queued.length }), queued)}
		{/if}
	</ul>
</div>

<style>
	.agent-name {
		color: color-mix(in srgb, var(--agent-color) 75%, var(--foreground));
	}
</style>
