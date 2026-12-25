<script lang="ts">
	import { resolve } from '$app/paths';

	import ResourceErrorPage from '#lib/components/resource-error-page.svelte';
	import { m } from '#lib/paraglide/messages.js';
</script>

<ResourceErrorPage
	fallbackTitle={m.failed_to_load_stack_details()}
	backLabel={m.common_back_to({ resource: m.swarm_stacks_title() })}
	backHref={resolve('/(app)/swarm/stacks')}
/>
