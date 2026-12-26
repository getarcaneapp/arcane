<script lang="ts">
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { FormInput } from '#lib/types/ui/form.js';

	let { input = $bindable() }: { input: FormInput<string> } = $props();
</script>

<div class="space-y-2">
	<Label for="remote-context-url">{m.git_repository_url()}</Label>
	<Input
		id="remote-context-url"
		bind:value={input.value}
		placeholder={m.build_remote_git_context_placeholder()}
		spellcheck="false"
		autocomplete="off"
		aria-invalid={!!input.error}
		aria-describedby={input.error ? 'remote-context-error' : undefined}
	/>
	{#if input.error}
		<p id="remote-context-error" class="text-xs font-medium text-destructive">{input.error}</p>
	{/if}
	<p class="text-xs text-muted-foreground">{m.build_remote_git_context_description()}</p>
	<p class="text-xs text-muted-foreground">{m.git_build_rebuild_description()}</p>
</div>
