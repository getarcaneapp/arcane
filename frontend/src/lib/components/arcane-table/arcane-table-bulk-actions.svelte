<script lang="ts">
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import * as ArcaneTooltip from '#lib/components/arcane-tooltip/index.js';

	import type { BulkAction } from './arcane-table.types.svelte';

	let {
		selectedIds = [],
		selectionDisabled = false,
		bulkActions = []
	}: {
		selectedIds?: string[];
		selectionDisabled?: boolean;
		bulkActions?: BulkAction[];
	} = $props();

	function toButtonAction(action: BulkAction['action']) {
		switch (action) {
			case 'up':
				return 'start' as const;
			case 'down':
				return 'stop' as const;
			default:
				return action;
		}
	}

	const buttonActions = $derived(
		bulkActions.map((item) => ({
			...item,
			action: toButtonAction(item.action)
		}))
	);
</script>

{#if !selectionDisabled && selectedIds.length > 0 && bulkActions.length > 0}
	<div class="order-2 flex shrink-0 items-center gap-1.5">
		{#each buttonActions as bulkAction (bulkAction.id)}
			<ArcaneTooltip.Root>
				<ArcaneTooltip.Trigger>
					{#snippet child({ props })}
						<ArcaneButton
							{...props}
							action={bulkAction.action}
							size="icon"
							icon={bulkAction.icon}
							customLabel={bulkAction.label}
							onclick={() => bulkAction.onclick(selectedIds)}
							disabled={bulkAction.disabled || bulkAction.loading}
							loading={bulkAction.loading}
							title={bulkAction.disabled ? bulkAction.disabledReason : undefined}
						/>
					{/snippet}
				</ArcaneTooltip.Trigger>
				<ArcaneTooltip.Content side="bottom">
					{bulkAction.label}
				</ArcaneTooltip.Content>
			</ArcaneTooltip.Root>
		{/each}
	</div>
{/if}
