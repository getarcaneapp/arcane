<script lang="ts">
	import ErrorView from '#lib/components/error.svelte';

	import type { ErrorProps } from './$types';

	const props: ErrorProps = $props();
</script>

<ErrorView status={props.error.status} message={props.error.message} />
