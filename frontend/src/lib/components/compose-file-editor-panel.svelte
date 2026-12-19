<script lang="ts">
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { ArrowsUpDownIcon, FileTextIcon, SearchIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		outlineOpen: boolean;
		showDiff?: boolean;
		diffOpen?: boolean;
		commandPaletteOpen: boolean;
		buttonClass?: string;
	}

	let {
		outlineOpen = $bindable(),
		showDiff = true,
		diffOpen = $bindable(false),
		commandPaletteOpen = $bindable(),
		buttonClass = 'size-6'
	}: Props = $props();
</script>

<ArcaneButton
	action="base"
	tone={outlineOpen ? 'outline-primary' : 'ghost'}
	size="icon"
	class={buttonClass}
	showLabel={false}
	icon={FileTextIcon}
	customLabel={m.compose_editor_toggle_outline()}
	aria-pressed={outlineOpen}
	onclick={() => (outlineOpen = !outlineOpen)}
/>
{#if showDiff}
	<ArcaneButton
		action="base"
		tone={diffOpen ? 'outline-primary' : 'ghost'}
		size="icon"
		class={buttonClass}
		showLabel={false}
		icon={ArrowsUpDownIcon}
		customLabel={m.compose_editor_toggle_diff()}
		aria-pressed={diffOpen}
		onclick={() => (diffOpen = !diffOpen)}
	/>
{/if}
<ArcaneButton
	action="base"
	tone="ghost"
	size="icon"
	class={buttonClass}
	showLabel={false}
	icon={SearchIcon}
	customLabel={m.compose_editor_command_palette()}
	onclick={() => (commandPaletteOpen = true)}
/>
