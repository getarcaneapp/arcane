<script lang="ts">
	import { refreshAll } from '$app/navigation';

	import ErrorView from '#lib/components/error.svelte';

	import type { ErrorProps } from './$types';

	const props: ErrorProps = $props();
</script>

<ErrorView status={props.error.status} message={props.error.message} onRetry={refreshAll} class="min-h-0" />
