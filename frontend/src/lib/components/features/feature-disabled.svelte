<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { featureStore } from '#lib/stores/features.store.svelte.js';
	import { hasAnyPermission } from '#lib/utils/auth.js';

	let { environmentId }: { environmentId: string } = $props();
</script>

<div class="flex flex-col items-start gap-4 p-6" role="status">
	<h1 class="text-xl font-semibold">{m.features_vulnerability_management()}</h1>
	{#if featureStore.status(environmentId) === 'ready'}
		<p>{m.features_vulnerability_disabled()}</p>
	{:else}
		<p>{m.features_unavailable()}</p>
		<ArcaneButton
			action="base"
			customLabel={m.common_retry()}
			onclick={() => void featureStore.refresh([environmentId])}
		/>
	{/if}
	{#if
		hasAnyPermission(['environment-settings:read', 'environment-settings:update'], environmentId) &&
		hasAnyPermission(['environments:list', 'environments:read'], '*')
	}
		<ArcaneButton
			action="base"
			customLabel={m.features_title()}
			onclick={() => goto(resolve(`/(app)/agents/[id]?tab=features#features`, { id: environmentId }))}
		/>
	{/if}
</div>
