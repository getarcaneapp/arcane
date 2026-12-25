<script lang="ts" module>
	import { WorkspaceDraftState } from '#lib/components/workspace-editor/workspace-draft-state.svelte.js';
	import type { QuadletFile } from '#lib/types/podman.js';
	import {
		planWorkspaceFileCreate,
		planWorkspaceFileMove,
		planWorkspaceFileRename
	} from '#lib/utils/workspace-files.js';

	export function createQuadletWorkspace(files: QuadletFile[] = []): WorkspaceDraftState {
		return new WorkspaceDraftState({
			initialFiles: files.map((file) => ({ relativePath: file.name, isDirectory: false })),
			initialContents: Object.fromEntries(files.map((file) => [file.name, file.content])),
			initialOpenTabs: ['main'],
			initialSelection: 'main',
			fallbackTab: 'main',
			pendingEntries: false,
			allowBinary: false,
			isFixedTab: (key) => key === 'main',
			planCreate: planWorkspaceFileCreate,
			planRename: planWorkspaceFileRename,
			planMove: planWorkspaceFileMove
		});
	}

	export function quadletWorkspaceFiles(workspace: WorkspaceDraftState): QuadletFile[] {
		return workspace.files
			.filter((file) => !file.isDirectory)
			.map((file) => ({ name: file.relativePath, content: workspace.contents[file.relativePath] ?? '' }));
	}
</script>

<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { analyzeQuadlet } from '#lib/components/code-editor/analysis/quadlet.js';
	import CodePanel from '#lib/components/code-panel.svelte';
	import EditorTabStrip from '#lib/components/editor-tab-strip.svelte';
	import ResizableSplit from '#lib/components/resizable-split.svelte';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import WorkspaceFileTreePanel from '#lib/components/workspace-file-tree-panel.svelte';
	import { useEnvironmentSettings } from '#lib/hooks/use-environment-settings.svelte.js';
	import { m } from '#lib/paraglide/messages.js';
	import { quadletResourcesQuery } from '#lib/query/podman.js';
	import { podmanService } from '#lib/services/podman-service.js';
	import { PODMAN_QUADLET_TYPES, type QuadletPreview } from '#lib/types/podman.js';
	import { cn } from '#lib/utils.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { composeTreeSplitProps } from '#lib/utils/compose-flow.js';
	import { tryCatch } from '#lib/utils/try-catch.js';
	import {
		validateWorkspaceFileName,
		workspaceFileBasename,
		workspaceFileLanguage
	} from '#lib/utils/workspace-files.js';

	let {
		workspace,
		mainFileName,
		analysis,
		content = $bindable(''),
		fileId,
		environmentId,
		version,
		originalValue,
		disabled = false,
		readOnly = false,
		class: className
	}: {
		workspace: WorkspaceDraftState;
		mainFileName: string;
		analysis: ReturnType<typeof analyzeQuadlet>;
		content?: string;
		fileId: string;
		environmentId: string;
		version?: string;
		originalValue?: string;
		disabled?: boolean;
		readOnly?: boolean;
		class?: string;
	} = $props();

	const environmentSettings = useEnvironmentSettings(() => environmentId);
	const maxFileSizeMb = $derived(environmentSettings.current?.values.projectWorkspaceMaxFileSizeMb ?? 10);
	const editable = $derived(!disabled && !readOnly);
	const activeTab = $derived(workspace.activeTab);
	const leadingRows = $derived([{ key: 'main', label: mainFileName, iconClass: 'text-info', locked: true }]);
	const tabs = $derived(
		workspace.validOpenTabs.map((key) => ({
			key,
			label: key === 'main' ? mainFileName : workspaceFileBasename(key.slice(5)),
			title: key === 'main' ? mainFileName : key.slice(5),
			iconClass: key === 'main' ? 'text-info' : 'text-muted-foreground',
			pending: false
		}))
	);

	const resources = createQuery(() => ({
		...quadletResourcesQuery(environmentId),
		enabled: !readOnly && !!environmentId
	}));
	const activeName = $derived(activeTab === 'main' ? mainFileName : activeTab.slice(5));
	const type = $derived(PODMAN_QUADLET_TYPES.find((t) => activeName.endsWith(`.${t}`)));
	const activeAnalysis = $derived.by(() => {
		if (activeTab === 'main') return analysis;
		if (type) return analyzeQuadlet(workspace.contents[activeName] ?? '', type);
	});
	const editorContext = $derived({
		quadlet:
			type && activeAnalysis
				? {
						type,
						analysis: activeAnalysis,
						version: version ?? m.common_unknown(),
						files: [
							mainFileName,
							...workspace.files.filter((file) => !file.isDirectory).map((file) => file.relativePath),
							...(resources.data?.files ?? [])
						].filter((name) => name !== activeName),
						resources: resources.data?.resources ?? {}
					}
				: undefined
	});
	const problems = $derived(activeAnalysis?.diagnostics ?? []);
	let diffOpen = $state(false);
	let previewOpen = $state(false);
	let preview = $state.raw<QuadletPreview>();
	let previewError = $state('');
	let checking = $state(false);
	async function validate() {
		checking = true;
		previewOpen = true;
		preview = undefined;
		previewError = '';
		const result = await tryCatch(
			podmanService.previewQuadlet(
				{ name: mainFileName, content, extraFiles: quadletWorkspaceFiles(workspace) },
				environmentId,
				originalValue === undefined ? 'create' : 'update'
			)
		);
		checking = false;
		if (result.error) previewError = extractApiErrorMessage(result.error);
		else preview = result.data;
	}
	let treeWidth = $state<number | null>(null);
</script>

<div class={cn('flex min-h-0 flex-1 flex-col', className)}>
	{#if !readOnly}
		<div class="mb-2 flex flex-wrap items-center gap-2">
			<ArcaneButton
				action="base"
				tone="outline"
				customLabel={m.validate()}
				onclick={validate}
				loading={checking}
				disabled={!editable || checking || !content.trim()}
			/>
			{#if originalValue !== undefined && activeTab === 'main'}
				<ArcaneButton
					action="base"
					tone="ghost"
					customLabel={diffOpen ? m.hide_diff() : m.show_diff()}
					onclick={() => (diffOpen = !diffOpen)}
				/>
			{/if}
			{#if resources.isError}
				<span class="text-xs text-destructive">
					{m.resource_suggestions_unavailable()}: {extractApiErrorMessage(resources.error)}
				</span>
			{/if}
			{#if !resources.data && resources.isFetching}
				<span role="status" class="text-xs text-muted-foreground">
					{m.common_loading()}
				</span>
			{/if}
			<span class="ml-auto text-xs text-muted-foreground" title={m.local_checks_hint()}>{m.podman()} {version}</span>
		</div>
		{#if problems.length}
			<details class="mb-2 max-h-32 overflow-auto rounded-md border px-3 py-2 text-xs" open>
				<summary class="cursor-pointer font-medium">{m.problems()} ({problems.length})</summary>
				{#each problems as problem (problem.from + problem.message)}
					<p class={['mt-1', { 'text-destructive': problem.severity === 'error' }]}>
						{problem.message}
						{#if problem.actions?.[0]}<span class="font-medium">{problem.actions[0].name}</span>{/if}
					</p>
				{/each}
			</details>
		{/if}
	{/if}
	<ResizableSplit
		class="min-h-0 flex-1"
		{...composeTreeSplitProps}
		bind:size={treeWidth}
		ariaLabel={m.compose_editor_resize_files_panel()}
		persistKey="arcane.podman.quadlet.split"
	>
		{#snippet first()}
			<WorkspaceFileTreePanel
				{leadingRows}
				entries={workspace.entries}
				selectedFile={workspace.selectedKey}
				disabled={!editable}
				onSelect={workspace.openTab}
				onCreateFile={editable ? workspace.createFile : undefined}
				onUpload={editable ? (parentPath, files) => workspace.uploadFile(parentPath, files, maxFileSizeMb) : undefined}
				validateName={(name) => validateWorkspaceFileName(name)}
				onRename={editable ? workspace.rename : undefined}
				onDelete={editable ? workspace.remove : undefined}
			/>
		{/snippet}

		{#snippet second()}
			<EditorTabStrip {tabs} activeKey={activeTab} onSelect={workspace.openTab} onClose={workspace.closeTab}>
				{#key `${activeTab}:${type}`}
					<CodePanel
						variant="plain"
						open={true}
						title={activeName}
						language={workspaceFileLanguage(activeName)}
						validationMode={type ? 'quadlet' : 'none'}
						{editorContext}
						{originalValue}
						enableDiff={activeTab === 'main' && originalValue !== undefined}
						bind:diffOpen
						bind:value={
							() => (activeTab === 'main' ? content : (workspace.contents[activeName] ?? '')),
							(value) => {
								if (activeTab === 'main') content = value;
								else workspace.contents[activeName] = value;
							}
						}
						readOnly={!editable}
						fileId={`${fileId}:${activeTab}`}
					/>
				{/key}
			</EditorTabStrip>
		{/snippet}
	</ResizableSplit>
</div>

<ResponsiveDialog
	bind:open={previewOpen}
	title={m.generator_preview()}
	description={m.generator_preview_description()}
	contentClass="sm:max-w-4xl"
>
	{#if checking}
		<p role="status">{m.common_loading()}</p>
	{:else if previewError}
		<p role="alert" class="text-sm text-destructive">{previewError}</p>
	{:else if preview}
		<div class="max-h-128 space-y-3 overflow-auto">
			<p role="status" class={['text-sm font-medium', { 'text-destructive': !preview.valid }]}>
				{preview.valid ? m.generator_passed() : m.generator_failed()}
			</p>
			{#if preview.diagnostics}
				<pre class="rounded-md bg-muted p-3 text-xs whitespace-pre-wrap">{preview.diagnostics}</pre>
			{/if}
			{#if preview.generated}
				<h3 class="font-medium">{m.generated_service()}</h3>
				<pre class="overflow-auto rounded-md bg-muted p-3 text-xs">{preview.generated}</pre>
			{/if}
		</div>
	{/if}
</ResponsiveDialog>
