<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import ComposeTemplateEditor from '#lib/components/compose-template-editor.svelte';
	import TemplateSelectionDialog from '#lib/components/dialogs/template-selection-dialog.svelte';
	import { useUnsavedChangesGuard } from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
	import { ArrowLeftIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { templateService } from '#lib/services/template-service.js';
	import type { Template } from '#lib/types/template.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { createForm } from '#lib/utils/settings.svelte.js';
	import {
		createTemplateContentSchema,
		getTemplateEditorSaveState,
		resetTemplateEditorFields,
		runTemplateEditorSave
	} from '#lib/utils/template-editor.js';
	import { globalVariablesToMap } from '#lib/utils/template-load.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let { data } = $props();
	const queryClient = useQueryClient();

	const ui = $state({
		saving: false,
		showTemplateDialog: false,
		isLoadingTemplate: false
	});
	let originalComposeContent = $state(untrack(() => data.composeTemplate));
	let originalEnvContent = $state(untrack(() => data.envTemplate));

	let validation = $state({
		composeHasErrors: false,
		envHasErrors: false,
		composeValidationReady: false,
		envValidationReady: false
	});

	const globalVariableMap = $derived(globalVariablesToMap(data.globalVariables));

	const formSchema = createTemplateContentSchema();

	const form = createForm<typeof formSchema>(formSchema, {
		composeContent: untrack(() => originalComposeContent),
		envContent: untrack(() => originalEnvContent)
	});

	const hasChanges = $derived(
		form.inputs.composeContent.value !== originalComposeContent || form.inputs.envContent.value !== originalEnvContent
	);
	useUnsavedChangesGuard(() => hasChanges);
	const saveState = $derived(getTemplateEditorSaveState(validation, hasChanges));
	const validationState = $derived(saveState.validationState);
	const canSave = $derived(saveState.canSave);

	async function handleSave() {
		await runTemplateEditorSave({
			validationState,
			validate: form.validate,
			save: ({ composeContent, envContent }) => templateService.saveDefaultTemplates(composeContent, envContent),
			failureMessage: m.templates_save_failed(),
			setLoading: (value) => (ui.saving = value),
			onSuccess: async () => {
				toast.success(m.templates_save_success());
				originalComposeContent = form.inputs.composeContent.value;
				originalEnvContent = form.inputs.envContent.value;
				await queryClient.invalidateQueries({ queryKey: queryKeys.templates.defaults() });
			}
		});
	}

	async function handleReset() {
		resetTemplateEditorFields([
			{
				set: (value) => (form.inputs.composeContent.value = value),
				value: originalComposeContent
			},
			{
				set: (value) => (form.inputs.envContent.value = value),
				value: originalEnvContent
			}
		]);
	}

	async function handleTemplateSelect(template: Template) {
		ui.showTemplateDialog = false;
		ui.isLoadingTemplate = true;

		try {
			const templateContent = await tryCatch(templateService.getTemplateContent(template.id));
			if (templateContent.error !== null) {
				toast.error(m.templates_download_failed(), { description: extractApiErrorMessage(templateContent.error) });
				return;
			}
			form.inputs.composeContent.value = templateContent.data.content ?? template.content ?? '';
			form.inputs.envContent.value = templateContent.data.envContent ?? template.envContent ?? '';
			toast.success(m.compose_template_loaded({ name: template.name }));
		} finally {
			ui.isLoadingTemplate = false;
		}
	}
</script>

<div class="container mx-auto flex h-full min-h-0 max-w-full flex-col gap-6 overflow-hidden p-2 pb-10 sm:p-6 sm:pb-10">
	<div class="space-y-3 sm:space-y-4">
		<ArcaneButton action="base" tone="ghost" onclick={() => goto(resolve('/(app)/projects/templates'))} class="w-fit gap-2">
			<ArrowLeftIcon class="size-4" />
			<span>{m.common_back_to({ resource: m.templates_title() })}</span>
		</ArcaneButton>

		<div class="flex flex-col justify-between gap-4 sm:flex-row sm:items-center">
			<div>
				<h1 class="text-xl font-semibold wrap-break-word sm:text-2xl">{m.templates_defaults_title()}</h1>
				<p class="mt-1.5 text-sm wrap-break-word text-muted-foreground sm:text-base">
					{m.templates_defaults_description()}
				</p>
			</div>
			<div class="flex flex-col gap-2 sm:flex-row">
				<ArcaneButton
					action="base"
					tone="outline"
					onclick={() => (ui.showTemplateDialog = true)}
					disabled={ui.saving || ui.isLoadingTemplate}
				>
					{m.common_use_template()}
				</ArcaneButton>
				<ArcaneButton action="cancel" onclick={handleReset} disabled={!hasChanges || ui.saving || ui.isLoadingTemplate}>
					{m.common_reset()}
				</ArcaneButton>
				<ArcaneButton
					action="save"
					onclick={handleSave}
					disabled={!canSave || ui.isLoadingTemplate}
					loading={ui.saving}
					loadingLabel={m.common_saving()}
				/>
			</div>
		</div>
	</div>

	<ComposeTemplateEditor
		bind:composeValue={form.inputs.composeContent.value}
		bind:envValue={form.inputs.envContent.value}
		originalCompose={originalComposeContent}
		originalEnv={originalEnvContent}
		bind:validation
		{globalVariableMap}
		fileIdPrefix="templates:defaults"
		readOnly={ui.saving || ui.isLoadingTemplate}
		composeError={form.inputs.composeContent.error}
		envError={form.inputs.envContent.error}
	/>
</div>

<TemplateSelectionDialog bind:open={ui.showTemplateDialog} templates={data.templates || []} onSelect={handleTemplateSelect} />
