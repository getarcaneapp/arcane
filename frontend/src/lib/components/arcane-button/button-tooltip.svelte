<script lang="ts" module>
	import { Tooltip as TooltipPrimitive } from 'bits-ui';

	export const buttonTooltip = TooltipPrimitive.createTether<string>();
</script>

<script lang="ts">
	import * as Tooltip from '#lib/components/ui/tooltip/index.js';
</script>

<!-- Rendered once in the root layout and shared by every ArcaneButton. -->
<TooltipPrimitive.Root tether={buttonTooltip} delayDuration={500} ignoreNonKeyboardFocus>
	{#snippet children({ payload })}
		<Tooltip.Content>{payload}</Tooltip.Content>
	{/snippet}
</TooltipPrimitive.Root>
