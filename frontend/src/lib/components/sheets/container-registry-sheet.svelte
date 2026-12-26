<script lang="ts">
	import { untrack } from 'svelte';
	import { z } from 'zod/v4';

	import FormInput from '#lib/components/form/form-input.svelte';
	import SwitchWithLabel from '#lib/components/form/labeled-switch.svelte';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { ContainerRegistry } from '#lib/types/containerregistry.js';
	import type { ContainerRegistryCreate, ContainerRegistryUpdate } from '#lib/types/ui/containerregistry.js';
	import { parseLines } from '#lib/utils/form-parsers.js';
	import { changedFields } from '#lib/utils/payload.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';

	type ContainerRegistryFormProps = {
		open: boolean;
		registryToEdit: ContainerRegistry | null;
		onSubmit: (detail: { registry: ContainerRegistryCreate | ContainerRegistryUpdate; isEditMode: boolean }) => void;
		isLoading: boolean;
	};

	let { open = $bindable(false), registryToEdit, onSubmit, isLoading }: ContainerRegistryFormProps = $props();

	let isEditMode = $derived(!!registryToEdit);

	const registryTypeOptions = [
		{ value: 'generic', label: m.registries_type_generic() },
		{ value: 'ecr', label: m.amazon_ecr() }
	];

	const formSchema = z
		.object({
			registryType: z.enum(['generic', 'ecr']),
			url: z.string().trim().min(1, m.registry_url_is_required()),
			username: z.string().trim(),
			token: z.string().trim(),
			description: z.string().trim(),
			repositoryNames: z.string(),
			insecure: z.boolean(),
			enabled: z.boolean(),
			awsAccessKeyId: z.string().trim(),
			awsSecretAccessKey: z.string().trim(),
			awsRegion: z.string().trim()
		})
		.superRefine((data, ctx) => {
			const addIssue = (field: keyof typeof data, message: string) =>
				ctx.addIssue({ code: 'custom', path: [field], message });

			if (data.registryType === 'generic') {
				if (!data.username) addIssue('username', m.common_username_required());
				if (!isEditMode && !data.token) addIssue('token', m.registries_token_required());
				return;
			}

			// Both key fields empty means the host's IAM role is used; otherwise they must come as a pair.
			const storedSecretKept = isEditMode && !!registryToEdit?.awsAccessKeyId;
			if (!data.awsRegion) addIssue('awsRegion', m.registries_aws_region_required());
			if (data.awsSecretAccessKey && !data.awsAccessKeyId) {
				addIssue('awsAccessKeyId', m.registries_aws_access_key_id_required());
			}
			if (data.awsAccessKeyId && !data.awsSecretAccessKey && !storedSecretKept) {
				addIssue('awsSecretAccessKey', m.registries_aws_secret_access_key_required());
			}
		});

	type RegistryFormValues = z.infer<typeof formSchema>;

	function formValues(): RegistryFormValues {
		return {
			registryType: registryToEdit?.registryType ?? 'generic',
			url: registryToEdit?.url ?? '',
			username: registryToEdit?.username ?? '',
			token: '',
			description: registryToEdit?.description ?? '',
			repositoryNames: registryToEdit?.repositoryNames?.join('\n') ?? '',
			insecure: registryToEdit?.insecure ?? false,
			enabled: registryToEdit?.enabled ?? true,
			awsAccessKeyId: registryToEdit?.awsAccessKeyId ?? '',
			awsSecretAccessKey: '',
			awsRegion: registryToEdit?.awsRegion ?? ''
		};
	}

	const form = $derived.by(() => {
		void open;
		return createForm(formSchema, untrack(formValues));
	});

	let isECR = $derived(form.inputs.registryType.value === 'ecr');

	function registryFields(values: RegistryFormValues): ContainerRegistryCreate {
		return {
			...values,
			// ECR hides this switch and the server rejects it there, so a value set before switching types must not be sent.
			insecure: values.registryType === 'generic' && values.insecure,
			repositoryNames: parseLines(values.repositoryNames)
		};
	}

	function handleSubmit() {
		const data = form.validate();
		if (!data) return;
		const fields = registryFields(data);
		onSubmit({ registry: isEditMode ? changedFields(registryFields(formValues()), fields) : fields, isEditMode });
	}
</script>

<ResponsiveDialog.Root
	bind:open
	variant="sheet"
	title={isEditMode ? m.registries_edit_title() : m.common_add_button({ resource: m.common_registry() })}
	description={isEditMode ? m.registries_edit_description() : m.registries_add_description()}
	contentClass="sm:max-w-125"
>
	<form onsubmit={preventDefault(handleSubmit)} class="grid gap-4 py-6">
		<SelectWithLabel
			id="registryTypeSelect"
			label={m.registries_type_label()}
			options={registryTypeOptions}
			bind:value={form.inputs.registryType.value}
			disabled={isEditMode}
		/>

		<FormInput
			label={m.registries_url()}
			type="text"
			placeholder={m.registries_url_placeholder()}
			description={m.registries_url_description()}
			bind:input={form.inputs.url}
		/>

		{#if !isECR}
			<FormInput
				label={m.common_username()}
				type="text"
				description={m.common_username_required()}
				bind:input={form.inputs.username}
			/>
			<FormInput
				label={m.common_token()}
				type="password"
				placeholder={isEditMode ? m.registries_token_keep_placeholder() : m.registries_token_placeholder()}
				description={m.registries_token_description()}
				bind:input={form.inputs.token}
			/>
		{:else}
			<FormInput
				label={m.registries_aws_access_key_id()}
				type="text"
				description={m.registries_aws_credentials_description()}
				bind:input={form.inputs.awsAccessKeyId}
			/>
			<FormInput
				label={m.registries_aws_secret_access_key()}
				type="password"
				placeholder={isEditMode && registryToEdit?.awsAccessKeyId ? m.registries_token_keep_placeholder() : ''}
				bind:input={form.inputs.awsSecretAccessKey}
			/>
			<FormInput
				label={m.registries_aws_region()}
				type="text"
				placeholder={m.registries_aws_region_placeholder()}
				bind:input={form.inputs.awsRegion}
			/>
		{/if}

		<FormInput
			label={m.common_description()}
			type="text"
			placeholder={m.registries_description_placeholder()}
			bind:input={form.inputs.description}
		/>
		<FormInput
			label={m.registries_repository_names()}
			type="textarea"
			rows={3}
			placeholder={m.registries_repository_names_placeholder()}
			description={m.registries_repository_names_description()}
			bind:input={form.inputs.repositoryNames}
		/>
		<SwitchWithLabel
			id="isEnabledSwitch"
			label={m.common_enabled()}
			description={m.registries_enabled_description()}
			bind:checked={form.inputs.enabled.value}
		/>
		{#if !isECR}
			<SwitchWithLabel
				id="insecureSwitch"
				label={m.registries_allow_insecure_label()}
				description={m.registries_allow_insecure_description()}
				bind:checked={form.inputs.insecure.value}
			/>
		{/if}
	</form>

	{#snippet footer()}
		<SheetFooterActions
			bind:open
			loading={isLoading}
			editing={isEditMode}
			onSubmit={handleSubmit}
			submitLabel={isEditMode ? m.common_save_changes() : m.common_add_button({ resource: m.common_registry() })}
		/>
	{/snippet}
</ResponsiveDialog.Root>
