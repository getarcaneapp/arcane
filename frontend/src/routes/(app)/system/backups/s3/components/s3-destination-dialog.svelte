<script lang="ts">
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import FormInput from '#lib/components/form/form-input.svelte';
	import LabeledSwitch from '#lib/components/form/labeled-switch.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { s3DestinationService } from '#lib/services/s3-destination-service.js';
	import type { S3Destination } from '#lib/types/backup.js';
	import type { S3DestinationCreate } from '#lib/types/ui/backup.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		open = $bindable(),
		destination,
		saving,
		onSubmit
	}: {
		open: boolean;
		destination: S3Destination | null;
		saving: boolean;
		onSubmit: (input: Required<S3DestinationCreate>) => Promise<void>;
	} = $props();

	// The backend takes a bare host such as minio:9000 as well as an http(s) URL.
	function isEndpoint(value: string) {
		const candidate = value.includes('://') ? value : `https://${value}`;
		if (!z.url({ protocol: /^https?$/ }).safeParse(candidate).success) return false;
		const url = new URL(candidate);
		return !url.username && !url.password && !url.search && !url.hash;
	}

	const formSchema = z
		.object({
			name: z.string().trim().min(1, m.common_name_required()),
			endpoint: z
				.string()
				.trim()
				.refine((value) => !value || isEndpoint(value), m.s3_endpoint_invalid()),
			bucket: z.string().trim().min(1, m.backups_s3_bucket_required()),
			region: z.string().trim(),
			accessKeyId: z.string().trim().min(1, m.backups_s3_access_key_required()),
			secretAccessKey: z.string().trim(),
			prefix: z.string().trim(),
			useSsl: z.boolean(),
			forcePathStyle: z.boolean()
		})
		.superRefine((data, ctx) => {
			if (!data.endpoint && !data.region) {
				ctx.addIssue({ code: 'custom', message: m.backups_s3_region_required(), path: ['region'] });
			}
			// A saved secret is never sent back, so a blank field keeps it.
			if (!destination?.secretConfigured && !data.secretAccessKey) {
				ctx.addIssue({ code: 'custom', message: m.backups_s3_secret_key_required(), path: ['secretAccessKey'] });
			}
		});

	const formData = untrack(() => ({
		name: destination?.name ?? '',
		endpoint: destination?.endpoint ?? '',
		bucket: destination?.bucket ?? '',
		region: destination?.region ?? 'us-east-1',
		accessKeyId: destination?.accessKeyId ?? '',
		secretAccessKey: '',
		prefix: destination?.prefix ?? '',
		useSsl: destination?.useSsl ?? true,
		forcePathStyle: destination?.forcePathStyle ?? true
	}));

	const form = createForm(formSchema, formData);
	let inputs = $derived(form.inputs);
	let testing = $state(false);
	let testedConfiguration = $state<string | null>(null);
	const currentConfiguration = $derived(JSON.stringify({ ...form.data(), name: undefined }));
	const connectionVerified = $derived(testedConfiguration === currentConfiguration);
	const submitAction = $derived.by(() => {
		if (!connectionVerified) return 'test';
		if (destination) return 'save';
		return 'create';
	});
	const submitLabel = $derived.by(() => {
		if (!connectionVerified) return m.test_connection();
		if (destination) return m.common_save_changes();
		return m.s3_destination_add_title();
	});

	function handleSubmit() {
		const data = form.validate();
		if (!data) return;
		if (!connectionVerified) {
			toast.error(m.s3_destination_test_required());
			return;
		}
		onSubmit(data);
	}

	async function handleTest() {
		const data = form.validate();
		if (!data) return;
		const testedCandidate = currentConfiguration;
		testedConfiguration = null;
		testing = true;
		try {
			let tested;
			if (destination) {
				tested = await tryCatch(s3DestinationService.test(destination.id, data));
			} else {
				tested = await tryCatch(s3DestinationService.testConfiguration(data));
			}
			if (tested.error !== null) {
				toast.error(tested.error.message || m.s3_destination_test_failed({ name: data.name }));
				return;
			}
			testedConfiguration = testedCandidate;
			toast.success(m.s3_destination_test_success({ name: data.name }));
		} finally {
			testing = false;
		}
	}
</script>

{#snippet destinationFields()}
	<FormInput bind:input={inputs.name} label={m.common_name()} />
	<FormInput
		bind:input={inputs.endpoint}
		label={m.backups_s3_endpoint_label()}
		description={m.backups_s3_endpoint_description()}
	/>
	<FormInput bind:input={inputs.bucket} label={m.backups_s3_bucket_label()} />
	<FormInput
		bind:input={inputs.region}
		label={m.backups_s3_region_label()}
		description={m.backups_s3_region_description()}
	/>
{/snippet}

{#snippet credentialFields()}
	<FormInput bind:input={inputs.accessKeyId} label={m.backups_s3_access_key_label()} autocomplete="off" />
	<FormInput
		bind:input={inputs.secretAccessKey}
		label={m.backups_s3_secret_key_label()}
		description={destination?.secretConfigured ? m.s3_destination_secret_keep_description() : undefined}
		type="password"
		autocomplete="new-password"
	/>
{/snippet}

{#snippet connectionOptions()}
	<FormInput
		bind:input={inputs.prefix}
		label={m.backups_s3_prefix_label()}
		description={m.backups_s3_prefix_description()}
	/>
	<div class="mt-1 grid gap-4 border-t pt-5 sm:grid-cols-2">
		<LabeledSwitch
			id="s3-destination-ssl"
			bind:checked={inputs.useSsl.value}
			label={m.backups_s3_ssl_label()}
			description={m.backups_s3_ssl_description()}
		/>
		<LabeledSwitch
			id="s3-destination-path-style"
			bind:checked={inputs.forcePathStyle.value}
			label={m.backups_s3_path_style_label()}
			description={m.backups_s3_path_style_description()}
		/>
	</div>
{/snippet}

<ResponsiveDialog
	bind:open
	variant="sheet"
	title={destination ? m.s3_destination_edit_title() : m.s3_destination_add_title()}
	description={m.s3_destination_dialog_description()}
	contentClass="sm:max-w-160"
>
	<form onsubmit={preventDefault(handleSubmit)} class="grid gap-4 py-6">
		{@render destinationFields()}
		{@render credentialFields()}
		{@render connectionOptions()}
	</form>
	{#snippet footer()}
		<div class="flex w-full flex-col gap-2">
			<p class={connectionVerified ? 'text-xs text-success' : 'text-xs text-muted-foreground'}>
				{connectionVerified ? m.s3_destination_test_verified() : m.s3_destination_test_required()}
			</p>
			<SheetFooterActions
				bind:open
				cancelDisabled={saving || testing}
				{submitAction}
				submitDisabled={saving || testing}
				submitLoading={saving || testing}
				onSubmit={() => (connectionVerified ? handleSubmit() : handleTest())}
				{submitLabel}
			/>
		</div>
	{/snippet}
</ResponsiveDialog>
