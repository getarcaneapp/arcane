<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { z } from 'zod/v4';

	import FormInput from '#lib/components/form/form-input.svelte';
	import SwitchWithLabel from '#lib/components/form/labeled-switch.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import { Label } from '#lib/components/ui/label/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { gitCredentialsQuery } from '#lib/query/git-repositories.js';
	import type { GitRepository } from '#lib/types/gitops.js';
	import type { GitRepositoryCreate, GitRepositoryUpdate } from '#lib/types/ui/gitops.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { changedFields } from '#lib/utils/payload.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';

	type GitRepositoryFormProps = {
		open: boolean;
		clearToken?: boolean;
		clearSshKey?: boolean;
		clearSigningKey?: boolean;
		repositoryToEdit: GitRepository | null;
		onSubmit: (detail: { repository: GitRepositoryCreate | GitRepositoryUpdate; isEditMode: boolean }) => void;
		isLoading: boolean;
	};

	let {
		open = $bindable(false),
		clearToken = $bindable(false),
		clearSshKey = $bindable(false),
		clearSigningKey = $bindable(false),
		repositoryToEdit = $bindable(),
		onSubmit,
		isLoading
	}: GitRepositoryFormProps = $props();

	let isEditMode = $derived(!!repositoryToEdit);

	// Text before a key makes it unreadable, but its final newline belongs to it.
	const keyText = z.string().overwrite((key) => key.trimStart());

	const formSchema = z
		.object({
			name: z.string().trim().min(1, m.common_name_required()),
			url: z.string().trim().min(1, m.common_url_required()),
			provider: z.enum(['', 'github', 'gitlab', 'gitea', 'bitbucket']),
			authType: z.enum(['none', 'http', 'ssh']),
			username: z.string().trim(),
			token: z.string().trim(),
			sshKey: keyText,
			sshHostKeyVerification: z.enum(['strict', 'accept_new', 'skip']),
			commitAuthorName: z.string().trim(),
			commitAuthorEmail: z
				.string()
				.trim()
				.pipe(z.union([z.literal(''), z.email(m.common_invalid_email())])),
			signingKey: keyText,
			signingKeyPassphrase: z.string(),
			description: z.string().trim(),
			enabled: z.boolean()
		})
		.superRefine((data, ctx) => {
			// A token stays optional because public repositories need none.
			if (tokenNeedsAttention) {
				ctx.addIssue({ code: 'custom', path: ['token'], message: m.git_repository_token_url_change() });
			}
			if (sshKeyNeedsAttention) {
				ctx.addIssue({ code: 'custom', path: ['sshKey'], message: m.git_repository_ssh_key_url_change() });
			} else if (data.authType === 'ssh' && !credentialId && !data.sshKey && (!hasSshKey || clearSshKey)) {
				ctx.addIssue({
					code: 'custom',
					path: ['sshKey'],
					message: m.common_field_required({ field: m.git_repository_ssh_key_label() })
				});
			}
		});
	type RepositoryForm = z.infer<typeof formSchema>;

	const providerLabels: Record<RepositoryForm['provider'], string> = {
		'': m.detect_from_url(),
		github: m.common_github(),
		gitlab: m.gitlab(),
		gitea: m.gitea_forgejo(),
		bitbucket: m.bitbucket()
	};

	const formData = untrack<RepositoryForm>(() => ({
		name: repositoryToEdit?.name ?? '',
		url: repositoryToEdit?.url ?? '',
		provider: (repositoryToEdit?.provider ?? '') as RepositoryForm['provider'],
		authType: (repositoryToEdit?.authType ?? 'http') as RepositoryForm['authType'],
		username: repositoryToEdit?.username || '',
		token: '',
		sshKey: '',
		sshHostKeyVerification: (repositoryToEdit?.sshHostKeyVerification ||
			'accept_new') as RepositoryForm['sshHostKeyVerification'],
		commitAuthorName: repositoryToEdit?.commitAuthorName || '',
		commitAuthorEmail: repositoryToEdit?.commitAuthorEmail || '',
		signingKey: '',
		signingKeyPassphrase: '',
		description: repositoryToEdit?.description || '',
		enabled: repositoryToEdit?.enabled ?? true
	}));

	const form = createForm(formSchema, formData);
	let inputs = $derived(form.inputs);

	const credentials = createQuery(() => ({ ...gitCredentialsQuery, enabled: open }));
	let credentialId = $state(untrack(() => repositoryToEdit?.credentialId ?? ''));
	const saved = $derived(credentials.data?.find((item) => item.id === credentialId));
	let hasToken = $derived(!credentialId && !!repositoryToEdit?.hasToken);
	let hasSshKey = $derived(!credentialId && !!repositoryToEdit?.hasSshKey);
	let hasSigningKey = $derived(!!repositoryToEdit?.hasSigningKey);
	let urlChanged = $derived(isEditMode && inputs.url.value.trim() !== repositoryToEdit?.url);
	let tokenNeedsAttention = $derived(urlChanged && hasToken && !clearToken && !inputs.token.value.trim());
	let sshKeyNeedsAttention = $derived(urlChanged && hasSshKey && !clearSshKey && !inputs.sshKey.value.trim());

	const authLabels = { none: m.none(), http: m.git_repository_auth_http(), ssh: m.git_repository_auth_ssh() };
	const hostKeyLabels = {
		strict: m.git_repository_ssh_host_key_strict(),
		accept_new: m.git_repository_ssh_host_key_accept_new(),
		skip: m.git_repository_ssh_host_key_skip()
	};

	function clearCredentialErrors() {
		inputs.token.error = null;
		inputs.sshKey.error = null;
	}

	function repositoryFields(values: RepositoryForm, id = ''): GitRepositoryCreate {
		const authType = values.authType;
		return {
			name: values.name,
			url: values.url,
			provider: values.provider,
			authType,
			credentialId: id,
			username: !id && authType === 'http' ? values.username : undefined,
			sshHostKeyVerification: authType === 'ssh' ? values.sshHostKeyVerification : undefined,
			commitAuthorName: values.commitAuthorName,
			commitAuthorEmail: values.commitAuthorEmail,
			description: values.description,
			enabled: values.enabled
		};
	}

	function handleSubmit() {
		const data = form.validate();
		if (!data) return;

		if (credentialId && !saved) return;
		const fields = repositoryFields(data, credentialId);
		const payload = isEditMode
			? changedFields(repositoryFields(formData, repositoryToEdit?.credentialId), fields)
			: fields;
		if (payload.credentialId === '') payload.authType = fields.authType;
		if (hasToken && clearToken) payload.token = '';
		else if (!saved && (data.authType === 'http' || hasToken) && data.token) payload.token = data.token;
		if (hasSshKey && clearSshKey) payload.sshKey = '';
		else if (!saved && (data.authType === 'ssh' || hasSshKey) && data.sshKey) payload.sshKey = data.sshKey;

		if (hasSigningKey && clearSigningKey) payload.signingKey = '';
		else {
			if (data.signingKey) payload.signingKey = data.signingKey;
			if (data.signingKeyPassphrase) payload.signingKeyPassphrase = data.signingKeyPassphrase;
		}

		onSubmit({ repository: payload, isEditMode });
	}

	function handleOpenChange(newOpenState: boolean) {
		clearToken = false;
		clearSshKey = false;
		clearSigningKey = false;
		open = newOpenState;
	}
</script>

<ResponsiveDialog.Root
	bind:open
	onOpenChange={handleOpenChange}
	variant="sheet"
	title={isEditMode ? m.git_repository_edit_title() : m.git_repository_add_title()}
	description={isEditMode ? m.common_edit_description() : m.common_add_description()}
	contentClass="sm:max-w-md"
>
	<form id="git-repository-form" onsubmit={preventDefault(handleSubmit)} class="grid gap-4 py-6">
		<FormInput
			label={m.git_repository_name()}
			type="text"
			placeholder={m.common_name_placeholder()}
			bind:input={inputs.name}
		/>

		<FormInput
			label={m.git_repository_url()}
			type="text"
			placeholder={m.git_repository_url_placeholder()}
			oninput={clearCredentialErrors}
			bind:input={inputs.url}
		/>

		<div class="space-y-2">
			<Label for="provider">{m.git_provider()}</Label>
			<Select.Root type="single" bind:value={inputs.provider.value}>
				<Select.Trigger id="provider" class="w-full">
					<span>{providerLabels[inputs.provider.value]}</span>
				</Select.Trigger>
				<Select.Content>
					{#each Object.entries(providerLabels) as [value, label] (value)}
						<Select.Item {value}>{label}</Select.Item>
					{/each}
				</Select.Content>
			</Select.Root>
			<p class="text-xs text-muted-foreground">{m.git_provider_description()}</p>
		</div>

		<div class="space-y-2">
			<Label for="authType">{m.git_repository_auth_type()}</Label>
			<Select.Root
				type="single"
				value={credentialId || inputs.authType.value}
				onValueChange={(v) => {
					if (v === 'none' || v === 'http' || v === 'ssh') {
						credentialId = '';
						inputs.authType.value = v;
					} else if (v) {
						const credential = credentials.data?.find((item) => item.id === v);
						if (!credential) return;
						credentialId = v;
						inputs.authType.value = credential.authType;
						if (inputs.sshHostKeyVerification.value === 'skip') inputs.sshHostKeyVerification.value = 'accept_new';
						clearCredentialErrors();
					}
				}}
			>
				<Select.Trigger id="authType" class="w-full">
					<span>{credentialId ? (saved?.name ?? m.saved_credential()) : authLabels[inputs.authType.value]}</span>
				</Select.Trigger>
				<Select.Content>
					<Select.Item value="none">{m.none()}</Select.Item>
					{#each credentials.data ?? [] as item (item.id)}
						<Select.Item value={item.id}>{m.saved_credential()}: {item.name} · {item.host}</Select.Item>
					{/each}
					<Select.Item value="http">{m.git_repository_auth_http()}</Select.Item>
					<Select.Item value="ssh">{m.git_repository_auth_ssh()}</Select.Item>
				</Select.Content>
			</Select.Root>
		</div>

		{#if credentials.isError}<p class="text-sm text-destructive">{extractApiErrorMessage(credentials.error)}</p>{/if}
		{#if !credentialId && inputs.authType.value === 'http'}
			<FormInput label={m.common_username()} type="text" bind:input={inputs.username} />
		{/if}
		{#if !credentialId && (inputs.authType.value === 'http' || hasToken)}
			<FormInput
				label={m.common_token()}
				type="password"
				placeholder={hasToken && !urlChanged ? m.common_keep_placeholder() : m.common_token_placeholder()}
				warningText={tokenNeedsAttention ? m.git_repository_token_url_change() : undefined}
				disabled={clearToken}
				oninput={clearCredentialErrors}
				bind:input={inputs.token}
			/>
			{#if hasToken}
				<SwitchWithLabel
					id="clearRepositoryToken"
					label={m.git_repository_clear_token()}
					onCheckedChange={clearCredentialErrors}
					bind:checked={clearToken}
				/>
			{/if}
		{/if}
		{#if !credentialId && (inputs.authType.value === 'ssh' || hasSshKey)}
			<FormInput
				label={m.git_repository_ssh_key_label()}
				type="textarea"
				placeholder={hasSshKey && !urlChanged ? m.common_keep_placeholder() : m.git_repository_ssh_key_placeholder()}
				warningText={sshKeyNeedsAttention ? m.git_repository_ssh_key_url_change() : undefined}
				disabled={clearSshKey}
				rows={6}
				oninput={clearCredentialErrors}
				bind:input={inputs.sshKey}
			/>
			{#if hasSshKey}
				<SwitchWithLabel
					id="clearRepositorySshKey"
					label={m.git_repository_clear_ssh_key()}
					onCheckedChange={clearCredentialErrors}
					bind:checked={clearSshKey}
				/>
			{/if}
		{/if}
		{#if inputs.authType.value === 'ssh'}
			<div class="space-y-2">
				<Label for="sshHostKeyVerification">{m.git_repository_ssh_host_key_verification()}</Label>
				<Select.Root type="single" bind:value={inputs.sshHostKeyVerification.value}>
					<Select.Trigger id="sshHostKeyVerification" class="w-full">
						<span>{hostKeyLabels[inputs.sshHostKeyVerification.value]}</span>
					</Select.Trigger>
					<Select.Content>
						<Select.Item value="accept_new">
							<div class="flex flex-col">
								<span>{m.git_repository_ssh_host_key_accept_new()}</span>
								<span class="text-xs text-muted-foreground">
									{m.git_repository_ssh_host_key_accept_new_description()}
								</span>
							</div>
						</Select.Item>
						<Select.Item value="strict">
							<div class="flex flex-col">
								<span>{m.git_repository_ssh_host_key_strict()}</span>
								<span class="text-xs text-muted-foreground">{m.git_repository_ssh_host_key_strict_description()}</span>
							</div>
						</Select.Item>
						<Select.Item value="skip" disabled={!!credentialId}>
							<div class="flex flex-col">
								<span>{m.git_repository_ssh_host_key_skip()}</span>
								<span class="text-xs text-muted-foreground">{m.git_repository_ssh_host_key_skip_description()}</span>
							</div>
						</Select.Item>
					</Select.Content>
				</Select.Root>
				<p class="text-xs text-muted-foreground">{m.git_repository_ssh_host_key_verification_description()}</p>
			</div>
		{/if}

		<div class="space-y-3 border-t border-border/50 pt-4">
			<div>
				<p class="text-sm font-medium">{m.commit_identity()}</p>
				<p class="text-xs text-muted-foreground">{m.commit_identity_description()}</p>
			</div>
			<div class="grid gap-3 sm:grid-cols-2">
				<FormInput
					label={m.commit_author_name()}
					type="text"
					placeholder="Arcane"
					bind:input={inputs.commitAuthorName}
				/>
				<FormInput
					label={m.commit_author_email()}
					type="text"
					placeholder="arcane@localhost"
					bind:input={inputs.commitAuthorEmail}
				/>
			</div>
			<FormInput
				label={m.signing_key()}
				type="textarea"
				placeholder={hasSigningKey ? m.common_keep_placeholder() : m.signing_key_placeholder()}
				disabled={clearSigningKey}
				rows={4}
				bind:input={inputs.signingKey}
			/>
			{#if hasSigningKey}
				<SwitchWithLabel
					id="clearRepositorySigningKey"
					label={m.git_repository_clear_signing_key()}
					bind:checked={clearSigningKey}
				/>
			{/if}
			{#if !clearSigningKey}
				<FormInput
					label={m.signing_key_passphrase()}
					type="password"
					placeholder={hasSigningKey ? m.common_keep_placeholder() : ''}
					bind:input={inputs.signingKeyPassphrase}
				/>
			{/if}
		</div>

		<FormInput
			label={m.common_description()}
			type="text"
			placeholder={m.common_description_placeholder()}
			bind:input={inputs.description}
		/>

		<SwitchWithLabel
			id="isEnabledSwitch"
			label={m.common_enabled()}
			description={m.common_enabled_description()}
			bind:checked={inputs.enabled.value}
		/>
	</form>

	{#snippet footer()}
		<SheetFooterActions
			onCancel={() => handleOpenChange(false)}
			bind:open
			cancelDisabled={isLoading}
			editing={isEditMode}
			submitForm="git-repository-form"
			submitDisabled={isLoading || (!!credentialId && !saved)}
			submitLoading={isLoading}
			submitLabel={
				isEditMode ? m.common_save_changes() : m.common_add_button({ resource: m.resource_repository_cap() })
			}
		/>
	{/snippet}
</ResponsiveDialog.Root>
