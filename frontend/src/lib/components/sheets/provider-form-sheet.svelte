<script lang="ts">
	import { createQuery, hashKey } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import SwitchWithLabel from '#lib/components/form/labeled-switch.svelte';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import EnvironmentScopeSelect from '#lib/components/sheets/environment-scope-select.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { providerPresetsQuery } from '#lib/query/providers.js';
	import { providerService } from '#lib/services/provider-service.js';
	import type { Environment } from '#lib/types/environment.js';
	import type {
		Provider,
		ProviderDefinition,
		ProviderField,
		ProviderInput,
		ProviderTestResult,
		ProviderUpdate
	} from '#lib/types/provider.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { changedFields } from '#lib/utils/payload.js';
	import { preventDefault } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	type ProviderFormPayload =
		| { mode: 'create'; provider: ProviderInput }
		| { mode: 'edit'; id: string; provider: ProviderUpdate };

	const CUSTOM = '__custom';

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

	let name = $state(untrack(() => providerToEdit?.name ?? ''));
	let pickedChoice = $state('');
	let customYaml = $state('');
	let customDefinition = $state.raw<ProviderDefinition | null>(null);
	let definitionError = $state<string | null>(null);
	let validating = $state(false);
	let validationRun = 0;
	let inputValues = $state<Record<string, string>>(untrack(() => ({ ...providerToEdit?.inputs })));
	let credentialValues = $state<Record<string, string>>({});
	let clearedCredentials = $state<Record<string, boolean>>({});
	let path = $state(untrack(() => providerToEdit?.path ?? ''));
	let keyPrefix = $state(untrack(() => providerToEdit?.keyPrefix ?? ''));
	let enabled = $state(untrack(() => providerToEdit?.enabled ?? true));
	let injectIntoContainers = $state(untrack(() => providerToEdit?.injectIntoContainers ?? false));
	let scope = $state<'all' | 'specific'>(
		untrack(() => {
			if (providerToEdit && !providerToEdit.allEnvironments && providerToEdit.environmentIds.length > 0)
				return 'specific';
			return 'all';
		})
	);
	let selectedEnvIds = $state.raw<string[]>(untrack(() => [...(providerToEdit?.environmentIds ?? [])]));
	let scopeError = $state<string | null>(null);
	let nameError = $state<string | null>(null);
	let pathError = $state<string | null>(null);
	let fieldErrors = $state.raw<Record<string, string>>({});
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

	const activeDefinition = $derived.by(() => {
		if (choice === CUSTOM) {
			if (customDefinition) return customDefinition;
			return providerToEdit && !providerToEdit.presetId && customYaml.trim() === '' ? providerToEdit.definition : null;
		}
		const preset = presets.find((entry) => entry.definition.id === choice);
		if (preset) return preset.definition;
		return providerToEdit?.presetId === choice ? providerToEdit.definition : null;
	});

	function inputChanged(key: string): boolean {
		return (inputValues[key] ?? '').trim() !== (providerToEdit?.inputs?.[key] ?? '');
	}

	function definitionHash(definition: ProviderDefinition): string {
		return hashKey([{ ...definition, icon: undefined, iconLight: undefined, iconDark: undefined }]);
	}

	const dropsSavedCredentials = $derived.by(() => {
		if (!providerToEdit) return false;
		if (choice !== (providerToEdit.presetId || CUSTOM)) return true;
		if (choice === CUSTOM && customYaml.trim() !== '') {
			if (!customDefinition) return true;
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
			customDefinition = null;
			definitionError = null;
			return null;
		}
		validating = true;
		const result = await tryCatch(providerService.validateDefinition(customYaml));
		if (run !== validationRun) return null;
		validating = false;
		if (result.error) {
			customDefinition = null;
			definitionError = extractApiErrorMessage(result.error);
			return null;
		}
		customDefinition = result.data;
		definitionError = null;
		return result.data;
	}

	function handleChoiceChange(value: string) {
		const previous = presets.find((entry) => entry.definition.id === choice);
		pickedChoice = value;
		fieldErrors = {};
		definitionError = null;
		resetTest();
		if (value === CUSTOM && customYaml.trim() === '' && previous) {
			customYaml = previous.source;
			void validateCustomDefinition();
		}
	}

	function handleYamlInput() {
		validationRun += 1;
		validating = false;
		customDefinition = null;
		definitionError = null;
	}

	function scopeDto(): Pick<ProviderInput, 'allEnvironments' | 'environmentIds'> {
		if (scope === 'all') return { allEnvironments: true, environmentIds: [] };
		return { allEnvironments: false, environmentIds: [...selectedEnvIds] };
	}

	function effectiveInputValue(definition: ProviderDefinition, key: string): string {
		const raw = (inputValues[key] ?? '').trim();
		if (raw !== '') return raw;
		return definition.inputs.find((entry) => entry.key === key)?.default ?? '';
	}

	function fieldVisible(definition: ProviderDefinition, field: ProviderField): boolean {
		if (!field.when) return true;
		return Object.entries(field.when).every(([key, expected]) => effectiveInputValue(definition, key) === expected);
	}

	function buildInput(definition: ProviderDefinition): ProviderInput {
		const inputs: Record<string, string> = {};
		for (const field of definition.inputs) {
			const value = inputValues[field.key]?.trim();
			if (value && fieldVisible(definition, field)) inputs[field.key] = value;
		}
		return {
			name: name.trim(),
			presetId: choice === CUSTOM ? '' : choice,
			definition: choice === CUSTOM ? customYaml : '',
			inputs,
			credentials: Object.fromEntries(
				definition.credentials
					.filter(
						(field) =>
							fieldVisible(definition, field) &&
							((credentialValues[field.key] ?? '') !== '' || clearedCredentials[field.key])
					)
					.map((field) => [field.key, clearedCredentials[field.key] ? '' : (credentialValues[field.key] ?? '')])
			),
			path: path.trim(),
			keyPrefix: keyPrefix.trim(),
			injectIntoContainers,
			enabled,
			...scopeDto()
		};
	}

	async function resolveDefinition(): Promise<ProviderDefinition | null> {
		if (choice === CUSTOM && customYaml.trim() !== '' && !customDefinition) {
			return validateCustomDefinition();
		}
		if (!activeDefinition) {
			definitionError = m.common_field_required({ field: m.definition() });
		}
		return activeDefinition;
	}

	function validateFields(definition: ProviderDefinition): boolean {
		const errors: Record<string, string> = {};
		for (const field of definition.inputs) {
			if (!fieldVisible(definition, field)) continue;
			if (field.required && effectiveInputValue(definition, field.key) === '') {
				errors[`input:${field.key}`] = m.common_field_required({ field: field.label });
			}
		}
		for (const field of definition.credentials) {
			if (!fieldVisible(definition, field)) continue;
			const empty = (credentialValues[field.key] ?? '') === '';
			if (field.required && !field.default && !credentialIsSet(field) && empty) {
				errors[`credential:${field.key}`] = m.common_field_required({ field: field.label });
			} else if (dropsSavedCredentials && credentialIsSaved(field) && empty && !clearedCredentials[field.key]) {
				errors[`credential:${field.key}`] = m.enter_saved_value_again_or_clear();
			}
		}
		fieldErrors = errors;
		return Object.keys(errors).length === 0;
	}

	function validateScope(): boolean {
		scopeError = scope === 'specific' && selectedEnvIds.length === 0 ? m.select_at_least_one_environment() : null;
		return !scopeError;
	}

	async function handleTest() {
		resetTest();
		const run = testRun;
		const definition = await resolveDefinition();
		if (!definition || run !== testRun) return;
		testing = true;
		const result = await tryCatch(providerService.test({ ...buildInput(definition), id: providerToEdit?.id }));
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
		nameError = name.trim() === '' ? m.common_field_required({ field: m.common_name() }) : null;
		const scopeValid = validateScope();
		const definition = await resolveDefinition();
		if (!definition) return;
		const fieldsValid = validateFields(definition);
		pathError = definition.pathRequired && path.trim() === '' ? m.common_field_required({ field: m.path() }) : null;
		if (nameError || pathError || !scopeValid || !fieldsValid) return;

		const input = buildInput(definition);
		if (!providerToEdit) {
			await onSubmit({ mode: 'create', provider: input });
			return;
		}

		const { definition: yaml, credentials, presetId, ...rest } = input;
		const provider: ProviderUpdate = changedFields(providerToEdit, rest);
		if (presetId !== (providerToEdit.presetId ?? '')) provider.presetId = presetId;
		if (yaml.trim() !== '') provider.definition = yaml;
		if (Object.keys(credentials).length > 0) provider.credentials = credentials;
		await onSubmit({ mode: 'edit', id: providerToEdit.id, provider });
	}
</script>

<ResponsiveDialog.Root
	bind:open
	variant="sheet"
	title={isEditMode ? m.edit_provider() : m.create_provider()}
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
					bind:value={name}
				/>
				{#if nameError}
					<p class="mt-1 text-sm text-destructive">{nameError}</p>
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
					{@render definitionField(field, 'input')}
				{/each}
				{#each
					activeDefinition.credentials.filter((field) => fieldVisible(activeDefinition, field)) as field (field.key)
				}
					{@render definitionField(field, 'credential')}
				{/each}
			</div>
		{/if}

		<div class="grid gap-4 border-t border-border/50 pt-5 sm:grid-cols-2">
			<div>
				<Label for="provider-path">
					{m.path()}{#if activeDefinition?.pathRequired}<span class="ml-0.5 text-destructive">*</span>{/if}
				</Label>
				<Input id="provider-path" type="text" mono class="mt-2" placeholder={m.path_placeholder()} bind:value={path} />
				<p class="mt-1 text-xs text-muted-foreground">{m.path_description()}</p>
				{#if pathError}
					<p class="mt-1 text-sm text-destructive">{pathError}</p>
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
					bind:value={keyPrefix}
				/>
				<p class="mt-1 text-xs text-muted-foreground">{m.key_prefix_description()}</p>
			</div>
		</div>

		<div class="grid gap-4 border-t border-border/50 pt-5">
			<SwitchWithLabel
				id="provider-enabled"
				label={m.common_enabled()}
				description={m.provider_enabled_description()}
				bind:checked={enabled}
			/>

			<SwitchWithLabel
				id="provider-inject"
				label={m.inject_into_all_containers()}
				description={m.inject_into_all_containers_description()}
				bind:checked={injectIntoContainers}
			/>

			<EnvironmentScopeSelect {environments} bind:scope bind:selected={selectedEnvIds} bind:error={scopeError} />
		</div>

		<div class="grid gap-2 border-t border-border/50 pt-5">
			<ArcaneButton action="test" tone="outline" type="button" class="w-fit" loading={testing} onclick={handleTest} />
			{#if testError}
				<p class="text-sm whitespace-pre-wrap text-destructive">{testError}</p>
			{:else if testResult}
				<div class="rounded-md border border-border/50">
					<p class="px-3 py-2 text-sm font-medium">{m.count_keys_found({ count: testResult.keyCount })}</p>
					{#if testResult.keys.length > 0}
						<div class="flex max-h-48 flex-wrap gap-1 overflow-y-auto border-t border-border/50 px-3 py-2">
							{#each testResult.keys as key (key)}
								<Badge variant="outline" size="sm"><span class="font-mono">{key}</span></Badge>
							{/each}
						</div>
					{/if}
					{#if testResult.skippedKeyCount > 0}
						<p class="border-t border-border/50 px-3 py-2 text-xs text-muted-foreground">
							{m.count_keys_skipped({ count: testResult.skippedKeyCount })}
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
			submitLabel={isEditMode ? m.common_save_changes() : m.common_add_button({ resource: m.provider() })}
		/>
	{/snippet}
</ResponsiveDialog.Root>

{#snippet definitionField(field: ProviderField, kind: 'input' | 'credential')}
	{const id = $derived(`provider-${kind}-${field.key}`)}
	{const error = $derived(fieldErrors[`${kind}:${field.key}`])}
	<div>
		{#if kind === 'input' && field.options && field.options.length > 0}
			<SelectWithLabel
				{id}
				label={field.label}
				description={field.description}
				value={inputValues[field.key]?.trim() || field.default || ''}
				options={field.options}
				onValueChange={(value) => {
					inputValues[field.key] = value;
					resetTest();
				}}
			/>
		{:else}
			<Label for={id}>{field.label}</Label>
			{#if kind === 'credential'}
				<Input
					{id}
					type="password"
					mono
					class="mt-2"
					autocomplete="off"
					placeholder={
						credentialIsSet(field) ? m.secret_value_placeholder() : (field.placeholder ?? field.default ?? '')
					}
					disabled={clearedCredentials[field.key] ?? false}
					bind:value={() => credentialValues[field.key] ?? '', (value) => (credentialValues[field.key] = value)}
				/>
				{#if credentialIsSaved(field) && !field.required}
					<div class="mt-2">
						<SwitchWithLabel
							id={`${id}-clear`}
							label={m.clear_saved_value()}
							bind:checked={
								() => clearedCredentials[field.key] ?? false,
								(value) => {
									clearedCredentials[field.key] = value;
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
					bind:value={() => inputValues[field.key] ?? '', (value) => (inputValues[field.key] = value)}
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
