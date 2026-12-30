<script lang="ts">
	import * as Alert from '@getarcaneapp/ui/alert';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';

	import { AlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import type { EnvironmentSum } from '#lib/utils/environments.js';
	import { withOccurrenceKeys } from '#lib/utils/formatting.js';

	type Props = {
		overview: Pick<EnvironmentSum<unknown>, 'failedEnvironments' | 'excludedEnvironments'>;
		errors?: string[];
		onRetry: () => Promise<void>;
	};

	let { overview, errors = [], onRetry }: Props = $props();
</script>

{#if overview.failedEnvironments.length > 0 || errors.length > 0}
	<Alert.Root variant="warning-subtle" size="sm" icon={AlertIcon}>
		<div class="flex flex-wrap items-center justify-between gap-2">
			<Alert.Description>
				{#if overview.failedEnvironments.length > 0}
					<p>
						{m.all_environments_unavailable({
							environments: overview.failedEnvironments
								.map(({ environment, message }) => `${environment.name} (${message})`)
								.join(', ')
						})}
					</p>
				{/if}
				{#each withOccurrenceKeys(errors) as error (error.key)}
					<p class="whitespace-pre-line">{error.value}</p>
				{/each}
			</Alert.Description>
			<ArcaneButton action="refresh" customLabel={m.common_retry()} onClickPromise={onRetry} />
		</div>
	</Alert.Root>
{/if}

{#if overview.excludedEnvironments.length > 0}
	<Alert.Root variant="warning-subtle" size="sm" icon={AlertIcon} class="mt-3">
		<Alert.Description>
			{m.all_environments_excluded({
				count: overview.excludedEnvironments.length,
				limit: settingsStore.current?.allEnvironmentsLimit ?? 0
			})}
		</Alert.Description>
	</Alert.Root>
{/if}
