<script lang="ts">
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import KeyValueEditor from '#lib/components/form/key-value-editor.svelte';
	import TextInputWithLabel from '#lib/components/form/text-input-with-label.svelte';
	import LabelsField from '#lib/components/sheets/labels-field.svelte';
	import { describeExisting } from '#lib/components/sheets/sheet-description.js';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import * as Accordion from '#lib/components/ui/accordion/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { podmanService } from '#lib/services/podman-service.js';
	import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';
	import type { PodmanSecret, PodmanSecretCreateResponse } from '#lib/types/podman.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { destinationEnvironmentId, type EnvironmentRow } from '#lib/utils/environments.js';
	import { keyValueRowsToRecord, recordToKeyValueRows } from '#lib/utils/form-parsers.js';
	import { preventDefault } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		open = $bindable(false),
		environments,
		existing,
		onSaved
	}: {
		open: boolean;
		environments: EnvironmentRef[];
		existing: EnvironmentRow<PodmanSecret> | null;
		onSaved: () => Promise<void>;
	} = $props();

	const initial = untrack(() => existing?.spec);
	let pickedEnvironmentId = $state('');
	let name = $state(initial?.name ?? '');
	let driver = $state(initial?.driver.name ?? '');
	let driverOptions = $state(recordToKeyValueRows(initial?.driver.options));
	let labels = $state(recordToKeyValueRows(initial?.labels));
	let value = $state('');
	let submitting = $state(false);
	// The button stays disabled until the form is valid, so a field reports its error once the user leaves it.
	const touched = $state({ name: false, value: false });

	const environmentId = $derived(
		existing?.environmentId ?? destinationEnvironmentId(pickedEnvironmentId, 'podman-secrets:create', environments)
	);
	const canManage = $derived(
		hasPermission(existing ? 'podman-secrets:update' : 'podman-secrets:create', environmentId)
	);
	const valueLabel = $derived(existing ? m.podman_secrets_new_value_label() : m.value());

	// createForm trims every string, which would change the stored value, so this sheet parses its own state.
	const formSchema = z.object({
		name: z
			.string()
			.trim()
			.min(1, { error: () => m.swarm_secrets_name_required() }),
		value: z.string().min(1, { error: () => m.common_field_required({ field: valueLabel }) }),
		driver: z.string().trim()
	});
	const validation = $derived(formSchema.safeParse({ name, value, driver }));
	const errors = $derived(validation.error ? z.flattenError(validation.error).fieldErrors : {});

	const description = $derived(
		existing
			? describeExisting(
					[existing.spec.name, existing.environmentName, existing.spec.driver.name],
					existing.createdAt,
					existing.updatedAt
				)
			: m.podman_secrets_subtitle()
	);

	async function handleSubmit() {
		if (!validation.success) return;
		const values = validation.data;
		const request = {
			data: values.value,
			driver: values.driver || undefined,
			driverOptions: keyValueRowsToRecord(driverOptions),
			labels: keyValueRowsToRecord(labels)
		};
		const resourceName = `${m.swarm_secret()} "${values.name}"`;
		submitting = true;
		let saved: Promise<PodmanSecret | PodmanSecretCreateResponse>;
		if (existing) {
			saved = podmanService.updateSecret(values.name, request, environmentId);
		} else {
			saved = podmanService.createSecret({ ...request, name: values.name }, environmentId);
		}
		await handleApiResultWithCallbacks({
			result: await tryCatch(saved),
			message: existing ? m.common_update_failed({ resource: resourceName }) : m.swarm_secrets_create_failed(),
			setLoadingState: (loading) => (submitting = loading),
			onSuccess: async () => {
				toast.success(
					existing
						? m.common_update_success({ resource: resourceName })
						: m.swarm_secrets_create_success({ name: values.name })
				);
				await onSaved();
			}
		});
	}
</script>

<ResponsiveDialog.Root
	bind:open
	variant="sheet"
	title={existing ? m.swarm_secrets_edit_title() : m.create_secret()}
	{description}
	contentClass="sm:max-w-150"
>
	<form novalidate onsubmit={preventDefault(handleSubmit)} class="grid gap-4 py-6">
		{#if !existing}
			<EnvironmentDestinationSelect
				bind:value={() => environmentId, (next) => (pickedEnvironmentId = next)}
				permission="podman-secrets:create"
				{environments}
				variant="field"
			/>
		{/if}

		<TextInputWithLabel
			id="podman-secret-name"
			label={m.common_name()}
			placeholder={m.swarm_secrets_name_placeholder()}
			bind:value={name}
			error={touched.name ? errors.name?.[0] : undefined}
			onblur={() => (touched.name = true)}
			helpText={existing ? m.swarm_secrets_name_locked() : undefined}
			disabled={!!existing || submitting || !canManage}
			required={!existing}
		/>

		<div class="space-y-2.5">
			<Label for="podman-secret-value">{valueLabel}<span class="ml-0.5 text-destructive">*</span></Label>
			<Textarea
				id="podman-secret-value"
				rows={6}
				mono
				size="sm"
				required
				autocomplete="off"
				spellcheck={false}
				bind:value
				placeholder={existing ? m.podman_secrets_new_value_placeholder() : m.swarm_secrets_data_placeholder()}
				disabled={submitting || !canManage}
				aria-invalid={touched.value && !!errors.value}
				onblur={() => (touched.value = true)}
			/>
			{#if touched.value && errors.value}
				<p class="text-xs font-medium text-destructive">{errors.value[0]}</p>
			{/if}
			<p class="text-xs text-muted-foreground">
				{existing ? m.podman_secrets_new_value_help() : m.swarm_secrets_value_help()}
			</p>
		</div>

		<Accordion.Root type="single">
			<Accordion.Item value="advanced">
				<Accordion.Trigger>{m.swarm_cluster_advanced_settings()}</Accordion.Trigger>
				<Accordion.Content>
					<div class="space-y-4 pt-4">
						<TextInputWithLabel
							id="podman-secret-driver"
							label={m.common_driver()}
							placeholder={m.podman_secrets_driver_placeholder()}
							bind:value={driver}
							disabled={submitting || !canManage}
						/>

						<div class="space-y-2.5">
							<Label>{m.common_driver_options()}</Label>
							<KeyValueEditor
								bind:rows={driverOptions}
								keyPlaceholder={m.podman_secrets_driver_option_key_placeholder()}
								valuePlaceholder={m.podman_secrets_driver_option_value_placeholder()}
								disabled={submitting || !canManage}
							/>
						</div>

						<LabelsField bind:rows={labels} resource={m.swarm_secret()} disabled={submitting || !canManage} />
					</div>
				</Accordion.Content>
			</Accordion.Item>
		</Accordion.Root>
	</form>

	{#snippet footer()}
		<SheetFooterActions
			bind:open
			cancelDisabled={submitting}
			showSubmit={canManage}
			editing={!!existing}
			submitDisabled={submitting || !validation.success}
			submitLoading={submitting}
			onSubmit={handleSubmit}
			submitLabel={existing ? m.common_save_changes() : m.create_secret()}
		/>
	{/snippet}
</ResponsiveDialog.Root>
