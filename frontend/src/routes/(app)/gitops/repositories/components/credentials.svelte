<script lang="ts">
	import type { GitCredential, GitCredentialInput } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { CopyButton } from '@getarcaneapp/ui/copy-button';
	import { Input } from '@getarcaneapp/ui/input';
	import { Label } from '@getarcaneapp/ui/label';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';
	import * as Table from '@getarcaneapp/ui/table';
	import { Textarea } from '@getarcaneapp/ui/textarea';
	import { createQuery } from '@tanstack/svelte-query';
	import { z } from 'zod/v4';

	import RelativeTimeCell from '#lib/components/arcane-table/cells/relative-time-cell.svelte';
	import FormInput from '#lib/components/form/form-input.svelte';
	import SegmentToggle from '#lib/components/segment-toggle.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { DownloadIcon, LockIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { gitCredentialsQuery } from '#lib/query/git-repositories.js';
	import { gitRepositoryService } from '#lib/services/git-repository-service.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { downloadBlob } from '#lib/utils/browser-download.js';
	import { confirmAndRun } from '#lib/utils/bulk-actions.js';
	import { hasShownPermission } from '#lib/utils/environments.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	const credentials = createQuery(() => gitCredentialsQuery);
	let current = $state.raw<GitCredential>();
	let open = $state(false);
	let saving = $state(false);
	let form = $state.raw(credentialForm());

	function credentialForm(item?: GitCredential) {
		const schema = z
			.object({
				name: z.string().trim().min(1, m.common_name_required()),
				host: z
					.string()
					.trim()
					.min(1, m.common_field_required({ field: m.allowed_git_host() })),
				authType: z.enum(['http', 'ssh']),
				username: z.string().trim(),
				token: z.string().trim(),
				// Text before a key makes it unreadable, but its final newline belongs to it.
				sshKey: z.string().overwrite((key) => key.trimStart()),
				sshKeyPassphrase: z.string()
			})
			.superRefine((data, ctx) => {
				// Saved secrets are never sent back, so an empty one means keep it.
				if (item) return;
				if (data.authType === 'http' && !data.token) {
					ctx.addIssue({
						code: 'custom',
						path: ['token'],
						message: m.common_field_required({ field: m.common_token() })
					});
				}
				if (data.authType === 'ssh' && !data.sshKey) {
					ctx.addIssue({
						code: 'custom',
						path: ['sshKey'],
						message: m.common_field_required({ field: m.git_repository_ssh_key_label() })
					});
				}
			});
		return createForm(schema, {
			name: item?.name ?? '',
			host: item?.host ?? '',
			authType: item?.authType ?? 'http',
			username: '',
			token: '',
			sshKey: '',
			sshKeyPassphrase: ''
		});
	}

	let publicKey = $state.raw<{ name: string; key: string }>();
	let publicKeyRequest = 0;

	async function showPublicKey(item: GitCredential) {
		const requestId = ++publicKeyRequest;
		const result = await tryCatch(gitRepositoryService.credentialPublicKey(item.id));
		if (requestId !== publicKeyRequest) return;

		await handleApiResultWithCallbacks({
			result,
			message: m.common_load_failed({ resource: m.ssh_public_key() }),
			onSuccess: (key) => {
				publicKey = { name: item.name, key };
			}
		});
	}

	function edit(item?: GitCredential) {
		current = item;
		form = credentialForm(item);
		open = true;
	}

	async function save() {
		if (saving) return;
		const data = form.validate();
		if (!data) return;
		const { name, host, authType } = data;
		const input: GitCredentialInput = { name, host, authType };
		if (authType === 'http') {
			input.username = data.username || undefined;
			input.token = data.token || undefined;
		} else {
			// Form validation trims strings, but spaces count toward a passphrase.
			const passphrase = form.inputs.sshKeyPassphrase.value;
			input.sshKey = data.sshKey || undefined;
			// A new key replaces the saved passphrase, even with an empty one.
			input.sshKeyPassphrase = data.sshKey ? passphrase : passphrase || undefined;
		}
		saving = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(gitRepositoryService.saveCredential(input, current?.id)),
			message: m.common_save_failed(),
			setLoadingState: (loading) => (saving = loading),
			onSuccess: async () => {
				open = false;
				await credentials.refetch();
			}
		});
	}

	function remove(item: GitCredential) {
		confirmAndRun({
			title: m.delete_credential(),
			message: m.delete_credential_message({ name: item.name }),
			confirmLabel: m.common_delete(),
			destructive: true,
			run: () => gitRepositoryService.deleteCredential(item.id),
			failureMessage: m.common_delete_failed({ resource: item.name }),
			onSuccess: async () => {
				await credentials.refetch();
			}
		});
	}
</script>

{#if hasShownPermission('git-repositories:create')}
	<div class="flex justify-end">
		<ArcaneButton action="create" customLabel={m.add_credential()} onclick={() => edit()} />
	</div>
{/if}
{#if credentials.isPending}
	<p>{m.common_loading()}</p>
{:else if credentials.isError}
	<p class="text-destructive">{extractApiErrorMessage(credentials.error)}</p>
{:else if !credentials.data?.length}
	<EmptyState icon={LockIcon} title={m.no_saved_credentials()} />
{:else}
	<Table.Root>
		<Table.Header>
			<Table.Row>
				{#each
					[
						m.common_name(),
						m.authentication(),
						m.host(),
						m.registries_repositories(),
						m.common_updated(),
						m.common_actions()
					] as heading (heading)
				}
					<Table.Head>
						{heading}
					</Table.Head>
				{/each}
			</Table.Row>
		</Table.Header>
		<Table.Body>
			{#each credentials.data as item (item.id)}
				<Table.Row>
					<Table.Cell>{item.name}</Table.Cell><Table.Cell>{item.authType === 'ssh' ? m.ssh() : m.https()}</Table.Cell>
					<Table.Cell>{item.host}</Table.Cell><Table.Cell>{item.repositoryCount}</Table.Cell><Table.Cell>
						<RelativeTimeCell value={item.updatedAt} />
					</Table.Cell>
					<Table.Cell>
						<div class="flex gap-2">
							{#if item.authType === 'ssh'}
								<ArcaneButton
									action="inspect"
									customLabel={m.ssh_public_key()}
									onClickPromise={() => showPublicKey(item)}
								/>
							{/if}
							{#if hasShownPermission('git-repositories:update')}
								<ArcaneButton action="edit" onclick={() => edit(item)} />
							{/if}
							{#if hasShownPermission('git-repositories:delete')}
								<ArcaneButton action="remove" disabled={item.repositoryCount > 0} onclick={() => remove(item)} />
							{/if}
						</div>
					</Table.Cell>
				</Table.Row>
			{/each}
		</Table.Body>
	</Table.Root>
{/if}

{#if publicKey}
	{const { name, key } = $derived(publicKey)}
	<ResponsiveDialog
		open
		title={m.ssh_public_key()}
		description={name}
		onOpenChange={(visible) => {
			if (!visible) publicKey = undefined;
		}}
	>
		<Textarea readonly mono rows={6} class="select-all" aria-label={m.ssh_public_key()} value={key.trim()} />
		<div class="flex justify-end gap-2 pb-4">
			<CopyButton text={key.trim()} variant="outline" tabindex={0}>{m.common_copy()}</CopyButton>
			<ArcaneButton
				action="base"
				icon={DownloadIcon}
				customLabel={m.common_download()}
				onclick={() => downloadBlob(key, `${name}.pub`)}
			/>
		</div>
	</ResponsiveDialog>
{/if}

{#if open}
	<ResponsiveDialog
		bind:open
		title={current ? m.edit_credential() : m.add_credential()}
		description={
			current
				? current.repositoryCount === 1
					? m.credential_rotation_notice_one()
					: m.credential_rotation_notice({ count: current.repositoryCount })
				: undefined
		}
	>
		<form class="grid gap-4 pb-4 text-sm" onsubmit={preventDefault(save)}>
			<FormInput label={m.common_name()} bind:input={form.inputs.name} />
			<div>
				<Label class="mb-0" for="credential-host">{m.allowed_git_host()}</Label>
				<Input id="credential-host" class="mt-2" readonly={!!current} bind:value={form.inputs.host.value} />
				{#if form.inputs.host.error}
					<p class="mt-1 text-xs font-medium text-destructive">{form.inputs.host.error}</p>
				{/if}
			</div>
			<fieldset class="flex disabled:opacity-50" disabled={!!current}>
				<legend class="mb-1">{m.authentication()}</legend>
				<SegmentToggle
					label={m.authentication()}
					options={[
						{ value: 'http', label: m.https() },
						{ value: 'ssh', label: m.ssh() }
					]}
					current={form.inputs.authType.value}
					onSelect={(value) => (form.inputs.authType.value = value === 'ssh' ? 'ssh' : 'http')}
				/>
			</fieldset>
			{#if form.inputs.authType.value === 'http'}
				<FormInput
					label={m.common_username()}
					placeholder={current ? m.common_keep_placeholder() : ''}
					bind:input={form.inputs.username}
				/>
				<FormInput
					label={m.common_token()}
					type="password"
					autocomplete="new-password"
					bind:input={form.inputs.token}
				/>
			{:else}
				<FormInput label={m.git_repository_ssh_key_label()} type="textarea" rows={6} bind:input={form.inputs.sshKey} />
				<FormInput
					label={m.ssh_key_passphrase()}
					type="password"
					autocomplete="new-password"
					bind:input={form.inputs.sshKeyPassphrase}
				/>
			{/if}
			<div class="flex justify-end">
				<ArcaneButton
					action={current ? 'save' : 'create'}
					type="submit"
					loading={saving}
					customLabel={current ? m.common_save_changes() : m.common_add()}
				/>
			</div>
		</form>
	</ResponsiveDialog>
{/if}
