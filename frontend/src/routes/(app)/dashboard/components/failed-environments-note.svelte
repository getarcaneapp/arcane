<script lang="ts">
	import type { EnvironmentFailure } from '@getarcaneapp/types';

	import { m } from '#lib/paraglide/messages.js';

	let { failedEnvironments }: { failedEnvironments: EnvironmentFailure[] } = $props();
</script>

{#if failedEnvironments.length > 0}
	<p class="text-xs text-muted-foreground">
		{m.all_environments_unavailable({
			environments: failedEnvironments.map(({ environment, message }) => `${environment.name} (${message})`).join(', ')
		})}
	</p>
{/if}
