<script lang="ts">
	import { untrack } from 'svelte';
	import { z } from 'zod/v4';

	import TextInputWithLabel from '#lib/components/form/text-input-with-label.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { AlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { Volume } from '#lib/types/volume.js';
	import { getManagedByLabel } from '#lib/utils/docker.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';

	let {
		open = $bindable(false),
		volume,
		isLoading,
		onSubmit
	}: {
		open: boolean;
		volume: Volume | null;
		isLoading: boolean;
		onSubmit: (newName: string) => void;
	} = $props();

	const schema = z.object({
		newName: z
			.string()
			.trim()
			.min(1, m.volume_name_required())
			.refine((name) => name !== volume?.name, m.volumes_rename_same_name())
	});
	const form = createForm(schema, { newName: untrack(() => volume?.name ?? '') });

	const isManaged = $derived(Boolean(getManagedByLabel(volume?.labels)));
	const canRename = $derived(volume !== null && schema.safeParse(form.data()).success);

	function handleOpenChange(isOpen: boolean) {
		if (!isOpen) form.inputs.newName.error = null;
	}

	function submit() {
		const data = form.validate();
		if (data) onSubmit(data.newName);
	}
</script>

<ResponsiveDialog.Root
	bind:open
	onOpenChange={handleOpenChange}
	title={m.volumes_rename_title()}
	description={m.volumes_rename_description()}
	contentClass="sm:max-w-125"
>
	<form id="rename-volume-form" onsubmit={preventDefault(submit)} class="space-y-4 py-4">
		<TextInputWithLabel
			id="rename-volume-name"
			bind:value={form.inputs.newName.value}
			label={m.volumes_rename_new_name()}
			error={form.inputs.newName.error}
			disabled={isLoading}
			autocomplete="off"
		/>

		{#if isManaged}
			<Alert.Root variant="warning">
				<AlertIcon class="size-4" />
				<Alert.Title>{m.volumes_rename_managed_warning_title()}</Alert.Title>
				<Alert.Description>{m.volumes_rename_managed_warning_description()}</Alert.Description>
			</Alert.Root>
		{/if}
	</form>

	{#snippet footer()}
		<SheetFooterActions
			onCancel={() => (open = false)}
			cancelDisabled={isLoading}
			submitAction="edit"
			submitLabel={m.rename()}
			submitForm="rename-volume-form"
			submitLoading={isLoading}
			submitDisabled={!canRename || isLoading}
		/>
	{/snippet}
</ResponsiveDialog.Root>
