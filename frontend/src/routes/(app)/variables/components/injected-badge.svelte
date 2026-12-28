<script lang="ts">
	import { Badge } from '@getarcaneapp/ui/badge';

	import { ContainersIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let { injected }: { injected: boolean } = $props();
</script>

{#if injected}
	<Badge variant="blue" size="sm" title={m.inject_into_all_containers()}>
		<ContainersIcon class="size-3" />
		{m.injected()}
	</Badge>
{/if}
