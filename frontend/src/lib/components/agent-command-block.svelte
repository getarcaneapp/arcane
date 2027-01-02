<script lang="ts">
	import * as CodeBlock from '@getarcaneapp/ui/code-block';
	import { CopyButton } from '@getarcaneapp/ui/copy-button';

	import type { HighlightedLine } from '#lib/highlighter.js';
	import { useHighlightedCode } from '#lib/hooks/use-highlighted-code.svelte.js';

	interface Props {
		dockerRunLabel: string;
		dockerRun: string;
		dockerComposeLabel: string;
		dockerCompose: string;
		installCommandLabel?: string;
		installCommand?: string;
		preClass?: string;
	}

	let {
		dockerRunLabel,
		dockerRun,
		dockerComposeLabel,
		dockerCompose,
		installCommandLabel = '',
		installCommand = '',
		preClass = ''
	}: Props = $props();

	const dockerRunLines = useHighlightedCode(
		() => dockerRun,
		() => 'shell'
	);
	const dockerComposeLines = useHighlightedCode(
		() => dockerCompose,
		() => 'yaml'
	);
	const installCommandLines = useHighlightedCode(
		() => installCommand,
		() => 'shell'
	);
</script>

{#snippet commandBlock(label: string, text: string, lines: HighlightedLine[])}
	<CodeBlock.Root size="sm">
		<CodeBlock.Header>
			<CodeBlock.Title>{label}</CodeBlock.Title>
			<CodeBlock.Actions>
				<CopyButton {text} size="icon" class="size-7" />
			</CodeBlock.Actions>
		</CodeBlock.Header>
		<CodeBlock.Content class={preClass}>
			{#each lines as line, index (index)}
				<CodeBlock.Line code={line} />
			{/each}
		</CodeBlock.Content>
	</CodeBlock.Root>
{/snippet}

{@render commandBlock(dockerRunLabel, dockerRun, dockerRunLines.current)}
{@render commandBlock(dockerComposeLabel, dockerCompose, dockerComposeLines.current)}
{#if installCommand}
	{@render commandBlock(installCommandLabel, installCommand, installCommandLines.current)}
{/if}
