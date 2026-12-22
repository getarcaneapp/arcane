<script lang="ts">
	import { refreshAll } from '$app/navigation';

	import TemplateSelectionDialog from '#lib/components/dialogs/template-selection-dialog.svelte';
	import type { Template } from '#lib/types/template.js';
	import type { ConvertedDockerRun } from '#lib/utils/compose-flow.js';

	import DockerRunConverterDialog from './docker-run-converter-dialog.svelte';

	interface Props {
		converterOpen: boolean;
		templateOpen: boolean;
		converting: boolean;
		environmentId: string;
		templates?: Template[];
		handlers: {
			handleDockerRunConverted: (data: ConvertedDockerRun) => void;
			handleTemplateSelect: (template: Template) => void;
		};
	}

	let {
		converterOpen = $bindable(),
		templateOpen = $bindable(),
		converting = $bindable(),
		environmentId,
		templates = [],
		handlers
	}: Props = $props();
</script>

<DockerRunConverterDialog
	bind:open={converterOpen}
	{environmentId}
	bind:converting
	onConverted={handlers.handleDockerRunConverted}
/>

<TemplateSelectionDialog
	bind:open={templateOpen}
	{templates}
	onSelect={handlers.handleTemplateSelect}
	onDownloadSuccess={refreshAll}
/>
