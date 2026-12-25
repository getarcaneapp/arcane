<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import ApiKeyFormSheet from '#lib/components/sheets/api-key-form-sheet.svelte';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { AddIcon, ApiKeyIcon, CopyIcon, TrashIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { apiKeysMineQuery } from '#lib/query/api-keys.js';
	import { apiKeyService } from '#lib/services/api-key-service.js';
	import type { ApiKey, ApiKeyCreatedDto } from '#lib/types/apikey.js';
	import type { ApiKeyUpdate, PersonalApiKeyCreate } from '#lib/types/ui/apikey.js';
	import { confirmDeleteApiKey } from '#lib/utils/api-keys.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { formatDate, formatRelativeTime } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	const apiKeysQuery = createQuery(() => ({
		...apiKeysMineQuery(),
		staleTime: 0
	}));
	const apiKeys = $derived<ApiKey[]>(apiKeysQuery.data ?? []);
	let showCreateKeyForm = $state(false);
	let creatingKey = $state(false);
	let deletingKeyId = $state<string | null>(null);
	let createdKey = $state.raw<ApiKeyCreatedDto | null>(null);

	async function refreshApiKeys() {
		const refreshed = await apiKeysQuery.refetch();
		if (refreshed.isError) {
			toast.error(refreshed.error.message || m.common_refresh_failed({ resource: m.api_key_page_title() }));
		}
	}

	async function createApiKey(
		submission:
			| { isEditMode: true; apiKeyId: string; apiKey: ApiKeyUpdate }
			| { isEditMode: false; apiKey: PersonalApiKeyCreate }
	) {
		if (submission.isEditMode) return;
		const apiKey = submission.apiKey;
		creatingKey = true;
		try {
			const created = await tryCatch(
				apiKeyService.createMine({
					name: apiKey.name,
					description: apiKey.description,
					expiresAt: apiKey.expiresAt
				})
			);
			if (created.error !== null) {
				toast.error(created.error.message || m.api_key_create_failed({ name: apiKey.name }));
				return;
			}
			createdKey = created.data;
			showCreateKeyForm = false;
			await refreshApiKeys();
		} finally {
			creatingKey = false;
		}
	}

	function deleteApiKey(id: string, name: string) {
		confirmDeleteApiKey({
			name,
			run: () => apiKeyService.deleteMine(id),
			setLoading: (loading) => (deletingKeyId = loading ? id : null),
			successMessage: () => m.account_api_key_deleted(),
			onDeleted: refreshApiKeys
		});
	}

	function copyKeyToClipboard(key: string) {
		void navigator.clipboard.writeText(key);
		toast.success(m.common_key_copied());
	}
</script>

<section class="space-y-5">
	<div class="flex flex-wrap items-start justify-between gap-3">
		<div class="min-w-0">
			<h2 class="text-base font-semibold tracking-tight sm:text-lg">{m.account_api_keys_title()}</h2>
			<p class="mt-1 text-xs text-muted-foreground sm:text-sm">{m.account_api_keys_description()}</p>
		</div>
		{#if !showCreateKeyForm && !createdKey}
			<ArcaneButton
				action="create"
				tone="outline"
				customLabel={m.account_new_key()}
				icon={AddIcon}
				class="shrink-0"
				onclick={() => (showCreateKeyForm = true)}
			/>
		{/if}
	</div>
	{#if createdKey}
		<div class="mb-4 space-y-3 rounded-lg border border-primary/30 bg-primary/5 p-4">
			<div>
				<div class="truncate text-sm font-semibold">{m.api_key_created_title()}: {createdKey.name}</div>
				<p class="mt-1 text-xs text-muted-foreground">{m.api_key_save_warning()}</p>
			</div>
			<code class="block truncate rounded-xl border bg-background px-3 py-2 font-mono text-xs">
				{createdKey.key}
			</code>
			<div class="flex flex-wrap justify-end gap-2">
				<ArcaneButton
					action="base"
					tone="outline"
					customLabel={m.common_copy()}
					icon={CopyIcon}
					onclick={() => copyKeyToClipboard(createdKey!.key)}
				/>
				<ArcaneButton
					action="cancel"
					tone="ghost"
					customLabel={m.common_ive_saved_it()}
					onclick={() => (createdKey = null)}
				/>
			</div>
		</div>
	{/if}

	{#if apiKeysQuery.isError && apiKeys.length > 0}
		<p class="text-sm text-destructive">{extractApiErrorMessage(apiKeysQuery.error)}</p>
	{/if}

	<div class="overflow-hidden rounded-xl border border-border/70 bg-card/10">
		{#if apiKeysQuery.isPending}
			<div class="flex items-center justify-center gap-2 p-6 text-sm text-muted-foreground">
				<Spinner />
				{m.common_loading()}
			</div>
		{:else if apiKeysQuery.isError && apiKeys.length === 0}
			<div class="p-6 text-center text-sm text-destructive">{extractApiErrorMessage(apiKeysQuery.error)}</div>
		{:else if apiKeys.length === 0}
			<div class="p-6 text-center text-sm text-muted-foreground">
				<ApiKeyIcon class="mx-auto mb-2 size-8 opacity-40" />
				{m.api_keys_empty()}
			</div>
		{:else}
			<ul class="divide-y divide-border/60">
				{#each apiKeys as key (key.id)}
					<li class="px-4 py-3">
						<div class="flex items-start justify-between gap-2">
							<div class="min-w-0 flex-1">
								<div class="truncate text-sm font-medium">{key.name}</div>
								{#if key.description}
									<div class="mt-0.5 truncate text-xs text-muted-foreground">{key.description}</div>
								{/if}
							</div>
							<ArcaneButton
								action="remove"
								tone="ghost"
								size="icon"
								icon={TrashIcon}
								customLabel={m.common_delete()}
								showLabel={false}
								loading={deletingKeyId === key.id}
								disabled={deletingKeyId !== null}
								class="shrink-0 text-muted-foreground hover:bg-destructive/10 hover:text-destructive"
								onclick={() => deleteApiKey(key.id, key.name)}
							/>
						</div>
						<div class="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
							<code class="rounded-xl bg-muted/40 px-1.5 py-0.5 font-mono">{key.keyPrefix}…</code>
							{#if formatDate(key.createdAt)}
								<span>{m.common_created()} {formatDate(key.createdAt)}</span>
								<span aria-hidden="true">·</span>
							{/if}
							<span>{m.last_used()} {formatRelativeTime(key.lastUsedAt) || m.common_never()}</span>
						</div>
					</li>
				{/each}
			</ul>
		{/if}
	</div>
</section>

<ApiKeyFormSheet
	bind:open={showCreateKeyForm}
	apiKeyToEdit={null}
	mode="personal"
	onSubmit={createApiKey}
	isLoading={creatingKey}
/>
