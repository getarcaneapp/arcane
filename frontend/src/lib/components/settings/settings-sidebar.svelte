<script lang="ts" module>
	export const sidebarItem =
		'flex min-w-0 flex-col gap-1 border-l-2 border-transparent px-3 py-2 text-left wrap-break-word hover:bg-muted/50 aria-[current=location]:border-primary aria-[current=location]:bg-primary/10 xl:px-4 xl:py-3';
</script>

<script lang="ts">
	import type { Snippet } from 'svelte';

	import SettingsSection from './settings-section.svelte';
	let { label, children }: { label: string; children: Snippet } = $props();
</script>

<SettingsSection class="xl:w-72 xl:shrink-0 2xl:w-80">
	<nav aria-label={label} class="grid grid-cols-2 md:grid-cols-3 xl:grid-cols-1">{@render children()}</nav>
</SettingsSection>
