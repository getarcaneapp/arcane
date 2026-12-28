<script lang="ts">
	import type { HardenedImageInfo } from '@getarcaneapp/types';
	import * as ArcaneTooltip from '@getarcaneapp/ui/arcane-tooltip';
	import { Badge } from '@getarcaneapp/ui/badge';

	import { m } from '#lib/paraglide/messages.js';
	import { hardenedImageDisplay } from '#lib/utils/hardened-images.js';

	let { info }: { info: HardenedImageInfo } = $props();

	const display = $derived(hardenedImageDisplay(info));
</script>

<ArcaneTooltip.Root>
	<ArcaneTooltip.Trigger>
		<Badge variant={display.variant} aria-label={m.docker_hardened_image()}>
			<display.icon class="shrink-0" />
		</Badge>
	</ArcaneTooltip.Trigger>
	<ArcaneTooltip.Content>{m.docker_hardened_image()}</ArcaneTooltip.Content>
</ArcaneTooltip.Root>
