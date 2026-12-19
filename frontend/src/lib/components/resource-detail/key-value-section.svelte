<script lang="ts">
	import type { IconType } from '#lib/icons/index.js';

	import DetailSection from './detail-section.svelte';
	import KeyValueCard from './key-value-card.svelte';
	import KeyValueGrid from './key-value-grid.svelte';

	interface Props {
		title: string;
		icon?: IconType;
		entries: { label: string; value: string }[];
		valueTitle?: string;
	}

	let { title, icon, entries, valueTitle }: Props = $props();
</script>

<DetailSection {title} {icon}>
	<KeyValueGrid>
		{#each entries as entry (entry.label)}
			<KeyValueCard label={entry.label} {valueTitle}>{entry.value}</KeyValueCard>
		{/each}
	</KeyValueGrid>
</DetailSection>
