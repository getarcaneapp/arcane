<script lang="ts">
	import ErrorView from '#lib/components/error.svelte';

	import type { ErrorProps } from './$types';

	let { error }: ErrorProps = $props();
</script>

<ErrorView status={error.status} message={error.message} />
