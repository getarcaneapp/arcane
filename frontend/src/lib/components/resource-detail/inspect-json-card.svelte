<script lang="ts">
	import type { Snippet } from 'svelte';

	import * as Card from '#lib/components/ui/card/index.js';
	import * as CodeBlock from '#lib/components/ui/code-block/index.js';
	import { CopyButton } from '#lib/components/ui/copy-button/index.js';
	import { useHighlightedCode } from '#lib/hooks/use-highlighted-code.svelte.js';
	import { CodeIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		description: string;
		json: string;
		actions?: Snippet;
	}

	let { description, json, actions }: Props = $props();

	const jsonLines = useHighlightedCode(
		() => json,
		() => 'json'
	);
</script>

<Card.Root>
	<Card.Header icon={CodeIcon} class="flex-wrap">
		<div class="flex min-w-0 flex-1 basis-32 flex-col space-y-1.5">
			<Card.Title>
				<h2>{m.containers_inspect_title()}</h2>
			</Card.Title>
			<Card.Description>{description}</Card.Description>
		</div>
		<div class="ml-auto flex gap-2">
			{@render actions?.()}
			<CopyButton text={json} variant="outline" size="default">
				{m.common_copy_json()}
			</CopyButton>
		</div>
	</Card.Header>
	<CodeBlock.Root size="sm" variant="ghost">
		<CodeBlock.Content>
			{#each jsonLines.current as line, index (index)}
				<CodeBlock.Line code={line} />
			{/each}
		</CodeBlock.Content>
	</CodeBlock.Root>
</Card.Root>
