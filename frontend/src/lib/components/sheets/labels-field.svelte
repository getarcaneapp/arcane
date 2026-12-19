<script lang="ts">
	import KeyValueEditor, { type KeyValueRow } from '#lib/components/form/key-value-editor.svelte';
	import { Label } from '#lib/components/ui/label/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		rows = $bindable([]),
		resource,
		disabled = false
	}: {
		rows?: KeyValueRow[];
		resource: string;
		disabled?: boolean;
	} = $props();
</script>

<div class="space-y-2.5">
	<div>
		<Label>{m.common_labels()}</Label>
		<p class="mt-0.5 text-xs text-muted-foreground">{m.common_labels_description({ resource })}</p>
	</div>
	<KeyValueEditor
		bind:rows
		keyPlaceholder={m.swarm_secrets_label_key_placeholder()}
		valuePlaceholder={m.swarm_secrets_label_value_placeholder()}
		addLabel={m.add_label()}
		{disabled}
	/>
</div>
