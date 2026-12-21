<script lang="ts">
	import * as CodeBlock from '#lib/components/ui/code-block/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { cn } from '#lib/utils.js';
	import { withOccurrenceKeys } from '#lib/utils/formatting.js';

	import { createLogTailAttachment, parseUpgradeLogLine, type UpgradeLogLevel } from './upgrade-job';

	let {
		logs,
		class: className,
		contentClass
	}: {
		logs: string[];
		class?: string;
		contentClass?: string;
	} = $props();

	const parsedLogs = $derived(withOccurrenceKeys(logs).map(({ value, key }) => ({ key, ...parseUpgradeLogLine(value) })));
	const followLogTail = createLogTailAttachment(() => logs.length);

	const levelMeta: Record<UpgradeLogLevel, { label: string; badge: string; row: string }> = {
		info: {
			label: 'INF',
			badge: 'bg-muted text-muted-foreground',
			row: 'border-l-transparent'
		},
		pull: {
			label: 'PUL',
			badge: 'bg-info/15 text-info',
			row: 'border-l-transparent'
		},
		ok: {
			label: 'OK',
			badge: 'bg-success/15 text-success',
			row: 'border-l-success'
		},
		warn: {
			label: 'WRN',
			badge: 'bg-warning/15 text-warning',
			row: 'border-l-warning'
		},
		error: {
			label: 'ERR',
			badge: 'bg-destructive/15 text-destructive',
			row: 'border-l-destructive'
		}
	};
</script>

{#if parsedLogs.length > 0}
	<CodeBlock.Root size="sm" class={className}>
		<CodeBlock.Content {@attach followLogTail} wrap class={contentClass}>
			{#each parsedLogs as entry (entry.key)}
				{const meta = $derived(levelMeta[entry.level])}
				<CodeBlock.Line>
					<span class={cn('-mx-2.5 flex items-baseline gap-2 border-l-2 py-0.5 pr-2.5 pl-2', meta.row)}>
						<span
							class={cn(
								'w-8 shrink-0 rounded px-1 text-center text-3xs leading-relaxed font-bold tracking-wider select-none',
								meta.badge
							)}
							aria-hidden="true"
						>
							{meta.label}
						</span>
						<span class="min-w-0 flex-1">
							{#each entry.tokens as token (token)}
								<span class={token.class}>{token.content}</span>
							{/each}
						</span>
					</span>
				</CodeBlock.Line>
			{/each}
		</CodeBlock.Content>
	</CodeBlock.Root>
{:else}
	<p class="text-xs text-muted-foreground italic">{m.environments_update_all_no_logs()}</p>
{/if}
