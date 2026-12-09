<script lang="ts">
	import type { BackupStorageMetrics } from '#lib/utils/backups.js';

	interface Props {
		segments: Pick<BackupStorageMetrics, 'totalBytes' | 'storedBytes' | 'compressionBytes' | 'deduplicationBytes'>;
		size?: 'default' | 'slim';
	}

	let { segments, size = 'default' }: Props = $props();

	const bars = $derived.by(() => {
		if (segments.totalBytes <= 0) return [];
		return [
			{ key: 'stored', bytes: segments.storedBytes, class: 'bg-primary' },
			{ key: 'compression', bytes: segments.compressionBytes, class: 'bg-saved-hatch' },
			{ key: 'deduplication', bytes: segments.deduplicationBytes, class: 'bg-deduplicated-hatch' }
		]
			.filter((segment) => segment.bytes > 0)
			.map((segment) => ({ ...segment, share: Math.max((segment.bytes / segments.totalBytes) * 100, 2) }));
	});
</script>

<div
	class={['flex w-full overflow-hidden rounded-full bg-muted', size === 'slim' ? 'h-1.5 gap-px' : 'h-3 gap-0.5']}
	aria-hidden="true"
>
	{#each bars as bar (bar.key)}
		<span class={['h-full grow-(--share) basis-0', bar.class]} style:--share={bar.share}></span>
	{/each}
</div>
