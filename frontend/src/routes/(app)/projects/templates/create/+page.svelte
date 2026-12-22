<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { useUnsavedChangesGuard } from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
	import { m } from '#lib/paraglide/messages.js';
	import { templateService } from '#lib/services/template-service.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { createForm } from '#lib/utils/settings.svelte.js';
	import {
		createNamedTemplateSchema,
		getTemplateEditorValidationState,
		hasTemplateEditorErrors,
		validateTemplateEditorForm
	} from '#lib/utils/template-editor.js';
	import { globalVariablesToMap } from '#lib/utils/template-load.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import TemplateEditorWorkspace from '../components/template-editor-workspace.svelte';

	let { data } = $props();

	let saving = $state(false);
	let validation = $state({
		composeHasErrors: false,
		envHasErrors: false,
		composeValidationReady: false,
		envValidationReady: false
	});

	const globalVariableMap = $derived(globalVariablesToMap(data.globalVariables));

	const formSchema = createNamedTemplateSchema();

	const initialValues = {
		name: '',
		description: '',
		composeContent: '',
		envContent: ''
	};

	const form = createForm<typeof formSchema>(formSchema, initialValues);
	let inputs = $derived(form.inputs);
	const hasChanges = $derived(
		inputs.name.value !== initialValues.name ||
			inputs.description.value !== initialValues.description ||
			inputs.composeContent.value !== initialValues.composeContent ||
			inputs.envContent.value !== initialValues.envContent
	);
	const leaveGuard = useUnsavedChangesGuard(() => hasChanges);

	const hasEditorErrors = $derived(
		hasTemplateEditorErrors(
			getTemplateEditorValidationState(
				validation.composeValidationReady,
				validation.envValidationReady,
				validation.composeHasErrors,
				validation.envHasErrors
			)
		)
	);
	const canCreate = $derived(!!inputs.name.value && !!inputs.composeContent.value && !hasEditorErrors && !saving);

	async function handleCreate() {
		const validated = validateTemplateEditorForm(
			getTemplateEditorValidationState(
				validation.composeValidationReady,
				validation.envValidationReady,
				validation.composeHasErrors,
				validation.envHasErrors
			),
			form.validate
		);
		if (!validated) return;

		saving = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(
				templateService.createTemplate({
					name: validated.name,
					description: validated.description,
					content: validated.composeContent,
					envContent: validated.envContent
				})
			),
			message: m.templates_create_template_failed(),
			setLoadingState: (value) => (saving = value),
			onSuccess: async (created) => {
				toast.success(m.templates_create_template_success({ name: validated.name }));
				if (leaveGuard.allowLeave()) {
					await goto(resolve('/(app)/projects/templates/[id]', { id: created.id }));
				}
			}
		});
	}
</script>

<TemplateEditorWorkspace
	bind:inputs
	bind:validation
	fileIdPrefix="templates:create"
	{globalVariableMap}
	{saving}
	onSubmit={handleCreate}
>
	{#snippet toolbarActions()}
		<ArcaneButton action="cancel" onclick={() => goto(resolve('/(app)/projects/templates'))} disabled={saving} />
		<ArcaneButton
			action="create"
			customLabel={m.templates_create_template()}
			onclick={handleCreate}
			disabled={!canCreate}
			loading={saving}
			loadingLabel={m.common_action_creating()}
		/>
	{/snippet}
</TemplateEditorWorkspace>
