<script lang="ts">
	import KeyValueEditor, { type KeyValueRow } from '#lib/components/form/key-value-editor.svelte';
	import * as Accordion from '#lib/components/ui/accordion/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		rows = $bindable([]),
		keyPlaceholder,
		valuePlaceholder,
		disabled = false,
		class: className
	}: {
		rows?: KeyValueRow[];
		keyPlaceholder: string;
		valuePlaceholder?: string;
		disabled?: boolean;
		class?: string;
	} = $props();
</script>

<Accordion.Item value="labels">
	<Accordion.Trigger>{m.common_labels()}</Accordion.Trigger>
	<Accordion.Content>
		<div class={className}>
			<KeyValueEditor bind:rows {keyPlaceholder} {valuePlaceholder} addLabel={m.add_label()} {disabled} />
		</div>
	</Accordion.Content>
</Accordion.Item>
