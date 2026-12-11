<script lang="ts">
	import { untrack } from 'svelte';
	import { z } from 'zod/v4';

	import SwitchWithLabel from '#lib/components/form/labeled-switch.svelte';
	import EnvironmentScopeSelect from '#lib/components/sheets/environment-scope-select.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import type { GlobalVariable } from '#lib/types/env.js';
	import type { Environment } from '#lib/types/environment.js';
	import type { GlobalVariableCreate, GlobalVariableUpdate } from '#lib/types/ui/env.js';
	import { applyApiFieldError, extractApiErrorMessage } from '#lib/utils/api.js';
	import { parseEnvText, normalizeVariableKeyInput } from '#lib/utils/env-file.js';
	import { changedFields } from '#lib/utils/payload.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';

	type VariableFormPayload =
		| { mode: 'create'; variable: GlobalVariableCreate }
		| { mode: 'edit'; id: string; variable: GlobalVariableUpdate }
		| { mode: 'bulk'; variables: GlobalVariableCreate[] };

	let {
		open = $bindable(false),
		variableToEdit = $bindable(null),
		environments,
		existingVariables = [],
		defaultSecret = false,
		isLoading = false,
		onSubmit
	}: {
		open: boolean;
		variableToEdit: GlobalVariable | null;
		environments: Environment[];
		existingVariables?: GlobalVariable[];
		defaultSecret?: boolean;
		isLoading?: boolean;
		onSubmit: (payload: VariableFormPayload) => Promise<Error | null>;
	} = $props();

	const isEditMode = $derived(!!variableToEdit);
	const isSecretForm = $derived(variableToEdit ? variableToEdit.isSecret : defaultSecret);

	let entryMode = $state<'single' | 'bulk'>('single');
	let scope = $state<'all' | 'specific'>(
		untrack(() => {
			if (variableToEdit && !variableToEdit.allEnvironments && variableToEdit.environmentIds.length > 0) return 'specific';
			return 'all';
		})
	);
	let selectedEnvIds = $state<string[]>(untrack(() => [...(variableToEdit?.environmentIds ?? [])]));
	let scopeError = $state<string | null>(null);
	let bulkText = $state('');
	let bulkSecret = $state(untrack(() => defaultSecret));
	let bulkInject = $state(false);
	let bulkError = $state<string | null>(null);

	// Mirrors the backend conflict rule: a key may exist once per overlapping
	// scope. The same key as both an all-environments variable and an
	// env-scoped variable is the override mechanism and is allowed.
	function scopeConflicts(candidateKey: string): boolean {
		const normalized = candidateKey.trim().toUpperCase();
		const candidateAll = scope === 'all';
		return existingVariables.some((existing) => {
			if (variableToEdit && existing.id === variableToEdit.id) return false;
			if (existing.key.toUpperCase() !== normalized) return false;
			if (candidateAll !== existing.allEnvironments) return false;
			if (candidateAll) return true;
			return existing.environmentIds.some((id) => selectedEnvIds.includes(id));
		});
	}

	const formSchema = untrack(() => {
		const wasSecret = variableToEdit?.isSecret ?? false;

		return z
			.object({
				key: z
					.string()
					.min(1, m.common_field_required({ field: m.key() }))
					.refine((key) => !scopeConflicts(key), m.variables_duplicate_keys_error()),
				value: z.string(),
				isSecret: z.boolean(),
				injectIntoContainers: z.boolean()
			})
			.superRefine((data, ctx) => {
				// A stored secret is never sent back to the client, so turning the
				// secret flag off requires the user to provide a readable value.
				if (wasSecret && !data.isSecret && data.value.trim() === '') {
					ctx.addIssue({ code: 'custom', path: ['value'], message: m.secret_new_value_required() });
				}
			});
	});

	const formData = untrack(() => {
		let value = '';
		if (variableToEdit && !variableToEdit.isSecret) value = variableToEdit.value;
		return {
			key: variableToEdit?.key ?? '',
			value,
			isSecret: variableToEdit?.isSecret ?? defaultSecret,
			injectIntoContainers: variableToEdit?.injectIntoContainers ?? false
		};
	});

	const form = createForm<typeof formSchema>(formSchema, formData);
	let inputs = $derived(form.inputs);

	const parsed = $derived(parseEnvText(bulkText));

	const bulkDuplicateKeys = $derived.by(() => {
		// Entries in one paste share a single scope, so repeats within the batch
		// always conflict; against existing variables the check is scope-aware.
		const keys = parsed.entries.map((entry) => entry.key);
		return [...new Set(keys.filter((key, index) => keys.indexOf(key) < index || scopeConflicts(key)))];
	});

	function validateScope(): boolean {
		scopeError = scope === 'specific' && selectedEnvIds.length === 0 ? m.select_at_least_one_environment() : null;
		return !scopeError;
	}

	function scopeDto(): Pick<GlobalVariable, 'allEnvironments' | 'environmentIds'> {
		if (scope === 'all') return { allEnvironments: true, environmentIds: [] };
		return { allEnvironments: false, environmentIds: [...selectedEnvIds] };
	}

	async function handleSubmit() {
		const scopeValid = validateScope();

		if (entryMode === 'bulk' && !isEditMode) {
			bulkError = null;
			if (parsed.entries.length === 0) {
				bulkError = m.paste_env_empty_preview();
			} else if (bulkDuplicateKeys.length > 0) {
				bulkError = m.variables_duplicate_keys_error();
			}
			if (bulkError || !scopeValid) return;

			const error = await onSubmit({
				mode: 'bulk',
				variables: parsed.entries.map((entry) => ({
					key: entry.key,
					value: entry.value,
					isSecret: bulkSecret,
					injectIntoContainers: bulkInject,
					...scopeDto()
				}))
			});
			if (error) bulkError = extractApiErrorMessage(error);
			return;
		}

		const data = form.validate();
		if (!data || !scopeValid) return;

		const variable = {
			key: data.key,
			value: data.value,
			isSecret: data.isSecret,
			injectIntoContainers: data.injectIntoContainers,
			...scopeDto()
		};
		if (isEditMode && variableToEdit) {
			applyApiFieldError(
				inputs,
				await onSubmit({ mode: 'edit', id: variableToEdit.id, variable: changedFields(variableToEdit, variable) })
			);
			return;
		}
		applyApiFieldError(inputs, await onSubmit({ mode: 'create', variable }));
	}
	const dialogTitle = $derived.by(() => {
		if (isEditMode) {
			return isSecretForm ? m.edit_secret() : m.edit_variable();
		}
		return isSecretForm ? m.create_secret() : m.create_variable();
	});

	const submitLabel = $derived.by(() => {
		if (isEditMode) {
			return m.common_save_changes();
		}
		return m.common_add_button({ resource: isSecretForm ? m.secret() : m.variable() });
	});
</script>

<ResponsiveDialog.Root
	bind:open
	variant="sheet"
	title={dialogTitle}
	description={isEditMode ? (variableToEdit?.key ?? '') : m.common_add_description()}
	contentClass="sm:max-w-135"
>
	<form onsubmit={preventDefault(handleSubmit)} class="grid gap-4 py-6">
		{#if !isEditMode}
			<div class="inline-flex w-fit items-center gap-1 rounded-lg border border-border/50 bg-muted/30 p-1">
				<Button
					type="button"
					size="sm"
					variant={entryMode === 'single' ? 'secondary' : 'ghost'}
					class="h-7"
					onclick={() => (entryMode = 'single')}
				>
					{m.single()}
				</Button>
				<Button
					type="button"
					size="sm"
					variant={entryMode === 'bulk' ? 'secondary' : 'ghost'}
					class="h-7"
					onclick={() => (entryMode = 'bulk')}
				>
					{m.paste_env()}
				</Button>
			</div>
		{/if}

		{#if entryMode === 'bulk' && !isEditMode}
			<div>
				<Label for="variable-bulk-text">{m.paste_env_content()}</Label>
				<Textarea
					id="variable-bulk-text"
					rows={10}
					mono
					class="mt-2"
					placeholder={m.paste_env_placeholder()}
					bind:value={bulkText}
				/>
			</div>

			<div class="rounded-md border border-border/50">
				{#if parsed.entries.length === 0}
					<p class="px-3 py-4 text-sm text-muted-foreground">{m.paste_env_empty_preview()}</p>
				{:else}
					<ul class="max-h-48 divide-y divide-border/50 overflow-y-auto">
						{#each parsed.entries as entry (entry)}
							<li class="flex items-center gap-3 px-3 py-1.5 text-sm">
								<span class="font-mono font-medium">{entry.key}</span>
								<span class="min-w-0 flex-1 truncate text-right font-mono text-muted-foreground">
									{bulkSecret ? '••••••••' : entry.value}
								</span>
							</li>
						{/each}
					</ul>
				{/if}
			</div>

			<div class="text-xs text-muted-foreground">
				<span>{m.count_parsed({ count: parsed.entries.length })}</span>
				{#if parsed.invalidLines.length > 0}
					<span> &middot; {m.count_lines_could_not_be_parsed({ count: parsed.invalidLines.length })}</span>
				{/if}
			</div>

			{#if bulkDuplicateKeys.length > 0}
				<p class="text-sm text-destructive">
					{m.variables_duplicate_keys_error()} ({bulkDuplicateKeys.join(', ')})
				</p>
			{:else if bulkError}
				<p class="text-sm text-destructive">{bulkError}</p>
			{/if}

			<SwitchWithLabel
				id="variable-bulk-secret"
				label={m.secret()}
				description={m.secret_description()}
				bind:checked={bulkSecret}
			/>

			<SwitchWithLabel
				id="variable-bulk-inject"
				label={m.inject_into_all_containers()}
				description={m.inject_into_all_containers_description()}
				bind:checked={bulkInject}
			/>

			<EnvironmentScopeSelect {environments} bind:scope bind:selected={selectedEnvIds} bind:error={scopeError} />
		{:else}
			<div>
				<Label for="variable-key">{m.key()}</Label>
				<Input
					id="variable-key"
					type="text"
					mono
					class="mt-2"
					placeholder={m.key_placeholder()}
					bind:value={inputs.key.value}
					oninput={(e) => normalizeVariableKeyInput(e, (value) => (inputs.key.value = value))}
				/>
				{#if inputs.key.error}
					<p class="mt-1 text-sm text-destructive">{inputs.key.error}</p>
				{/if}
			</div>

			<div>
				<Label for="variable-value">{m.value()}</Label>
				<Textarea
					id="variable-value"
					rows={3}
					mono
					class="mt-2"
					placeholder={variableToEdit?.isSecret ? m.secret_value_placeholder() : m.value_placeholder()}
					bind:value={inputs.value.value}
				/>
				{#if inputs.value.error}
					<p class="mt-1 text-sm text-destructive">{inputs.value.error}</p>
				{/if}
			</div>

			<SwitchWithLabel
				id="variable-secret"
				label={m.secret()}
				description={m.secret_description()}
				bind:checked={inputs.isSecret.value}
			/>

			<SwitchWithLabel
				id="variable-inject"
				label={m.inject_into_all_containers()}
				description={m.inject_into_all_containers_description()}
				bind:checked={inputs.injectIntoContainers.value}
			/>

			<EnvironmentScopeSelect {environments} bind:scope bind:selected={selectedEnvIds} bind:error={scopeError} />
		{/if}
	</form>

	{#snippet footer()}
		<SheetFooterActions
			bind:open
			cancelDisabled={isLoading}
			submitAction={isEditMode ? 'save' : 'create'}
			submitDisabled={isLoading}
			submitLoading={isLoading}
			onSubmit={handleSubmit}
			{submitLabel}
		/>
	{/snippet}
</ResponsiveDialog.Root>
