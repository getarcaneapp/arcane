<script lang="ts">
	import type { Snippet } from 'svelte';

	import { m } from '#lib/paraglide/messages.js';

	import SettingsSidebar, { sidebarItem } from './settings-sidebar.svelte';

	interface Panel {
		title: string;
		content: Snippet;
		available?: boolean;
		summary?: string;
	}
	let { panels }: { panels: Panel[] } = $props();
	let selected = $state(0);
	const active = $derived(
		panels[selected]?.available === false ? panels.findIndex((panel) => panel.available !== false) : selected
	);
	const uid = $props.id();
</script>

<div class="flex w-full min-w-0 flex-col gap-4 xl:flex-row xl:items-start xl:gap-6">
	<SettingsSidebar label={m.settings()}>
		{#each panels as panel, i (panel.content)}
			{#if panel.available !== false}
				<button
					type="button"
					class={sidebarItem}
					aria-current={active === i ? 'location' : undefined}
					aria-controls="{uid}-{i}"
					onclick={() => (selected = i)}
				>
					<span class="text-sm font-semibold">{panel.title}</span>
					{#if panel.summary}
						<span class="max-w-full truncate text-xs text-muted-foreground">{panel.summary}</span>
					{/if}
				</button>
			{/if}
		{/each}
	</SettingsSidebar>
	<div class="min-w-0 space-y-4 xl:flex-1">
		{#each panels as panel, i (panel.content)}
			{#if panel.available !== false}
				<div
					id="{uid}-{i}"
					class={active !== i ? 'hidden has-[[aria-invalid=true]]:block' : '[&_[data-section-title]]:sr-only'}
				>
					{@render panel.content()}
				</div>
			{/if}
		{/each}
	</div>
</div>
