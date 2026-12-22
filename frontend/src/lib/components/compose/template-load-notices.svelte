<script lang="ts">
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { AlertIcon } from '#lib/icons/index.js';

	let { notices }: { notices: string[] } = $props();
</script>

{#if notices.length > 0}
	<Alert.Root variant="warning" size="sm">
		<AlertIcon class="size-4" />
		<Alert.Description>
			{#each notices as notice (notice)}
				<p>{notice}</p>
			{/each}
		</Alert.Description>
	</Alert.Root>
{/if}
