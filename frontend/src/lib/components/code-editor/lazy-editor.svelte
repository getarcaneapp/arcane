<script lang="ts">
	import type { ComponentProps } from 'svelte';

	import { m } from '#lib/paraglide/messages.js';

	import { createDefaultSummary } from './editor-constants';
	import type CodeEditor from './editor.svelte';

	type Props = ComponentProps<typeof CodeEditor>;

	let {
		value = $bindable(''),
		hasErrors = $bindable(false),
		validationReady = $bindable(false),
		diagnosticSummary = $bindable(createDefaultSummary()),
		outlineOpen = $bindable(false),
		diffOpen = $bindable(false),
		commandPaletteOpen = $bindable(false),
		...restProps
	}: Props = $props();
</script>

{#await import('./editor.svelte')}
	<p class="p-4 text-sm text-muted-foreground">{m.common_loading()}</p>
{:then { default: Editor }}
	<Editor
		bind:value
		bind:hasErrors
		bind:validationReady
		bind:diagnosticSummary
		bind:outlineOpen
		bind:diffOpen
		bind:commandPaletteOpen
		{...restProps}
	/>
{:catch}
	<p class="p-4 text-sm text-destructive">{m.code_editor_load_failed()}</p>
{/await}
