<script lang="ts">
	import { CopyButton } from '#lib/components/ui/copy-button/index.js';
	import { ExpandIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { cn } from '#lib/utils.js';
	import { withOccurrenceKeys } from '#lib/utils/formatting.js';

	import { createLogTailAttachment, parseUpgradeLogLine } from './upgrade-job';

	let {
		logs,
		active,
		class: className,
		contentClass,
		expanded,
		ontoggle
	}: {
		logs: string[];
		active: boolean;
		class?: string;
		contentClass?: string;
		expanded?: boolean;
		ontoggle?: () => void;
	} = $props();

	let raw = $state(false);
	const parsedLogs = $derived(
		withOccurrenceKeys(logs).map(({ value, key }) => ({ key, ...parseUpgradeLogLine(value) }))
	);
	const followLogTail = createLogTailAttachment(() => logs.length);
</script>

{#snippet original(entry: ReturnType<typeof parseUpgradeLogLine>)}
	<span class="whitespace-pre-wrap">
		{#each entry.tokens as token (token)}<span class={token.class}>{token.content}</span>{/each}
	</span>
{/snippet}

<div class={cn('flex min-h-0 flex-col bg-muted/10', className)}>
	<div class="flex items-center gap-2 border-y border-border/60 bg-muted/15 px-4 py-2 text-sm">
		<h4 class="mr-auto font-semibold">{m.common_logs()}</h4>
		{#if logs.length}
			<button
				type="button"
				class="rounded-md px-2 py-1 text-xs text-muted-foreground hover:bg-muted aria-pressed:bg-primary/15 aria-pressed:text-primary"
				aria-pressed={raw}
				onclick={() => (raw = !raw)}
			>
				{m.common_raw()}
			</button>
			<CopyButton text={logs.join('\n')} tabindex={0} class="size-7" />
		{/if}
		{#if ontoggle}
			<button
				type="button"
				class="rounded-md p-1.5 text-xs text-muted-foreground hover:bg-muted"
				aria-label={expanded ? m.show_agent_list() : m.expand_logs()}
				onclick={ontoggle}
			>
				{#if expanded}{m.workspace_restore()}{:else}<ExpandIcon class="size-4" />{/if}
			</button>
		{/if}
	</div>
	{#if parsedLogs.length}
		<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
		<div
			{@attach followLogTail}
			tabindex={0}
			class={cn('min-h-0 overflow-y-auto px-3 py-3 font-mono text-xs-plus leading-relaxed wrap-anywhere', contentClass)}
		>
			{#each parsedLogs as entry, index (entry.key)}
				{const live = $derived(
					active && index === parsedLogs.length - 1 && (entry.level === 'info' || entry.level === 'pull')
				)}
				<div
					class={cn(
						'rounded-md px-2 py-1',
						live && 'bg-primary/10',
						entry.level === 'error' && 'bg-destructive/10',
						entry.level === 'warn' && 'bg-warning/10'
					)}
				>
					{#if !raw && entry.summary}
						<details>
							<summary class="flex cursor-pointer items-baseline gap-3 rounded-sm hover:bg-muted/50 sm:gap-4">
								{#if entry.summary.time}
									<span class="shrink-0 text-muted-foreground tabular-nums">{entry.summary.time}</span>
								{/if}
								<span class={entry.summary.class}>
									<span class={live ? 'shimmer font-medium shimmer-color-primary' : undefined}>
										{entry.summary.message}
									</span>{#if entry.summary.context}
										<span class={entry.level === 'info' ? 'text-(--syntax-string)' : ''}>
											{` ${entry.summary.context}`}
										</span>
									{/if}
								</span>
							</summary>
							<div class="my-2 border-l-2 border-primary/40 pl-3 text-xs">{@render original(entry)}</div>
						</details>
					{:else if live && !raw}
						<span class="shimmer font-medium shimmer-color-primary">{@render original(entry)}</span>
					{:else}
						{@render original(entry)}
					{/if}
				</div>
			{/each}
		</div>
	{:else}
		<p class="p-5 text-sm text-muted-foreground">{m.environments_update_all_no_logs()}</p>
	{/if}
</div>
