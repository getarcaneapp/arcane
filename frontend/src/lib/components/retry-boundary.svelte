<script lang="ts">
	import type { Snippet } from 'svelte';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { AlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let { children, fallbackClass }: { children: Snippet; fallbackClass?: string } = $props();
</script>

{#snippet retry(reset: () => void)}
	<Alert.Root variant="destructive" icon={AlertIcon} heading={m.error_generic()}>
		<div class="mt-3">
			<ArcaneButton action="refresh" customLabel={m.common_retry()} onclick={reset} />
		</div>
	</Alert.Root>
{/snippet}

<svelte:boundary>
	{@render children()}
	{#snippet failed(_renderError: unknown, reset: () => void)}
		{#if fallbackClass}
			<div class={fallbackClass}>{@render retry(reset)}</div>
		{:else}
			{@render retry(reset)}
		{/if}
	{/snippet}
</svelte:boundary>
