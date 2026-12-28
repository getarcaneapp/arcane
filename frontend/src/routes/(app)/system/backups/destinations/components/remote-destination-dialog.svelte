<script lang="ts">
	import type { RemoteDestination, RemoteDestinationAuthorization, RemoteDestinationBody } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';
	import { Snippet } from '@getarcaneapp/ui/snippet';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import FormInput from '#lib/components/form/form-input.svelte';
	import LabeledSwitch from '#lib/components/form/labeled-switch.svelte';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import TextInputWithLabel from '#lib/components/form/text-input-with-label.svelte';
	import SegmentToggle from '#lib/components/segment-toggle.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import { ExternalLinkIcon } from '#lib/icons/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { remoteDestinationService } from '#lib/services/remote-destination-service.js';
	import { remoteDestinationTypeLabels } from '#lib/utils/backups.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		open = $bindable(),
		destination,
		saving,
		onSubmit
	}: {
		open: boolean;
		destination: RemoteDestination | null;
		saving: boolean;
		onSubmit: (input: Required<RemoteDestinationBody>) => Promise<void>;
	} = $props();

	// The backend takes a bare host such as minio:9000 as well as an http(s) URL.
	function isEndpoint(value: string) {
		const candidate = value.includes('://') ? value : `https://${value}`;
		if (!z.url({ protocol: /^https?$/ }).safeParse(candidate).success) return false;
		const url = new URL(candidate);
		return !url.username && !url.password && !url.search && !url.hash;
	}

	const secretRequiredMessages = {
		s3: m.backups_s3_secret_key_required,
		sftp: m.common_required,
		google_drive: m.google_drive_connect_required
	};

	const formSchema = z
		.object({
			type: z.enum(['s3', 'sftp', 'google_drive']),
			name: z.string().trim().min(1, m.common_name_required()),
			endpoint: z.string().trim(),
			bucket: z.string().trim(),
			region: z.string().trim(),
			accessKeyId: z.string().trim(),
			secretAccessKey: z.string(),
			hostKey: z.string().trim(),
			prefix: z.string().trim(),
			useSsl: z.boolean(),
			forcePathStyle: z.boolean()
		})
		.superRefine((data, ctx) => {
			const addIssue = (field: keyof typeof data, message: string) =>
				ctx.addIssue({ code: 'custom', message, path: [field] });

			if (data.type === 's3') {
				if (data.endpoint && !isEndpoint(data.endpoint)) addIssue('endpoint', m.s3_endpoint_invalid());
				if (!data.bucket) addIssue('bucket', m.backups_s3_bucket_required());
				if (!data.endpoint && !data.region) addIssue('region', m.backups_s3_region_required());
			} else if (data.type === 'sftp' && !data.endpoint) {
				addIssue('endpoint', m.common_required());
			}
			if (!data.accessKeyId) {
				addIssue('accessKeyId', data.type === 's3' ? m.backups_s3_access_key_required() : m.common_required());
			}
			// A saved secret is never sent back, so a blank field keeps it.
			if (!destination?.secretConfigured && !data.secretAccessKey) {
				addIssue('secretAccessKey', secretRequiredMessages[data.type]());
			}
		});

	const formData = untrack(() => ({
		type: destination?.type ?? 's3',
		name: destination?.name ?? '',
		endpoint: destination?.endpoint ?? '',
		bucket: destination?.bucket ?? '',
		region: destination?.region ?? 'us-east-1',
		accessKeyId: destination?.accessKeyId ?? '',
		secretAccessKey: '',
		hostKey: destination?.hostKey ?? '',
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
		return m.remote_destination_add_title();
	});

	let credential = $state<'password' | 'key'>('password');
	let clientSecret = $state('');
	let authorization = $state.raw<RemoteDestinationAuthorization | null>(null);
	let authorizing = $state(false);

	function selectType(type: string) {
		inputs.type.value = formSchema.shape.type.parse(type);
		inputs.region.value = type === 's3' ? 'us-east-1' : '';
		for (const key of ['endpoint', 'bucket', 'accessKeyId', 'secretAccessKey', 'hostKey'] as const) {
			inputs[key].value = '';
		}
		authorization = null;
	}

	function selectCredential(value: string) {
		credential = value === 'key' ? 'key' : 'password';
		inputs.secretAccessKey.value = '';
	}

	async function connectGoogleDrive() {
		authorizing = true;
		try {
			const result = await tryCatch(
				remoteDestinationService.authorize({
					accessKeyId: inputs.accessKeyId.value,
					secretAccessKey: clientSecret,
					deviceCode: authorization?.deviceCode
				})
			);
			if (result.error !== null) {
				authorization = null;
				toast.error(result.error.message || m.google_drive_connect_failed());
			} else if (result.data.secretAccessKey) {
				authorization = null;
				inputs.secretAccessKey.value = result.data.secretAccessKey;
			} else if (result.data.userCode) {
				authorization = result.data;
			} else {
				toast.error(m.google_drive_not_allowed());
			}
		} finally {
			authorizing = false;
		}
	}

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
				tested = await tryCatch(remoteDestinationService.test(destination.id, data));
			} else {
				tested = await tryCatch(remoteDestinationService.testConfiguration(data));
			}
			if (tested.error !== null) {
				toast.error(tested.error.message || m.s3_destination_test_failed({ name: data.name }));
				return;
			}
			const unchanged = currentConfiguration === testedCandidate;
			if (unchanged) inputs.hostKey.value = tested.data.hostKey ?? '';
			testedConfiguration = unchanged ? currentConfiguration : testedCandidate;
			toast.success(m.s3_destination_test_success({ name: data.name }));
		} finally {
			testing = false;
		}
	}
</script>

{#snippet s3Fields()}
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

{#snippet s3Credentials()}
	<FormInput bind:input={inputs.accessKeyId} label={m.backups_s3_access_key_label()} autocomplete="off" />
	<FormInput
		bind:input={inputs.secretAccessKey}
		label={m.backups_s3_secret_key_label()}
		description={destination?.secretConfigured ? m.s3_destination_secret_keep_description() : undefined}
		type="password"
		autocomplete="new-password"
	/>
{/snippet}

{#snippet sftpFields()}
	<FormInput bind:input={inputs.endpoint} label={m.sftp_server()} description={m.sftp_server_description()} />
	<FormInput bind:input={inputs.accessKeyId} label={m.common_username()} />
	<fieldset class="flex">
		<legend class="mb-2 text-sm font-medium">{m.authentication()}</legend>
		<SegmentToggle
			label={m.authentication()}
			options={[
				{ value: 'password', label: m.common_password() },
				{ value: 'key', label: m.git_repository_ssh_key_label() }
			]}
			current={credential}
			onSelect={selectCredential}
		/>
	</fieldset>
	<FormInput
		bind:input={inputs.secretAccessKey}
		label={credential === 'key' ? m.git_repository_ssh_key_label() : m.common_password()}
		description={destination?.secretConfigured ? m.s3_destination_secret_keep_description() : undefined}
		type={credential === 'key' ? 'textarea' : 'password'}
		rows={6}
		autocomplete="new-password"
	/>
	<FormInput bind:input={inputs.hostKey} label={m.sftp_host_key()} description={m.sftp_host_key_description()} />
	<FormInput
		bind:input={inputs.prefix}
		label={m.remote_destination_folder()}
		description={m.sftp_folder_description()}
	/>
{/snippet}

{#snippet googleDriveFields()}
	<FormInput
		bind:input={inputs.accessKeyId}
		label={m.oidc_client_id_label()}
		description={m.google_drive_client_description()}
	/>
	<TextInputWithLabel
		id="google-drive-client-secret"
		bind:value={clientSecret}
		label={m.oidc_client_secret_label()}
		type="password"
		autocomplete="new-password"
	/>
	<FormInput bind:input={inputs.secretAccessKey}>
		{#if authorization}
			<div class="grid gap-3">
				<p class="text-sm">{m.google_drive_code_label()}</p>
				<Snippet text={authorization.userCode ?? ''} />
				<div class="flex flex-wrap gap-2">
					<ArcaneButton
						action="base"
						icon={ExternalLinkIcon}
						customLabel={m.google_drive_open_page()}
						onclick={() => window.open(authorization?.verificationUrl, '_blank', 'noopener,noreferrer')}
					/>
					<ArcaneButton
						action="confirm"
						customLabel={m.google_drive_finish()}
						loading={authorizing}
						onclick={connectGoogleDrive}
					/>
				</div>
			</div>
		{:else if inputs.secretAccessKey.value}
			<p class="text-sm text-success">{m.google_drive_connected()}</p>
		{:else}
			<ArcaneButton
				action="base"
				customLabel={m.google_drive_connect()}
				loading={authorizing}
				disabled={!inputs.accessKeyId.value || !clientSecret}
				onclick={connectGoogleDrive}
			/>
		{/if}
	</FormInput>
	<FormInput
		bind:input={inputs.prefix}
		label={m.remote_destination_folder()}
		description={m.google_drive_folder_description()}
	/>
{/snippet}

{#snippet s3Options()}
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
	title={destination ? m.remote_destination_edit_title() : m.remote_destination_add_title()}
	description={m.remote_destination_dialog_description()}
	contentClass="sm:max-w-160"
>
	<form onsubmit={preventDefault(handleSubmit)} class="grid gap-4 py-6">
		<SelectWithLabel
			id="remote-destination-type"
			label={m.common_type()}
			value={inputs.type.value}
			options={Object.entries(remoteDestinationTypeLabels).map(([value, label]) => ({ value, label: label() }))}
			disabled={!!destination || authorizing}
			onValueChange={selectType}
		/>
		<FormInput bind:input={inputs.name} label={m.common_name()} />
		{#if inputs.type.value === 's3'}
			{@render s3Fields()}
			{@render s3Credentials()}
			{@render s3Options()}
		{:else if inputs.type.value === 'sftp'}
			{@render sftpFields()}
		{:else}
			{@render googleDriveFields()}
		{/if}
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
