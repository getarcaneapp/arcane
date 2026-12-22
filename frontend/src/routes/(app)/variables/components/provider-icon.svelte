<script lang="ts">
	import type { Snippet } from 'svelte';

	import * as ArcaneTooltip from '#lib/components/arcane-tooltip/index.js';
	import IconImage from '#lib/components/icon-image.svelte';
	import { ApiKeyIcon } from '#lib/icons/index.js';
	import type { ProviderDefinition } from '#lib/types/provider.js';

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
