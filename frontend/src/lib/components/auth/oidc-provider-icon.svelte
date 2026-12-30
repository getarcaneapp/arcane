<script lang="ts">
	import { OpenIdIcon } from '#lib/icons/index.js';

	let { logoUrl, class: className = 'size-4' }: { logoUrl?: string; class?: string } = $props();

	let broken = $derived.by(() => {
		void logoUrl;
		return false;
	});
</script>

{#if logoUrl && !broken}
	<img src={logoUrl} alt="" class={['object-contain', className]} onerror={() => (broken = true)} />
{:else}
	<OpenIdIcon class={className} />
{/if}
