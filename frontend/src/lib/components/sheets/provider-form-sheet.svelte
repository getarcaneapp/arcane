<script lang="ts">
	import type {
		Environment,
		Provider,
		ProviderDefinition,
		ProviderField,
		ProviderInput,
		ProviderTestResult
	} from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Badge } from '@getarcaneapp/ui/badge';
	import { Input } from '@getarcaneapp/ui/input';
	import { Label } from '@getarcaneapp/ui/label';
	import * as ResponsiveDialog from '@getarcaneapp/ui/responsive-dialog';
	import { Textarea } from '@getarcaneapp/ui/textarea';
	import { createQuery, hashKey } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { z } from 'zod/v4';

	import SwitchWithLabel from '#lib/components/form/labeled-switch.svelte';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import EnvironmentScopeSelect from '#lib/components/sheets/environment-scope-select.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import * as m from '#lib/paraglide/messages.js';
	import { providerPresetsQuery } from '#lib/query/providers.js';
	import { providerService } from '#lib/services/provider-service.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { changedFields } from '#lib/utils/payload.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	type ProviderFormPayload =
		| { mode: 'create'; provider: ProviderInput }
		| { mode: 'edit'; id: string; provider: ProviderInput };

	const CUSTOM = '__custom';
	const CUSTOM_TEMPLATE = 'generic-http-json';

	let {
		open = $bindable(false),
		providerToEdit = null,
		environments,
		isLoading = false,
		onSubmit
	}: {
		open: boolean;
		providerToEdit: Provider | null;
		environments: Environment[];
		isLoading?: boolean;
		onSubmit: (payload: ProviderFormPayload) => Promise<Error | null>;
	} = $props();

	const isEditMode = $derived(!!providerToEdit);

	const presetsQuery = createQuery(() => providerPresetsQuery());
	const presets = $derived(presetsQuery.data ?? []);

	const formSchema = z
		.object({
			name: z
				.string()
				.trim()
				.min(1, m.common_field_required({ field: m.common_name() })),
			inputs: z.record(z.string(), z.string().trim()),
			credentials: z.record(z.string(), z.string()),
			clearedCredentials: z.record(z.string(), z.boolean()),
			path: z.string().trim(),
			keyPrefix: z.string().trim(),
			enabled: z.boolean(),
			injectIntoContainers: z.boolean(),
			scope: z.enum(['all', 'specific']),
			environmentIds: z.array(z.string())
		})
		.superRefine((data, ctx) => {
			if (data.scope === 'specific' && data.environmentIds.length === 0) {
				ctx.addIssue({ code: 'custom', path: ['environmentIds'], message: m.select_at_least_one_environment() });
			}

			const definition = activeDefinition;
			if (!definition) return;
			const addRequired = (path: string[], field: string) =>
				ctx.addIssue({ code: 'custom', path, message: m.common_field_required({ field }) });

			if (definition.pathRequired && !data.path) addRequired(['path'], m.path());
			for (const field of definition.inputs) {
				if (!field.required || !fieldVisible(definition, field)) continue;
				if (effectiveInputValue(definition, field.key) === '') addRequired(['inputs', field.key], field.label);
			}
			for (const field of definition.credentials) {
				if (!fieldVisible(definition, field)) continue;
				const cleared = data.clearedCredentials[field.key] ?? false;
				const value = cleared ? '' : (data.credentials[field.key] ?? '');
				if (value === '' && credentialIsSet(field)) continue;
				if (field.required && (value || (field.default ?? '')).trim() === '') {
					addRequired(['credentials', field.key], field.label);
				} else if (value === '' && credentialIsSaved(field) && !cleared) {
					ctx.addIssue({
						code: 'custom',
						path: ['credentials', field.key],
						message: m.enter_saved_value_again_or_clear()
					});
				}
			}
		});
	type ProviderForm = z.infer<typeof formSchema>;

	const form = createForm(
		formSchema,
		untrack(() => ({
			name: providerToEdit?.name ?? '',
			inputs: { ...providerToEdit?.inputs },
			credentials: {},
			clearedCredentials: {},
			path: providerToEdit?.path ?? '',
			keyPrefix: providerToEdit?.keyPrefix ?? '',
			enabled: providerToEdit?.enabled ?? true,
			injectIntoContainers: providerToEdit?.injectIntoContainers ?? false,
			scope:
				providerToEdit && !providerToEdit.allEnvironments && providerToEdit.environmentIds.length > 0
					? 'specific'
					: 'all',
			environmentIds: [...(providerToEdit?.environmentIds ?? [])]
		}))
	);
	const formInputs = form.inputs;

	let pickedChoice = $state('');
	let customYaml = $state('');
	let customDefinition = $state.raw<ProviderDefinition | null>(null);
	let definitionError = $state<string | null>(null);
	let validating = $state(false);
	let definitionStale = false;
	let validationRun = 0;
	let testRun = 0;
	let testing = $state(false);
	let testResult = $state.raw<ProviderTestResult | null>(null);
	let testError = $state<string | null>(null);

	const choice = $derived.by(() => {
		if (pickedChoice) return pickedChoice;
		if (providerToEdit) return providerToEdit.presetId || CUSTOM;
		return presets[0]?.definition.id ?? CUSTOM;
	});

	const choiceOptions = $derived([
		...presets.map((preset) => ({
			value: preset.definition.id,
			label: preset.definition.name,
			description: preset.definition.description,
			badge: preset.definition.kind
		})),
		{ value: CUSTOM, label: m.custom_definition(), description: m.custom_definition_description() }
	]);

	const savedCustomDefinition = $derived(providerToEdit && !providerToEdit.presetId ? providerToEdit.definition : null);

	const activeDefinition = $derived.by(() => {
		if (choice === CUSTOM) return customDefinition ?? savedCustomDefinition;
		const preset = presets.find((entry) => entry.definition.id === choice);
		if (preset) return preset.definition;
		return providerToEdit?.presetId === choice ? providerToEdit.definition : null;
	});

	function inputChanged(key: string): boolean {
		return (formInputs.inputs.value[key] ?? '').trim() !== (providerToEdit?.inputs?.[key] ?? '');
	}

	function definitionHash(definition: ProviderDefinition): string {
		return hashKey([{ ...definition, icon: undefined, iconLight: undefined, iconDark: undefined }]);
	}

	const dropsSavedCredentials = $derived.by(() => {
		if (!providerToEdit) return false;
		if (choice !== (providerToEdit.presetId || CUSTOM)) return true;
		if (choice === CUSTOM && customDefinition) {
			if (definitionHash(customDefinition) !== definitionHash(providerToEdit.definition)) return true;
		}
		if (inputChanged('baseUrl')) return true;
		return activeDefinition?.kind === 'container' && activeDefinition.inputs.some((field) => inputChanged(field.key));
	});

	function credentialIsSaved(field: ProviderField): boolean {
		return !!providerToEdit && providerToEdit.credentialKeys.includes(field.key);
	}

	function credentialIsSet(field: ProviderField): boolean {
		return credentialIsSaved(field) && !dropsSavedCredentials;
	}

	function resetTest() {
		testRun += 1;
		testing = false;
		testResult = null;
		testError = null;
	}

	async function validateCustomDefinition(): Promise<ProviderDefinition | null> {
		const run = ++validationRun;
		if (customYaml.trim() === '') {
			validating = false;
			definitionStale = false;
			customDefinition = null;
			definitionError = null;
			return null;
		}
		validating = true;
		const result = await tryCatch(providerService.validateDefinition(customYaml));
		if (run !== validationRun) return null;
		validating = false;
		if (result.error) {
			definitionError = extractApiErrorMessage(result.error);
			return null;
		}
		definitionStale = false;
		customDefinition = result.data;
		definitionError = null;
		return result.data;
	}

	function handleChoiceChange(value: string) {
		pickedChoice = value;
		formInputs.inputs.error = null;
		formInputs.credentials.error = null;
		definitionError = null;
		resetTest();
		if (value === CUSTOM && customYaml.trim() === '' && !savedCustomDefinition) {
			const templateId = providerToEdit?.presetId ?? CUSTOM_TEMPLATE;
			const template = presets.find((entry) => entry.definition.id === templateId);
			if (!template) return;
			customYaml = template.source;
			customDefinition = template.definition;
		}
	}

	function handleYamlInput() {
		validationRun += 1;
		validating = false;
		definitionStale = true;
		definitionError = null;
	}

	function fieldError(kind: 'inputs' | 'credentials', key: string): string | undefined {
		if (!formInputs[kind].error) return undefined;
		return form.errors?.issues.find(({ path }) => path[0] === kind && path[1] === key)?.message;
	}

	function effectiveInputValue(definition: ProviderDefinition, key: string): string {
		const raw = (formInputs.inputs.value[key] ?? '').trim();
		if (raw !== '') return raw;
		return definition.inputs.find((entry) => entry.key === key)?.default ?? '';
	}

	function fieldVisible(definition: ProviderDefinition, field: ProviderField): boolean {
		if (!field.when) return true;
		return Object.entries(field.when).every(([key, expected]) => effectiveInputValue(definition, key) === expected);
	}

	function buildInput(definition: ProviderDefinition, data: ProviderForm) {
		const inputs: Record<string, string> = {};
		for (const field of definition.inputs) {
			const value = data.inputs[field.key];
			if (value && fieldVisible(definition, field)) inputs[field.key] = value;
		}
		const credentials: Record<string, string> = {};
		for (const field of definition.credentials) {
			if (!fieldVisible(definition, field)) continue;
			const value = data.credentials[field.key];
			if (data.clearedCredentials[field.key]) credentials[field.key] = '';
			else if (value) credentials[field.key] = value;
		}
		const allEnvironments = data.scope === 'all';
		return {
			name: data.name,
			presetId: choice === CUSTOM ? '' : choice,
			definition: choice === CUSTOM ? customYaml : '',
			inputs,
			credentials,
			path: data.path,
			keyPrefix: data.keyPrefix,
			injectIntoContainers: data.injectIntoContainers,
			enabled: data.enabled,
			allEnvironments,
			environmentIds: allEnvironments ? [] : data.environmentIds
		} satisfies ProviderInput;
	}

	async function resolveDefinition(): Promise<ProviderDefinition | null> {
		if (choice === CUSTOM && definitionStale) {
			const definition = await validateCustomDefinition();
			if (customYaml.trim() !== '') return definition;
		}
		if (!activeDefinition) {
			definitionError = m.common_field_required({ field: m.definition() });
		}
		return activeDefinition;
	}

	async function handleTest() {
		resetTest();
		const run = testRun;
		const definition = await resolveDefinition();
		if (!definition || run !== testRun) return;
		testing = true;
		const result = await tryCatch(
			providerService.test({ ...buildInput(definition, form.data()), id: providerToEdit?.id ?? '' })
		);
		if (run !== testRun) return;
		testing = false;
		if (result.error) {
			testError = extractApiErrorMessage(result.error);
			return;
		}
		if (!result.data.success) {
			testError = result.data.error ?? m.common_test_failed({ resource: m.provider() });
			return;
		}
		testResult = result.data;
	}

	async function handleSubmit() {
		const definition = await resolveDefinition();
		const data = form.validate();
		if (!definition || !data) return;

		const input = buildInput(definition, data);
		if (!providerToEdit) {
			await onSubmit({ mode: 'create', provider: input });
			return;
		}

		const { definition: yaml, credentials, presetId, ...rest } = input;
		const provider: ProviderInput = changedFields(providerToEdit, rest);
		if (presetId !== (providerToEdit.presetId ?? '')) provider.presetId = presetId;
		if (yaml.trim() !== '') provider.definition = yaml;
		if (Object.keys(credentials).length > 0) provider.credentials = credentials;
		await onSubmit({ mode: 'edit', id: providerToEdit.id, provider });
	}
</script>

<ResponsiveDialog.Root
	bind:open
	variant="sheet"
	title={isEditMode ? m.edit_provider() : m.common_add_button({ resource: m.provider() })}
	description={isEditMode ? (providerToEdit?.name ?? '') : m.provider_form_description()}
	contentClass="sm:max-w-xl"
>
	<form onsubmit={preventDefault(handleSubmit)} oninput={resetTest} class="grid gap-5 pt-1 pb-6">
		<div class="grid gap-4">
			<div>
				<Label for="provider-name">{m.common_name()}</Label>
				<Input
					id="provider-name"
					type="text"
					class="mt-2"
					placeholder={m.common_name_placeholder()}
					bind:value={formInputs.name.value}
				/>
				{#if formInputs.name.error}
					<p class="mt-1 text-sm text-destructive">{formInputs.name.error}</p>
				{/if}
			</div>

			<SelectWithLabel
				id="provider-preset"
				label={m.preset()}
				description={m.preset_description()}
				value={choice}
				options={choiceOptions}
				disabled={presetsQuery.isPending}
				placeholder={presetsQuery.isPending ? m.common_loading() : m.common_select_option()}
				onValueChange={handleChoiceChange}
			/>
			{#if presetsQuery.error}
				<p class="text-sm text-destructive">{extractApiErrorMessage(presetsQuery.error)}</p>
			{/if}

			{#if choice === CUSTOM}
				<div>
					<Label for="provider-definition">{m.definition()}</Label>
					<Textarea
						id="provider-definition"
						rows={12}
						mono
						class="mt-2"
						placeholder={isEditMode ? m.definition_keep_placeholder() : m.definition_placeholder()}
						bind:value={customYaml}
						oninput={handleYamlInput}
						onblur={() => void validateCustomDefinition()}
					/>
					{#if validating}
						<p class="mt-1 text-xs text-muted-foreground">{m.common_loading()}</p>
					{:else if definitionError}
						<p class="mt-1 text-sm whitespace-pre-wrap text-destructive">{definitionError}</p>
					{/if}
				</div>
			{:else if definitionError}
				<p class="text-sm text-destructive">{definitionError}</p>
			{/if}
		</div>

		{#if activeDefinition && (activeDefinition.inputs.length > 0 || activeDefinition.credentials.length > 0)}
			<div class="grid gap-4 border-t border-border/50 pt-5">
				{#each activeDefinition.inputs.filter((field) => fieldVisible(activeDefinition, field)) as field (field.key)}
					{@render definitionField(field, 'inputs')}
				{/each}
				{#each
					activeDefinition.credentials.filter((field) => fieldVisible(activeDefinition, field)) as field (field.key)
				}
					{@render definitionField(field, 'credentials')}
				{/each}
			</div>
		{/if}

		<div class="grid gap-4 border-t border-border/50 pt-5 sm:grid-cols-2">
			<div>
				<Label for="provider-path">
					{m.path()}{#if activeDefinition?.pathRequired}<span class="ml-0.5 text-destructive">*</span>{/if}
				</Label>
				<Input
					id="provider-path"
					type="text"
					mono
					class="mt-2"
					placeholder={m.path_placeholder()}
					bind:value={formInputs.path.value}
				/>
				<p class="mt-1 text-xs text-muted-foreground">{m.path_description()}</p>
				{#if formInputs.path.error}
					<p class="mt-1 text-sm text-destructive">{formInputs.path.error}</p>
				{/if}
			</div>

			<div>
				<Label for="provider-key-prefix">{m.key_prefix()}</Label>
				<Input
					id="provider-key-prefix"
					type="text"
					mono
					class="mt-2"
					placeholder={m.key_prefix_placeholder()}
					bind:value={formInputs.keyPrefix.value}
				/>
				<p class="mt-1 text-xs text-muted-foreground">{m.key_prefix_description()}</p>
			</div>
		</div>

		<div class="grid gap-4 border-t border-border/50 pt-5">
			<SwitchWithLabel
				id="provider-enabled"
				label={m.common_enabled()}
				description={m.provider_enabled_description()}
				bind:checked={formInputs.enabled.value}
			/>

			<SwitchWithLabel
				id="provider-inject"
				label={m.inject_into_all_containers()}
				description={m.inject_into_all_containers_description()}
				bind:checked={formInputs.injectIntoContainers.value}
			/>

			<EnvironmentScopeSelect
				{environments}
				bind:scope={formInputs.scope.value}
				bind:selected={formInputs.environmentIds.value}
				bind:error={formInputs.environmentIds.error}
			/>
		</div>

		<div class="grid gap-2 border-t border-border/50 pt-5">
			<ArcaneButton action="test" tone="outline" type="button" class="w-fit" loading={testing} onclick={handleTest} />
			{#if testError}
				<p class="text-sm whitespace-pre-wrap text-destructive">{testError}</p>
			{:else if testResult}
				<div class="rounded-md border border-border/50">
					<p class="px-3 py-2 text-sm font-medium">
						{testResult.keyCount === 1 ? m.count_keys_found_one() : m.count_keys_found({ count: testResult.keyCount })}
					</p>
					{#if testResult.keys.length > 0}
						<div class="flex max-h-48 flex-wrap gap-1 overflow-y-auto border-t border-border/50 px-3 py-2">
							{#each testResult.keys as key (key)}
								<Badge variant="outline" size="sm"><span class="font-mono">{key}</span></Badge>
							{/each}
						</div>
					{/if}
					{#if testResult.skippedKeyCount > 0}
						<p class="border-t border-border/50 px-3 py-2 text-xs text-muted-foreground">
							{testResult.skippedKeyCount === 1
								? m.count_keys_skipped_one()
								: m.count_keys_skipped({ count: testResult.skippedKeyCount })}
						</p>
					{/if}
				</div>
			{/if}
		</div>
	</form>

	{#snippet footer()}
		<SheetFooterActions
			bind:open
			cancelDisabled={isLoading}
			editing={isEditMode}
			submitDisabled={isLoading || validating}
			submitLoading={isLoading}
			onSubmit={handleSubmit}
			submitLabel={isEditMode ? m.common_save_changes() : m.common_add()}
		/>
	{/snippet}
</ResponsiveDialog.Root>

{#snippet definitionField(field: ProviderField, kind: 'inputs' | 'credentials')}
	{const id = $derived(`provider-${kind}-${field.key}`)}
	{const error = $derived(fieldError(kind, field.key))}
	<div>
		{#if kind === 'inputs' && field.options && field.options.length > 0}
			<SelectWithLabel
				{id}
				label={field.label}
				description={field.description}
				value={formInputs.inputs.value[field.key]?.trim() || field.default || ''}
				options={field.options}
				onValueChange={(value) => {
					formInputs.inputs.value[field.key] = value;
					resetTest();
				}}
			/>
		{:else}
			<Label for={id}>{field.label}</Label>
			{#if kind === 'credentials'}
				<Input
					{id}
					type="password"
					mono
					class="mt-2"
					autocomplete="off"
					placeholder={
						credentialIsSet(field) ? m.secret_value_placeholder() : (field.placeholder ?? field.default ?? '')
					}
					disabled={formInputs.clearedCredentials.value[field.key] ?? false}
					bind:value={
						() => formInputs.credentials.value[field.key] ?? '',
						(value) => (formInputs.credentials.value[field.key] = value)
					}
				/>
				{#if credentialIsSaved(field) && !field.required}
					<div class="mt-2">
						<SwitchWithLabel
							id={`${id}-clear`}
							label={m.clear_saved_value()}
							bind:checked={
								() => formInputs.clearedCredentials.value[field.key] ?? false,
								(value) => {
									formInputs.clearedCredentials.value[field.key] = value;
									resetTest();
								}
							}
						/>
					</div>
				{/if}
			{:else}
				{const Field = $derived(field.multiline ? Textarea : Input)}
				<Field
					{id}
					rows={field.multiline ? 4 : undefined}
					mono
					class="mt-2"
					placeholder={field.placeholder ?? field.default ?? ''}
					bind:value={
						() => formInputs.inputs.value[field.key] ?? '', (value) => (formInputs.inputs.value[field.key] = value)
					}
				/>
			{/if}
			{#if field.description}
				<p class="mt-1 text-xs text-muted-foreground">{field.description}</p>
			{/if}
		{/if}
		{#if error}
			<p class="mt-1 text-sm text-destructive">{error}</p>
		{/if}
	</div>
{/snippet}
