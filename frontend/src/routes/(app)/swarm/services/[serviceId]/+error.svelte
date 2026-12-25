<script lang="ts">
	import { resolve } from '$app/paths';

	import ResourceErrorPage from '#lib/components/resource-error-page.svelte';
	import { m } from '#lib/paraglide/messages.js';
</script>

<ResourceErrorPage
	fallbackTitle={m.failed_to_load_service_details()}
	backLabel={m.common_back_to({ resource: m.services() })}
	backHref={resolve('/(app)/swarm/services')}
/>
