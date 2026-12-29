<script lang="ts">
	import type { EnvironmentFailure, EnvironmentRef } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as Popover from '@getarcaneapp/ui/popover';
	import { cn } from '@getarcaneapp/ui/utils';

	import { AlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		failedEnvironments,
		excludedEnvironments = [],
		refreshError,
		onRetry
	}: {
		failedEnvironments: EnvironmentFailure[];
		excludedEnvironments?: EnvironmentRef[];
		refreshError?: unknown;
		onRetry?: () => Promise<unknown>;
	} = $props();

	const issuesPillLabel = $derived.by(() => {
		if (failedEnvironments.length > 0) return m.count_unavailable({ count: failedEnvironments.length });
		if (excludedEnvironments.length > 0) return m.count_not_shown({ count: excludedEnvironments.length });
		return m.refresh_failed();
	});
</script>

{#snippet RetryButton(retry: () => Promise<unknown>)}
	<ArcaneButton
		action="refresh"
		customLabel={m.common_retry()}
		onClickPromise={async () =>
			handleApiResultWithCallbacks({ result: await tryCatch(retry()), message: m.common_failed() })
		}
	/>
{/snippet}

<Popover.Root>
	<Popover.Trigger>
		{#snippet child({ props })}
			<ArcaneButton
				{...props}
				action="base"
				tone="outline-warning"
				icon={AlertIcon}
				customLabel={issuesPillLabel}
				class="shrink-0"
			/>
		{/snippet}
	</Popover.Trigger>
	<Popover.Content align="end" size="sm" class="w-80">
		<div class="space-y-3">
			{#if failedEnvironments.length > 0}
				<div class="space-y-2">
					<div class="flex items-center justify-between gap-2">
						<div class="flex items-center gap-1.5 text-xs font-medium text-foreground">
							<AlertIcon class="size-3.5 shrink-0 text-warning" />
							<span>{m.unavailable_agents()}</span>
						</div>
						{#if onRetry}
							{@render RetryButton(onRetry)}
						{/if}
					</div>
					<ul class="space-y-1.5 text-xs">
						{#each failedEnvironments as failure (failure.environment.id)}
							<li class="rounded-md bg-muted/50 px-2.5 py-1.5">
								<div class="font-medium text-foreground">{failure.environment.name}</div>
								<div class="text-muted-foreground">{failure.message}</div>
							</li>
						{/each}
					</ul>
				</div>
			{/if}

			{#if refreshError}
				<div class={cn('space-y-2', failedEnvironments.length > 0 && 'border-t border-border/60 pt-2.5')}>
					<div class="flex items-start justify-between gap-2 text-xs text-muted-foreground">
						<span>{m.containers_resource_refresh_failed({ message: extractApiErrorMessage(refreshError) })}</span>
						{#if onRetry && failedEnvironments.length === 0}
							{@render RetryButton(onRetry)}
						{/if}
					</div>
				</div>
			{/if}

			{#if excludedEnvironments.length > 0}
				<p
					class={cn(
						'text-xs text-muted-foreground',
						(failedEnvironments.length > 0 || Boolean(refreshError)) && 'border-t border-border/60 pt-2.5'
					)}
				>
					{m.all_environments_excluded({
						count: excludedEnvironments.length,
						limit: settingsStore.current?.allEnvironmentsLimit ?? 0
					})}
				</p>
			{/if}
		</div>
	</Popover.Content>
</Popover.Root>
