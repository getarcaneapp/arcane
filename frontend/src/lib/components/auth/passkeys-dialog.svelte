<script lang="ts">
	import type { PasskeySummary } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Input } from '@getarcaneapp/ui/input';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';
	import { z } from 'zod/v4';

	import { AddIcon, ApiKeyIcon, EditIcon, TrashIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { formatDate } from '#lib/utils/formatting.js';
	import { createForm } from '#lib/utils/settings.svelte.js';

	let {
		open = $bindable(false),
		editingId = $bindable(null),
		passkeys,
		passkeySupported,
		onlyWayIn,
		adding,
		onAdd,
		onRename,
		onDelete
	}: {
		open: boolean;
		editingId: string | null;
		passkeys: PasskeySummary[];
		passkeySupported: boolean;
		onlyWayIn: boolean;
		adding: boolean;
		onAdd: () => void;
		onRename: (passkey: PasskeySummary, name: string) => void;
		onDelete: (passkey: PasskeySummary) => void;
	} = $props();

	const nameMaxLength = 128;
	const renameForm = createForm(
		z.object({
			name: z
				.string()
				.trim()
				.min(1, { error: () => m.account_passkey_name_required() })
				.refine((name) => [...name].length <= nameMaxLength, {
					error: () => m.common_max_length({ field: m.common_name(), maxLength: nameMaxLength })
				})
		}),
		{ name: '' }
	);

	function startRename(passkey: PasskeySummary) {
		editingId = passkey.id;
		renameForm.reset({ name: passkey.name });
	}

	function submitRename(event: SubmitEvent, passkey: PasskeySummary) {
		event.preventDefault();
		const data = renameForm.validate();
		if (data) onRename(passkey, data.name);
	}
</script>

<ResponsiveDialog
	bind:open
	title={m.account_passkeys_manage()}
	description={m.account_passkeys_description()}
	contentClass="sm:max-w-md"
>
	{#if passkeys.length === 0}
		<div class="p-6 text-center text-sm text-muted-foreground">
			<ApiKeyIcon class="mx-auto mb-2 size-8 opacity-40" />
			{m.account_passkeys_empty()}
		</div>
	{:else}
		<ul class="divide-y divide-border/60">
			{#each passkeys as passkey (passkey.id)}
				<li class="py-3">
					{#if editingId === passkey.id}
						<form class="flex flex-wrap items-center gap-2" onsubmit={(event) => submitRename(event, passkey)}>
							<Input
								class="min-w-40 flex-1"
								bind:value={renameForm.inputs.name.value}
								oninput={() => renameForm.validate()}
								aria-label={m.common_name()}
								aria-invalid={!!renameForm.inputs.name.error}
								aria-describedby={renameForm.inputs.name.error ? 'passkey-name-error' : undefined}
							/>
							<ArcaneButton action="save" type="submit" disabled={!!renameForm.inputs.name.error} />
							<ArcaneButton action="cancel" onclick={() => (editingId = null)} />
							{#if renameForm.inputs.name.error}
								<p id="passkey-name-error" class="w-full text-xs font-medium text-destructive">
									{renameForm.inputs.name.error}
								</p>
							{/if}
						</form>
					{:else}
						<div class="flex items-start justify-between gap-2">
							<div class="min-w-0 flex-1">
								<div class="text-sm font-medium break-words">{passkey.name}</div>
								<div class="mt-1 text-xs text-muted-foreground">
									{#if passkey.lastUsedAt}
										{m.account_passkey_last_used({ date: formatDate(passkey.lastUsedAt) || passkey.lastUsedAt })}
									{:else}
										{m.account_passkey_never_used()}
									{/if}
								</div>
							</div>
							<div class="flex shrink-0 items-center gap-1">
								<ArcaneButton
									action="edit"
									tone="ghost"
									size="icon"
									icon={EditIcon}
									customLabel={m.account_passkey_rename()}
									showLabel={false}
									onclick={() => startRename(passkey)}
								/>
								<ArcaneButton
									action="remove"
									tone="ghost"
									size="icon"
									icon={TrashIcon}
									customLabel={m.account_passkey_delete()}
									showLabel={false}
									disabled={onlyWayIn}
									class="text-muted-foreground hover:bg-destructive/10 hover:text-destructive"
									onclick={() => onDelete(passkey)}
								/>
							</div>
						</div>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
	{#if onlyWayIn}
		<p class="py-3 text-xs text-muted-foreground">{m.account_passkey_only_way_in()}</p>
	{/if}
	{#if !passkeySupported}
		<p class="py-3 text-xs text-muted-foreground">{m.account_passkey_unsupported()}</p>
	{/if}

	{#snippet footer()}
		<ArcaneButton action="cancel" customLabel={m.common_close()} onclick={() => (open = false)} />
		<ArcaneButton
			action="create"
			icon={AddIcon}
			customLabel={m.account_passkey_add()}
			loading={adding}
			disabled={adding || !passkeySupported}
			onclick={onAdd}
		/>
	{/snippet}
</ResponsiveDialog>
