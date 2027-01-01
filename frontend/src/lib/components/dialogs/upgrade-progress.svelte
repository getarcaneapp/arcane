<script lang="ts">
	import type { UpgradeJobResult } from '@getarcaneapp/types';
	import { cn } from '@getarcaneapp/ui/utils';

	import { upgradeStatusDisplay } from './upgrade-job';

	let { result, color, class: className }: { result: UpgradeJobResult; color?: string; class?: string } = $props();

	const percent = $derived.by(() => {
		if (result.status === 'pending') return 0;
		if (result.status === 'updating') return result.percent;
		return result.status === 'failed' ? result.percent || 100 : 100;
	});
	const colored = $derived(
		!!color && (result.status === 'updating' || result.status === 'updated' || result.status === 'up_to_date')
	);
</script>

<span class={cn('track block overflow-hidden rounded-full bg-foreground/10', className)} aria-hidden="true">
	<span
		class={cn(
			'block h-full w-(--upgrade-percent) rounded-full transition-all',
			colored ? 'bg-(--upgrade-color)' : upgradeStatusDisplay[result.status].bar
		)}
		style:--upgrade-percent="{percent}%"
		style:--upgrade-color={color}
	></span>
</span>

<style>
	.track {
		height: 6px;
	}
</style>
