<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import SegmentToggle from '#lib/components/segment-toggle.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { CopyButton } from '#lib/components/ui/copy-button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import ResponsiveDialog from '#lib/components/ui/responsive-dialog/responsive-dialog.svelte';
	import * as Table from '#lib/components/ui/table/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import { DownloadIcon, LockIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { gitCredentialsQuery } from '#lib/query/git-repositories.js';
	import { gitRepositoryService } from '#lib/services/git-repository-service.js';
	import type { GitCredential, GitCredentialInput } from '#lib/types/gitops.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { downloadBlob } from '#lib/utils/browser-download.js';
	import { confirmAndRun } from '#lib/utils/bulk-actions.js';
	import { hasShownPermission } from '#lib/utils/environments.js';
	import { formatDateTimeShort } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	const credentials = createQuery(() => gitCredentialsQuery);
	let current = $state.raw<GitCredential>();
	let open = $state(false);
	let saving = $state(false);
	let method = $state<GitCredential['authType']>('http');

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
		method = item?.authType ?? 'http';
		open = true;
	}

	async function save(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
		event.preventDefault();
		if (saving) return;
		const form = new FormData(event.currentTarget);
		const value = (key: string) => String(form.get(key) ?? '');
		const sshKey = value('sshKey') || undefined;
		const input: GitCredentialInput = {
			name: value('name'),
			host: value('host'),
			authType: method,
			username: value('username') || undefined,
			token: value('token') || undefined,
			sshKey,
			sshKeyPassphrase: sshKey ? value('passphrase') : value('passphrase') || undefined
		};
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
						{formatDateTimeShort(item.updatedAt)}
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
		description={current ? m.credential_rotation_notice({ count: current.repositoryCount }) : undefined}
	>
		<form class="grid gap-4 pb-4 text-sm" onsubmit={save}>
			<label>{m.common_name()}<Input name="name" required value={current?.name ?? ''} /></label>
			<label>
				{m.allowed_git_host()}<Input name="host" required readonly={!!current} value={current?.host ?? ''} />
			</label>
			<fieldset class="flex disabled:opacity-50" disabled={!!current}>
				<legend class="mb-1">{m.authentication()}</legend>
				<SegmentToggle
					label={m.authentication()}
					options={[
						{ value: 'http', label: m.https() },
						{ value: 'ssh', label: m.ssh() }
					]}
					current={method}
					onSelect={(value) => (method = value === 'ssh' ? 'ssh' : 'http')}
				/>
			</fieldset>
			{#if method === 'http'}
				<label>
					{m.common_username()}<Input
						name="username"
						autocomplete="off"
						placeholder={current ? m.common_keep_placeholder() : ''}
					/>
				</label>
				<label>
					{m.common_token()}<Input name="token" type="password" autocomplete="new-password" required={!current} />
				</label>
			{:else}
				<label>{m.git_repository_ssh_key_label()}<Textarea name="sshKey" rows={6} required={!current} /></label>
				<label>{m.ssh_key_passphrase()}<Input name="passphrase" type="password" autocomplete="new-password" /></label>
			{/if}
			<div class="flex justify-end"><ArcaneButton action="save" type="submit" loading={saving} /></div>
		</form>
	</ResponsiveDialog>
{/if}
