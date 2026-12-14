<script lang="ts">
	import { onMount, untrack, type Snippet } from 'svelte';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import type {
		CodeLanguage,
		CodeValidationMode,
		DiagnosticSummary,
		EditorContext
	} from '#lib/components/code-editor/analysis/types.js';
	import { getEditorStatusHost, hasEditorStatusHost } from '#lib/components/code-editor/status-context.js';
	import MarkdownContent from '#lib/components/markdown-content.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import * as Card from '#lib/components/ui/card/index.js';
	import { IsMobile } from '#lib/hooks/is-mobile.svelte.js';
	import { AlertIcon, CodeIcon, EyeOnIcon, FileTextIcon, SearchIcon, ArrowsUpDownIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		title,
		open = $bindable(true),
		language,
		validationMode,
		value = $bindable(''),
		error,
		autoHeight = false,
		readOnly = false,
		hasErrors = $bindable(false),
		validationReady = $bindable(false),
		diagnosticSummary = $bindable({
			errors: 0,
			warnings: 0,
			infos: 0,
			hints: 0,
			schemaStatus: 'unavailable',
			schemaMessage: undefined,
			cursorLine: 1,
			cursorCol: 1,
			validationReady: false
		} as DiagnosticSummary),
		fileId,
		originalValue,
		enableDiff = false,
		editorContext,
		outlineOpen = $bindable(false),
		diffOpen = $bindable(false),
		commandPaletteOpen = $bindable(false),
		variant = 'card',
		toolbarActions,
		gitEditUrl
	}: {
		title: string;
		open?: boolean;
		language: CodeLanguage;
		validationMode?: CodeValidationMode;
		value?: string;
		error?: string;
		autoHeight?: boolean;
		readOnly?: boolean;
		hasErrors?: boolean;
		validationReady?: boolean;
		diagnosticSummary?: DiagnosticSummary;
		fileId?: string;
		originalValue?: string;
		enableDiff?: boolean;
		editorContext?: EditorContext;
		outlineOpen?: boolean;
		diffOpen?: boolean;
		commandPaletteOpen?: boolean;
		variant?: 'card' | 'plain';
		toolbarActions?: Snippet;
		gitEditUrl?: string | null;
	} = $props();

	// Physical viewport only: auto height is about screen space, not the layout preference.
	const isMobile = new IsMobile({ honorLayoutMode: false });
	const effectiveAutoHeight = $derived(autoHeight || isMobile.current);
	const editUrl = $derived(readOnly && !(enableDiff && diffOpen) && gitEditUrl ? gitEditUrl : null);

	let markdownChoice = $state<{ file: string; view: string } | null>(null);
	const isMarkdown = $derived(language === 'markdown');
	const openedEmpty = $derived.by(() => {
		void title;
		return untrack(() => !value);
	});
	const markdownView = $derived.by(() => {
		if (markdownChoice?.file === title) return markdownChoice.view;
		return openedEmpty ? 'raw' : 'preview';
	});
	const showMarkdownPreview = $derived(
		isMarkdown && markdownView === 'preview' && !outlineOpen && !diffOpen && !commandPaletteOpen
	);
	const statusHost = hasEditorStatusHost() ? getEditorStatusHost() : null;

	onMount(() => {
		if (!statusHost || variant !== 'plain') return;
		statusHost.actions = markdownViewToggle;
		return () => {
			if (statusHost.actions === markdownViewToggle) statusHost.actions = null;
		};
	});

	function selectMarkdownView(view: string) {
		markdownChoice = { file: title, view };
		if (view !== 'preview') return;
		outlineOpen = false;
		diffOpen = false;
		commandPaletteOpen = false;
	}

	function setCommandPaletteOpen(next: boolean) {
		if (isMarkdown && (next || commandPaletteOpen)) {
			markdownChoice = { file: title, view: 'raw' };
		}
		commandPaletteOpen = next;
	}

	// CodeMirror's gutters, search panel and tooltips share this wrapper.
	function isEditorText(target: EventTarget | null): boolean {
		return target instanceof Element && !!target.closest('.cm-content');
	}

	function handleEditorClick(event: MouseEvent) {
		if (!editUrl || !isEditorText(event.target)) return;
		if (!window.getSelection()?.isCollapsed) return;
		window.open(editUrl, '_blank', 'noopener,noreferrer');
	}

	function handleEditorKeydown(event: KeyboardEvent) {
		if (!editUrl || event.key !== 'Enter') return;
		if (event.target !== event.currentTarget && !isEditorText(event.target)) return;
		event.preventDefault();
		window.open(editUrl, '_blank', 'noopener,noreferrer');
	}
</script>

{#snippet markdownViewToggle()}
	{#if isMarkdown}
		<ArcaneButton
			action="base"
			tone={showMarkdownPreview ? 'outline-primary' : 'ghost'}
			size="icon"
			class={variant === 'plain' ? 'size-6 pointer-coarse:min-h-touch-target pointer-coarse:min-w-touch-target' : undefined}
			showLabel={false}
			icon={EyeOnIcon}
			customLabel={m.preview()}
			aria-pressed={showMarkdownPreview}
			onclick={() => selectMarkdownView(showMarkdownPreview ? 'raw' : 'preview')}
		/>
	{/if}
{/snippet}

{#snippet markdownPreview()}
	<div class="{effectiveAutoHeight ? '' : 'relative flex-1'} min-h-0 w-full min-w-0">
		<div class="{effectiveAutoHeight ? '' : 'absolute inset-0 overflow-y-auto'} px-4 py-3">
			{#if editUrl}
				<a
					href={editUrl}
					target="_blank"
					rel="noopener noreferrer"
					class="mb-3 inline-block text-sm text-primary hover:underline"
				>
					{m.git_edit_file_in_repository()}
				</a>
			{/if}
			<MarkdownContent markdown={value} class="max-w-4xl" />
		</div>
	</div>
{/snippet}

{#snippet panelBody()}
	{#if showMarkdownPreview}
		{@render markdownPreview()}
	{/if}
	{#if !showMarkdownPreview || !readOnly}
		{@render editorBody()}
	{/if}
{/snippet}

{#snippet editorBody()}
	<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
	<div
		class={[
			'min-h-0 w-full min-w-0',
			!effectiveAutoHeight && 'relative flex-1',
			editUrl && 'cursor-pointer',
			showMarkdownPreview && 'hidden'
		]}
		role={editUrl ? 'link' : undefined}
		tabindex={editUrl ? 0 : undefined}
		title={editUrl ? m.git_edit_file_in_repository() : undefined}
		onclick={handleEditorClick}
		onkeydown={handleEditorKeydown}
	>
		<div class={effectiveAutoHeight ? '' : 'absolute inset-0'}>
			<svelte:boundary>
				{#await import('#lib/components/code-editor/editor.svelte')}
					<p class="p-4 text-sm text-muted-foreground">{m.common_loading()}</p>
				{:then { default: CodeEditor }}
					<CodeEditor
						aria-label={title}
						bind:value
						{language}
						{validationMode}
						fontSize="13px"
						autoHeight={effectiveAutoHeight}
						{readOnly}
						bind:hasErrors
						bind:validationReady
						bind:diagnosticSummary
						{fileId}
						{originalValue}
						{enableDiff}
						{editorContext}
						bind:outlineOpen
						bind:diffOpen
						bind:commandPaletteOpen={() => commandPaletteOpen, setCommandPaletteOpen}
					/>
				{:catch}
					<p class="p-4 text-sm text-destructive">{m.code_editor_load_failed()}</p>
				{/await}

				{#snippet failed(_renderError: unknown, reset: () => void)}
					<div class="p-4">
						<Alert.Root variant="destructive" icon={AlertIcon} heading={m.error_generic()}>
							<div class="mt-3">
								<ArcaneButton action="refresh" customLabel={m.common_retry()} onclick={reset} />
							</div>
						</Alert.Root>
					</div>
				{/snippet}
			</svelte:boundary>
		</div>
	</div>
	{#if error && !showMarkdownPreview}
		<p class="px-4 py-2 text-xs text-destructive">{error}</p>
	{/if}
{/snippet}

{#if variant === 'plain'}
	<div class="relative z-(--arcane-z-content) flex min-h-0 {effectiveAutoHeight ? '' : 'flex-1'} flex-col" data-open={open}>
		{#if isMarkdown && !statusHost}
			<div class="flex shrink-0 justify-end px-2 pb-1">
				{@render markdownViewToggle()}
			</div>
		{/if}
		{@render panelBody()}
	</div>
{:else}
	<Card.Root class="flex {effectiveAutoHeight ? '' : 'flex-1'} min-h-0 flex-col overflow-hidden" data-open={open}>
		<Card.Header icon={CodeIcon} class="flex-shrink-0">
			<Card.Title>
				<h2>{title}</h2>
			</Card.Title>
			<Card.Action>
				<div class="flex items-center gap-1 pt-1">
					{@render markdownViewToggle()}
					{@render toolbarActions?.()}
					<ArcaneButton
						action="base"
						tone={outlineOpen ? 'outline-primary' : 'ghost'}
						size="icon"
						showLabel={false}
						icon={FileTextIcon}
						customLabel={m.compose_editor_toggle_outline()}
						aria-pressed={outlineOpen}
						onclick={() => (outlineOpen = !outlineOpen)}
					/>
					{#if enableDiff && originalValue !== undefined}
						<ArcaneButton
							action="base"
							tone={diffOpen ? 'outline-primary' : 'ghost'}
							size="icon"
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
						showLabel={false}
						icon={SearchIcon}
						customLabel={m.compose_editor_command_palette()}
						onclick={() => setCommandPaletteOpen(true)}
					/>
				</div>
			</Card.Action>
		</Card.Header>
		<div class="relative z-(--arcane-z-content) flex min-h-0 {effectiveAutoHeight ? '' : 'flex-1'} flex-col overflow-visible">
			{@render panelBody()}
		</div>
	</Card.Root>
{/if}
