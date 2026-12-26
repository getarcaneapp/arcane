<script lang="ts">
	import { resolve } from '$app/paths';

	import ResourceErrorPage from '#lib/components/resource-error-page.svelte';
	import { m } from '#lib/paraglide/messages.js';
</script>

<ResourceErrorPage
	fallbackTitle={m.common_load_failed({ resource: m.resource_template() })}
	backLabel={m.common_back_to({ resource: m.templates_title() })}
	backHref={resolve('/(app)/projects/templates')}
/>
