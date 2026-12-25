<script lang="ts">
	import { resolve } from '$app/paths';

	import ResourceErrorPage from '#lib/components/resource-error-page.svelte';
	import { m } from '#lib/paraglide/messages.js';
</script>

<ResourceErrorPage
	fallbackTitle={m.common_load_failed({ resource: m.resource_registry() })}
	backLabel={m.common_back_to({ resource: m.registries_title() })}
	backHref={resolve('/(app)/images/registries')}
/>
