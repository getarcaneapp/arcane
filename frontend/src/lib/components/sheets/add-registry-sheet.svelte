<script lang="ts">
	import { createMutation } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import FormInput from '#lib/components/form/form-input.svelte';
	import SwitchWithLabel from '#lib/components/form/labeled-switch.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { AlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';

	let {
		open = $bindable(false),
		plugins,
		communityUrl,
		onSubmit
	}: {
		open: boolean;
		plugins: boolean;
		communityUrl: string;
		onSubmit: (input: { url: string; enabled: boolean }) => Promise<void>;
	} = $props();

	// The server only downloads plugin registries over HTTPS. Template registries can also use HTTP.
	const urlFormat = untrack(() => plugins)
		? z.url({ protocol: /^https$/, error: m.https_url_invalid() })
		: z.url({ protocol: /^https?$/, error: m.http_url_invalid() });

	const formSchema = z.object({
		url: z.string().trim().min(1, m.registry_url_is_required()).pipe(urlFormat),
		enabled: z.boolean()
	});

	const form = createForm(formSchema, {
		url: '',
		enabled: true
	});

	const save = createMutation(() => ({
		mutationFn: onSubmit,
		onSuccess: () => {
			open = false;
			toast.success(m.common_create_success({ resource: m.resource_registry() }));
		}
	}));
	function handleSubmit() {
		if (save.isPending) return;
		const data = form.validate();
		if (data) save.mutate(data);
	}
</script>

<ResponsiveDialog.Root
	bind:open
	dismissible={!save.isPending}
	variant="sheet"
	title={plugins ? m.add_plugin_registry() : m.templates_add_registry_title()}
	description={plugins ? m.add_plugin_registry_description() : m.templates_add_registry_description()}
	contentClass="sm:max-w-125"
>
	<form onsubmit={preventDefault(handleSubmit)} class="grid gap-4 py-6">
		<FormInput
			label={m.templates_registry_url_label()}
			type="text"
			placeholder={communityUrl}
			description={m.templates_registry_url_description()}
			bind:input={form.inputs.url}
		/>

		<SwitchWithLabel
			id="enabledSwitch"
			label={m.templates_enable_registry_label()}
			description={plugins ? m.enable_plugin_registry_description() : m.templates_enable_registry_description()}
			bind:checked={form.inputs.enabled.value}
		/>

		{#if save.error}
			<Alert.Root variant="destructive-subtle">
				<AlertIcon class="size-4" />
				<Alert.Title>{m.templates_registry_validation_error_title()}</Alert.Title>
				<Alert.Description>{extractApiErrorMessage(save.error)}</Alert.Description>
			</Alert.Root>
		{/if}
	</form>

	{#snippet footer()}
		<SheetFooterActions
			bind:open
			cancelDisabled={save.isPending}
			submitDisabled={save.isPending}
			submitLoading={save.isPending}
			onSubmit={handleSubmit}
			submitLabel={m.templates_add_registry_button()}
		/>
	{/snippet}
</ResponsiveDialog.Root>
