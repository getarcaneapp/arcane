<script lang="ts">
	import { m } from '#lib/paraglide/messages.js';
	import type { EnvironmentFailure } from '#lib/utils/environments.js';

	let { failedEnvironments }: { failedEnvironments: EnvironmentFailure[] } = $props();
</script>

{#if failedEnvironments.length > 0}
	<p class="text-xs text-muted-foreground">
		{m.all_environments_unavailable({
			environments: failedEnvironments.map(({ environment, message }) => `${environment.name} (${message})`).join(', ')
		})}
	</p>
{/if}
