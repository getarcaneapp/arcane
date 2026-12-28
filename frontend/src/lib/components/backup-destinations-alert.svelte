<script lang="ts">
	import * as Alert from '@getarcaneapp/ui/alert';

	import { AlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let { error }: { error: string | null } = $props();
</script>

{#if error}
	<Alert.Root variant="destructive" size="sm">
		<AlertIcon class="size-4" />
		<Alert.Description>{m.remote_destinations_load_failed()}: {error}</Alert.Description>
	</Alert.Root>
{/if}
