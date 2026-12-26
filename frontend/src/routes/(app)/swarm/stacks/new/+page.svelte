<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import type { ResolvedPathname } from '$app/types';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import CodePanel from '#lib/components/code-panel.svelte';
	import ComposeCreateMenu from '#lib/components/compose-create-menu.svelte';
	import ComposeFileEditorPanel from '#lib/components/compose-file-editor-panel.svelte';
	import ComposeCreateDialogs from '#lib/components/compose/compose-create-dialogs.svelte';
	import TemplateLoadNotices from '#lib/components/compose/template-load-notices.svelte';
	import EditorTabStrip from '#lib/components/editor-tab-strip.svelte';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import ResizableSplit from '#lib/components/resizable-split.svelte';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { WorkspaceDraftState } from '#lib/components/workspace-editor/workspace-draft-state.svelte.js';
	import WorkspaceFileTreePanel from '#lib/components/workspace-file-tree-panel.svelte';
	import { useEnvironmentSettings } from '#lib/hooks/use-environment-settings.svelte.js';
	import { useUnsavedChangesGuard } from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
	import { ArrowLeftIcon, CreateFileIcon, TrashIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { swarmService } from '#lib/services/swarm-service.js';
	import type { SwarmSyncFile } from '#lib/types/swarm.js';
	import type { SwarmStackSourceUpdate, SwarmStackSourceWritable } from '#lib/types/ui/swarm.js';
	import {
		composeWorkspaceTabs,
		createComposeEditorSchema,
		createComposeTemplateDialogFlow,
		submitComposeResourceForm,
		templateNameSlug
	} from '#lib/utils/compose-flow.js';
	import { environmentHref } from '#lib/utils/environments.js';
	import { changedFields } from '#lib/utils/payload.js';
	import { preventDefault, createForm } from '#lib/utils/settings.svelte.js';
	import { globalVariablesToMap, templateLoadNotices } from '#lib/utils/template-load.js';
	import {
		planWorkspaceFileCreate,
		planWorkspaceFileMove,
		planWorkspaceFileRename,
		validateWorkspaceFileName,
		workspaceFileLanguage
	} from '#lib/utils/workspace-files.js';

	import EditableName from '../../../projects/components/editable-name.svelte';

	let { data } = $props();

	const queryClient = useQueryClient();
	let destinationId = $state(untrack(() => data.envId));
	const destinationSettings = useEnvironmentSettings(() => destinationId);
	const workspaceMaxFileSizeMb = $derived(destinationSettings.current?.values.projectWorkspaceMaxFileSizeMb ?? 10);

	const ui = $state({
		saving: false,
		converting: false,
		creatingTemplate: false,
		showTemplateDialog: false,
		showConverterDialog: false,
		isLoadingTemplateContent: false
	});
	const isEditMode = $derived(data.isEditMode === true);

	const formSchema = createComposeEditorSchema(m.common_name_required());

	function getInitialName() {
		if (data.sourceStackName) {
			return data.sourceStackName;
		}
		if (data.selectedTemplate) {
			return templateNameSlug(data.selectedTemplate.name);
		}
		return '';
	}

	function getInitialFormData() {
		return {
			name: getInitialName(),
			composeContent: data.defaultTemplate || '',
			envContent: data.envTemplate || ''
		};
	}

	const initialName = $derived(getInitialName());
	const backHref = $derived(
		isEditMode ? environmentHref(`/swarm/stacks/${encodeURIComponent(initialName)}`, destinationId) : '/swarm/stacks'
	);
	const submitLabel = $derived(isEditMode ? m.common_save() : m.common_create_button({ resource: m.swarm_stack() }));
	const submitLoadingLabel = $derived(isEditMode ? m.common_saving() : m.common_action_creating());

	const initialFormData = untrack(getInitialFormData);
	const form = createForm(formSchema, initialFormData);
	let inputs = $derived(form.inputs);

	let composeOpen = $state(true);
	let envOpen = $state(true);
	let envActive = $state(untrack(() => (data.envTemplate || '').trim().length > 0));
	let nameInputRef = $state<HTMLInputElement | null>(null);
	let overrideContent = $state(untrack(() => data.overrideTemplate || ''));
	let overrideActive = $state(untrack(() => (data.overrideTemplate || '').trim().length > 0));
	const deployOptions = $state({
		prune: false,
		withRegistryAuth: false,
		resolveImage: 'always'
	});

	function decodeStackFileContent(content: string): string {
		try {
			const bytes = Uint8Array.from(atob(content), (character) => character.charCodeAt(0));
			return new TextDecoder().decode(bytes);
		} catch {
			return content;
		}
	}

	function encodeStackFileContent(content: string): string {
		const bytes = new TextEncoder().encode(content);
		let encoded = '';
		for (const byte of bytes) {
			encoded += String.fromCharCode(byte);
		}
		return btoa(encoded);
	}

	const initialStackFileContents = untrack(() =>
		Object.fromEntries(
			(data.sourceFiles ?? []).map((file) => [file.relativePath, decodeStackFileContent(file.content)])
		)
	);
	const initialStackFileSources = untrack(() =>
		Object.fromEntries((data.sourceFiles ?? []).map((file) => [file.relativePath, file.content]))
	);

	const stackWorkspace = new WorkspaceDraftState({
		initialFiles: untrack(() =>
			(data.sourceFiles ?? []).map((file) => ({ relativePath: file.relativePath, isDirectory: false }))
		),
		initialContents: initialStackFileContents,
		initialOpenTabs: ['compose'],
		initialSelection: 'compose',
		fallbackTab: 'compose',
		pendingEntries: false,
		allowBinary: false,
		isFixedTab: (key) => key === 'compose' || key === 'env' || key === 'override',
		isTabAvailable: (key) => (key !== 'override' || overrideActive) && (key !== 'env' || envActive),
		planCreate: planWorkspaceFileCreate,
		planRename: planWorkspaceFileRename,
		planMove: planWorkspaceFileMove
	});
	const stackFileEntries = $derived(stackWorkspace.entries);
	const stackWorkspaceLeadingRows = $derived.by(() => {
		const composeRow = { key: 'compose', label: 'compose.yaml', iconClass: 'text-info', locked: true };
		const overrideRow = {
			key: 'override',
			label: 'compose.override.yaml',
			iconClass: 'text-purple',
			locked: true,
			menuItems: [
				{
					id: 'remove',
					label: m.compose_override_remove(),
					icon: TrashIcon,
					destructive: true,
					onSelect: removeOverride
				}
			]
		};
		const envRow = {
			key: 'env',
			label: '.env',
			iconClass: 'text-success',
			menuItems: [{ id: 'remove', label: m.common_delete(), icon: TrashIcon, destructive: true, onSelect: removeEnv }]
		};
		return [composeRow, overrideActive ? overrideRow : null, envActive ? envRow : null].filter((row) => row !== null);
	});
	const stackWorkspaceRootMenuItems = $derived(
		[
			{
				visible: !overrideActive,
				id: 'add-override',
				label: m.compose_override_add(),
				icon: CreateFileIcon,
				onSelect: addOverride
			},
			{ visible: !envActive, id: 'add-env', label: m.add_env_file(), icon: CreateFileIcon, onSelect: addEnv }
		].filter((item) => item.visible)
	);

	let stackTreeWidth = $state<number | null>(null);
	let treeOutlineOpen = $state(false);
	let treeCommandPaletteOpen = $state(false);
	const stackOpenTabs = $derived(stackWorkspace.validOpenTabs);
	const activeStackTab = $derived(stackWorkspace.activeTab);
	const fixedTabNames: Record<string, string> = {
		compose: 'compose.yaml',
		override: 'compose.override.yaml',
		env: '.env'
	};
	const fixedTabIconClass: Record<string, string> = {
		compose: 'text-info',
		override: 'text-purple',
		env: 'text-success'
	};
	const stackTabs = $derived(composeWorkspaceTabs(stackOpenTabs, fixedTabNames, fixedTabIconClass));

	function addOverride() {
		overrideActive = true;
		stackWorkspace.openTab('override');
	}

	function addEnv() {
		envActive = true;
		stackWorkspace.openTab('env');
	}

	function removeEnv() {
		form.setValue('envContent', '');
		envActive = false;
		stackWorkspace.closeTab('env');
	}

	function removeOverride() {
		overrideContent = '';
		overrideActive = false;
		stackWorkspace.closeTab('override');
	}

	function handleCreateStackFile(parentPath: string, name: string) {
		if (!parentPath && name === '.env' && !envActive) {
			addEnv();
			return;
		}
		if (!parentPath && name === 'compose.override.yaml' && !overrideActive) {
			addOverride();
			return;
		}
		stackWorkspace.createFile(parentPath, name);
	}

	function stackFileSource(relativePath: string): string {
		const text = stackWorkspace.contents[relativePath] ?? '';
		const initialPath = stackWorkspace.initialPaths[relativePath] ?? '';
		const source = initialStackFileSources[initialPath];
		if (source !== undefined && text === initialStackFileContents[initialPath]) return source;
		return encodeStackFileContent(text);
	}

	function buildStackFilePayload(): SwarmSyncFile[] {
		return stackWorkspace.files
			.filter((file) => !file.isDirectory)
			.map((file) => ({ relativePath: file.relativePath, content: stackFileSource(file.relativePath) }));
	}

	const globalVariableMap = $derived(globalVariablesToMap(data.globalVariables));
	const loadNotices = $derived(templateLoadNotices(data));
	const stackEditorContext = $derived({
		envContent: inputs.envContent.value,
		composeContents: [inputs.composeContent.value, overrideContent].filter((content) => content.length > 0),
		globalVariables: globalVariableMap
	});

	async function handleSubmit() {
		if (isEditMode) {
			await handleSaveStackSource();
			return;
		}
		await handleDeployStack();
	}

	async function handleDeployStack() {
		await submitComposeResourceForm({
			validate: form.validate,
			setLoading: (value) => (ui.saving = value),
			submit: ({ name, composeContent, envContent }) =>
				swarmService.deployStack(
					{
						name,
						composeContent,
						overrideContent,
						envContent,
						files: buildStackFilePayload(),
						prune: deployOptions.prune,
						withRegistryAuth: deployOptions.withRegistryAuth,
						resolveImage: deployOptions.resolveImage
					},
					destinationId
				),
			failureMessage: (name) => m.common_create_failed({ resource: `${m.swarm_stack()} "${name}"` }),
			onSuccess: (_result, { name }) =>
				finishStackSubmit(
					m.common_create_success({ resource: `${m.swarm_stack()} "${name}"` }),
					name,
					resolve('/(app)/swarm/stacks')
				)
		});
	}

	async function finishStackSubmit(message: string, name: string, href: ResolvedPathname) {
		toast.success(message);
		await queryClient.invalidateQueries({ queryKey: queryKeys.swarm.stackSource(destinationId, name) });
		if (leaveGuard.allowLeave()) {
			// oxvelte-disable-next-line svelte/no-navigation-without-resolve -- Callers pass a resolved stack route.
			goto(href, { refreshAll: true });
		}
	}

	async function handleSaveStackSource() {
		await submitComposeResourceForm({
			validate: form.validate,
			setLoading: (value) => (ui.saving = value),
			submit: ({ name, composeContent, envContent }) =>
				swarmService.updateStackSource(
					name,
					changedFields<SwarmStackSourceUpdate, SwarmStackSourceWritable>(
						{
							composeContent: data.defaultTemplate,
							overrideContent: data.overrideTemplate,
							envContent: data.envTemplate,
							files: data.sourceFiles
						},
						{
							composeContent,
							overrideContent,
							envContent,
							files: buildStackFilePayload()
						}
					),
					destinationId
				),
			failureMessage: (name) => m.common_update_failed({ resource: `${m.swarm_stack()} "${name}"` }),
			onSuccess: (_result, { name }) =>
				finishStackSubmit(
					m.common_update_success({ resource: `${m.swarm_stack()} "${name}"` }),
					name,
					resolve(`/(app)/swarm/stacks/[name]?env=${encodeURIComponent(destinationId)}`, {
						name: encodeURIComponent(name)
					})
				)
		});
	}

	const { composeHandlers, handleCreateTemplate } = createComposeTemplateDialogFlow({
		getInputs: () => inputs,
		setInputValue: (key, value) => {
			if (key === 'envContent' && value.trim()) envActive = true;
			form.setValue(key, value);
		},
		closeTemplateDialog: () => (ui.showTemplateDialog = false),
		validate: form.validate,
		setLoading: (value) => (ui.creatingTemplate = value)
	});

	const stackFilesHaveChanges = $derived.by(() => {
		const currentFiles = stackWorkspace.files.filter((file) => !file.isDirectory);
		const initialPaths = Object.keys(initialStackFileContents);
		if (currentFiles.length !== initialPaths.length) return true;
		return currentFiles.some(
			(file) =>
				!Object.hasOwn(initialStackFileContents, file.relativePath) ||
				(stackWorkspace.contents[file.relativePath] ?? '') !== initialStackFileContents[file.relativePath]
		);
	});
	const hasChanges = $derived(
		inputs.name.value !== initialFormData.name ||
			inputs.composeContent.value !== initialFormData.composeContent ||
			inputs.envContent.value !== initialFormData.envContent ||
			overrideContent !== (data.overrideTemplate || '') ||
			stackFilesHaveChanges
	);
	const leaveGuard = useUnsavedChangesGuard(() => hasChanges);

	const canSubmit = $derived(
		formSchema.safeParse(form.data()).success && !ui.saving && !ui.converting && !ui.isLoadingTemplateContent
	);
</script>

{#snippet stackNameControl(variant: 'inline' | 'block', nameClass?: string)}
	<EnvironmentDestinationSelect
		bind:value={destinationId}
		permission={isEditMode ? 'swarm-stacks:update' : 'swarm-stacks:create'}
		environments={data.environments}
		variant="prefix"
		readonly={isEditMode}
	/>
	<EditableName
		bind:value={inputs.name.value}
		bind:ref={nameInputRef}
		{variant}
		error={inputs.name.error ?? undefined}
		originalValue={initialName}
		placeholder={m.compose_project_name_placeholder()}
		canEdit={!isEditMode && !ui.saving && !ui.isLoadingTemplateContent}
		class={nameClass}
	/>
{/snippet}

<div class="flex h-full min-h-0 flex-col">
	<div class="sticky top-0 mb-2 border-b">
		<div
			class="mx-auto flex min-h-16 max-w-full flex-wrap items-center justify-between gap-x-4 gap-y-2 px-2 py-2 sm:px-6"
		>
			<div class="flex min-w-0 items-center gap-4">
				<ArcaneButton
					action="base"
					tone="ghost"
					href={backHref}
					class="gap-2 bg-transparent"
					icon={ArrowLeftIcon}
					customLabel={m.common_back()}
				/>
				<div class="hidden h-4 w-px bg-border sm:block"></div>
				<div class="hidden min-w-0 items-center sm:flex">
					{@render stackNameControl('inline', 'hidden sm:block')}
				</div>
			</div>

			<div class="flex flex-wrap items-center gap-2">
				<ComposeCreateMenu
					tooltipOpen={
						!inputs.name.value && !ui.saving && !ui.converting && !ui.isLoadingTemplateContent ? undefined : false
					}
					tooltipVisible={inputs.name.value === ''}
					createDisabled={!canSubmit}
					createLoading={ui.saving}
					createLabel={submitLabel}
					createLoadingLabel={submitLoadingLabel}
					onCreate={() => handleSubmit()}
					itemsDisabled={ui.saving || ui.converting || ui.isLoadingTemplateContent}
					bind:templateOpen={ui.showTemplateDialog}
					bind:converterOpen={ui.showConverterDialog}
					fromGitHref={resolve(
						`/(app)/gitops?action=create&targetType=swarm_stack&env=${encodeURIComponent(destinationId)}`
					)}
					createTemplateDisabled={!canSubmit || ui.creatingTemplate}
					createTemplateLoading={ui.creatingTemplate}
					onCreateTemplate={handleCreateTemplate}
				/>
			</div>
		</div>
	</div>

	<div class="flex min-h-0 flex-1 overflow-hidden">
		<div class="mx-auto h-full w-full max-w-full min-w-0">
			<div class="flex h-full min-h-0 flex-col">
				<div class="flex flex-shrink-0 items-center px-2 py-4 sm:hidden sm:px-6">
					{@render stackNameControl('block')}
				</div>

				<form
					class="flex h-full min-h-0 flex-1 flex-col gap-3 px-2 pb-4 sm:px-6"
					onsubmit={preventDefault(handleSubmit)}
				>
					<TemplateLoadNotices notices={loadNotices} />
					{#if !isEditMode}
						<div
							class="flex shrink-0 flex-wrap items-center gap-x-6 gap-y-3 rounded-lg border border-border bg-card px-4 py-3"
						>
							<div class="flex items-center gap-2">
								<Checkbox
									id="swarm-stack-prune"
									checked={deployOptions.prune}
									onCheckedChange={(checked) => (deployOptions.prune = checked === true)}
								/>
								<Label for="swarm-stack-prune" weight="normal">{m.swarm_stack_deploy_prune()}</Label>
							</div>
							<div class="flex items-center gap-2">
								<Checkbox
									id="swarm-stack-registry-auth"
									checked={deployOptions.withRegistryAuth}
									onCheckedChange={(checked) => (deployOptions.withRegistryAuth = checked === true)}
								/>
								<Label for="swarm-stack-registry-auth" weight="normal">{m.swarm_stack_registry_auth()}</Label>
							</div>
							<div class="flex min-w-56 items-center gap-2">
								<Label for="swarm-stack-resolve-image" weight="normal" class="shrink-0">
									{m.swarm_stack_resolve_image()}
								</Label>
								<Select.Root type="single" bind:value={deployOptions.resolveImage}>
									<Select.Trigger id="swarm-stack-resolve-image" class="h-8 min-w-32">
										<span class="truncate">
											{#if deployOptions.resolveImage === 'changed'}
												{m.swarm_stack_resolve_image_changed()}
											{:else if deployOptions.resolveImage === 'never'}
												{m.common_never()}
											{:else}
												{m.common_always()}
											{/if}
										</span>
									</Select.Trigger>
									<Select.Content>
										<Select.Item value="always">{m.common_always()}</Select.Item>
										<Select.Item value="changed">{m.swarm_stack_resolve_image_changed()}</Select.Item>
										<Select.Item value="never">{m.common_never()}</Select.Item>
									</Select.Content>
								</Select.Root>
							</div>
						</div>
					{/if}
					<div class="flex min-h-0 flex-1 flex-col">
						<ResizableSplit
							class="min-h-0 flex-1"
							variant="gap"
							handleSize={12}
							firstClass="flex min-h-0 flex-col"
							secondClass="flex min-h-0 flex-col"
							bind:size={stackTreeWidth}
							minSize={200}
							maxSize={480}
							minSecondSize={360}
							defaultRatio={0.2}
							fitFirst
							stackBelow={1024}
							ariaLabel={m.compose_editor_resize_files_panel()}
							persistKey="arcane.swarm.split:new"
						>
							{#snippet first()}
								<WorkspaceFileTreePanel
									leadingRows={stackWorkspaceLeadingRows}
									rootMenuItems={stackWorkspaceRootMenuItems}
									entries={stackFileEntries}
									selectedFile={stackWorkspace.selectedKey}
									disabled={ui.saving || ui.isLoadingTemplateContent}
									onSelect={stackWorkspace.openTab}
									onCreateFile={handleCreateStackFile}
									onCreateFolder={stackWorkspace.createFolder}
									onUpload={(parentPath, files) => stackWorkspace.uploadFile(parentPath, files, workspaceMaxFileSizeMb)}
									validateName={(name) => validateWorkspaceFileName(name)}
									onRename={stackWorkspace.rename}
									onMove={stackWorkspace.move}
									onDelete={stackWorkspace.remove}
								/>
							{/snippet}

							{#snippet second()}
								<EditorTabStrip
									tabs={stackTabs}
									activeKey={activeStackTab}
									onSelect={stackWorkspace.openTab}
									onClose={stackWorkspace.closeTab}
								>
									{#snippet actions()}
										<ComposeFileEditorPanel
											bind:outlineOpen={treeOutlineOpen}
											showDiff={false}
											bind:commandPaletteOpen={treeCommandPaletteOpen}
										/>
									{/snippet}
									{#key activeStackTab}
										{#if activeStackTab === 'compose'}
											<CodePanel
												variant="plain"
												bind:open={composeOpen}
												title="compose.yaml"
												language="yaml"
												bind:value={inputs.composeContent.value}
												error={inputs.composeContent.error ?? undefined}
												fileId={isEditMode ? `swarm:stacks:${initialName}:compose` : 'swarm:stacks:new:compose'}
												editorContext={stackEditorContext}
												bind:outlineOpen={treeOutlineOpen}
												bind:commandPaletteOpen={treeCommandPaletteOpen}
											/>
										{:else if activeStackTab === 'override'}
											<div class="flex min-h-0 flex-1 flex-col">
												<div class="flex shrink-0 items-center justify-between gap-2 border-b border-border px-3 py-2">
													<p class="text-xs text-muted-foreground">{m.compose_override_hint()}</p>
													<button
														type="button"
														class="flex shrink-0 items-center gap-1 text-xs font-medium text-muted-foreground hover:text-destructive"
														onclick={removeOverride}
													>
														<TrashIcon class="size-3.5 shrink-0" />
														<span>{m.compose_override_remove()}</span>
													</button>
												</div>
												<CodePanel
													variant="plain"
													open={true}
													title="compose.override.yaml"
													language="yaml"
													bind:value={overrideContent}
													fileId={isEditMode ? `swarm:stacks:${initialName}:override` : 'swarm:stacks:new:override'}
													editorContext={stackEditorContext}
													bind:outlineOpen={treeOutlineOpen}
													bind:commandPaletteOpen={treeCommandPaletteOpen}
												/>
											</div>
										{:else if activeStackTab === 'env'}
											<CodePanel
												variant="plain"
												bind:open={envOpen}
												title=".env"
												language="env"
												bind:value={inputs.envContent.value}
												error={inputs.envContent.error ?? undefined}
												fileId={isEditMode ? `swarm:stacks:${initialName}:env` : 'swarm:stacks:new:env'}
												editorContext={stackEditorContext}
												bind:outlineOpen={treeOutlineOpen}
												bind:commandPaletteOpen={treeCommandPaletteOpen}
											/>
										{:else if activeStackTab.startsWith('file:')}
											{const relativePath = $derived(activeStackTab.slice(5))}
											<CodePanel
												variant="plain"
												open={true}
												title={relativePath}
												language={workspaceFileLanguage(relativePath)}
												validationMode="none"
												bind:value={stackWorkspace.contents[relativePath]}
												fileId={`swarm:stacks:${isEditMode ? initialName : 'new'}:file:${relativePath}`}
												editorContext={stackEditorContext}
												bind:outlineOpen={treeOutlineOpen}
												bind:commandPaletteOpen={treeCommandPaletteOpen}
											/>
										{/if}
									{/key}
								</EditorTabStrip>
							{/snippet}
						</ResizableSplit>
					</div>
				</form>
			</div>
		</div>
	</div>
</div>

<ComposeCreateDialogs
	bind:converterOpen={ui.showConverterDialog}
	bind:templateOpen={ui.showTemplateDialog}
	bind:converting={ui.converting}
	environmentId={destinationId}
	templates={data.composeTemplates || []}
	handlers={composeHandlers}
/>
