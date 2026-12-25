<script lang="ts">
	import { page } from '$app/state';

	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();
</script>

{#key page.params.id}
	{@render children()}
{/key}
