<script lang="ts">
	import type { ProviderDefinition } from '@getarcaneapp/types';
	import * as ArcaneTooltip from '@getarcaneapp/ui/arcane-tooltip';
	import type { Snippet } from 'svelte';

	import IconImage from '#lib/components/icon-image.svelte';
	import { ApiKeyIcon } from '#lib/icons/index.js';

	import { providerIconUrl } from './table-helpers.js';

	let { definition, label, fallback }: { definition: ProviderDefinition; label: string; fallback: Snippet } = $props();

	const iconUrl = $derived(providerIconUrl(definition));
</script>

{#if iconUrl}
	<ArcaneTooltip.Root>
		<ArcaneTooltip.Trigger aria-label={label}>
			<IconImage src={iconUrl} fallback={ApiKeyIcon} class="size-5" containerClass="size-8" />
		</ArcaneTooltip.Trigger>
		<ArcaneTooltip.Content>{label}</ArcaneTooltip.Content>
	</ArcaneTooltip.Root>
{:else}
	{@render fallback()}
{/if}
