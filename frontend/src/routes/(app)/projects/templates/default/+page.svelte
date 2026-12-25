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
	import { ArrowLeftIcon, ResetIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { templateService } from '#lib/services/template-service.js';
	import type { Template } from '#lib/types/template.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { createForm } from '#lib/utils/settings.svelte.js';
	import {
		createTemplateContentSchema,
		hasTemplateEditorErrors,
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
	const canSave = $derived(hasChanges && !hasTemplateEditorErrors(validation));

	async function handleSave() {
		await runTemplateEditorSave({
			validationState: validation,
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

<div class="flex h-full min-h-0 flex-col">
	<div class="sticky top-0 mb-2 border-b">
		<div class="mx-auto flex min-h-16 max-w-full flex-wrap items-center justify-between gap-2 px-2 py-2 sm:px-6">
			<div class="flex min-w-0 items-center gap-4">
				<ArcaneButton
					action="base"
					tone="ghost"
					class="gap-2 bg-transparent"
					icon={ArrowLeftIcon}
					customLabel={m.common_back()}
					onclick={() => goto(resolve('/(app)/projects/templates'))}
				/>
				<div class="hidden h-4 w-px bg-border sm:block"></div>
				<h1 class="truncate text-sm font-semibold">{m.templates_defaults_title()}</h1>
			</div>

			<div class="flex flex-wrap items-center gap-2">
				<ArcaneButton
					action="base"
					tone="outline"
					onclick={() => (ui.showTemplateDialog = true)}
					disabled={ui.saving || ui.isLoadingTemplate}
				>
					{m.common_use_template()}
				</ArcaneButton>
				<ArcaneButton
					action="base"
					tone="outline"
					icon={ResetIcon}
					customLabel={m.common_reset()}
					onclick={handleReset}
					disabled={!hasChanges || ui.saving || ui.isLoadingTemplate}
				/>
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

	<div class="flex min-h-0 flex-1 flex-col gap-4 px-2 pt-2 pb-6 sm:px-6">
		<p class="text-sm text-muted-foreground">{m.templates_defaults_description()}</p>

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
</div>

<TemplateSelectionDialog
	bind:open={ui.showTemplateDialog}
	templates={data.templates || []}
	onSelect={handleTemplateSelect}
/>
