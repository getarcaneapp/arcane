<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { CopyButton } from '#lib/components/ui/copy-button/index.js';
	import { CopyIcon, InfoIcon, RefreshIcon, TrashIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { scimConfigQuery } from '#lib/query/scim.js';
	import { scimService } from '#lib/services/scim-service.js';
	import type { ApiKeyCreatedDto } from '#lib/types/apikey.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { confirmAndRun } from '#lib/utils/bulk-actions.js';
	import { formatDate, formatRelativeTime } from '#lib/utils/formatting.js';

	let { mergeAccounts }: { mergeAccounts: boolean } = $props();

	const configQuery = createQuery(() => ({ ...scimConfigQuery(), staleTime: 0 }));
	const token = $derived(configQuery.data?.token);
	let createdToken = $state<ApiKeyCreatedDto | null>(null);
	let busy = $state(false);

	function rotate() {
		confirmAndRun({
			title: token ? m.scim_rotate_token() : m.scim_generate_token(),
			message: token ? m.scim_rotate_token_message() : m.scim_generate_token_message(),
			confirmLabel: token ? m.scim_rotate_token() : m.scim_generate_token(),
			destructive: !!token,
			setLoading: (loading) => (busy = loading),
			run: () => scimService.rotateToken(),
			failureMessage: m.scim_token_failed(),
			onSuccess: async (created) => {
				createdToken = created;
				await configQuery.refetch();
			}
		});
	}

	function revoke() {
		confirmAndRun({
			title: m.scim_revoke_token(),
			message: m.scim_revoke_token_message(),
			confirmLabel: m.scim_revoke_token(),
			destructive: true,
			setLoading: (loading) => (busy = loading),
			run: () => scimService.revokeToken(),
			failureMessage: m.scim_token_failed(),
			onSuccess: async () => {
				createdToken = null;
				toast.success(m.scim_token_revoked());
				await configQuery.refetch();
			}
		});
	}
</script>

{#if !mergeAccounts}
	<Alert.Root variant="warning-subtle">
		<InfoIcon class="h-4 w-4 text-warning" />
		<Alert.Title>{m.scim_merge_accounts_title()}</Alert.Title>
		<Alert.Description>{m.scim_merge_accounts_description()}</Alert.Description>
	</Alert.Root>
{/if}

<SettingsSection>
	{#if configQuery.isPending}
		<p class="text-sm text-muted-foreground">{m.common_loading()}</p>
	{:else if configQuery.isError}
		<p class="text-sm text-destructive">{extractApiErrorMessage(configQuery.error)}</p>
	{:else}
		<SettingsRow label={m.scim_base_url()} description={m.scim_base_url_description()}>
			<div class="flex items-center gap-2">
				<code class="block min-w-0 flex-1 truncate rounded-xl border bg-background px-3 py-2 font-mono text-xs">
					{configQuery.data.baseUrl}
				</code>
				<CopyButton text={configQuery.data.baseUrl} variant="outline" />
			</div>
		</SettingsRow>

		<SettingsRow label={m.scim_token()} description={m.scim_token_description()}>
			<div class="space-y-3">
				{#if token}
					<div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
						<code class="rounded-xl bg-muted/40 px-1.5 py-0.5 font-mono">{token.keyPrefix}…</code>
						<span>{m.common_created()} {formatDate(token.createdAt)}</span>
						<span aria-hidden="true">·</span>
						<span>{m.last_used()} {formatRelativeTime(token.lastUsedAt) || m.common_never()}</span>
					</div>
				{:else}
					<p class="text-xs text-muted-foreground">{m.scim_no_token()}</p>
				{/if}
				<div class="flex flex-wrap gap-2">
					<ArcaneButton
						action="create"
						tone="outline"
						icon={RefreshIcon}
						customLabel={token ? m.scim_rotate_token() : m.scim_generate_token()}
						loading={busy}
						disabled={busy}
						onclick={rotate}
					/>
					{#if token}
						<ArcaneButton
							action="remove"
							tone="ghost"
							icon={TrashIcon}
							customLabel={m.scim_revoke_token()}
							disabled={busy}
							onclick={revoke}
						/>
					{/if}
				</div>
			</div>
		</SettingsRow>
	{/if}
</SettingsSection>

{#if createdToken}
	<div class="space-y-3 rounded-lg border border-primary/30 bg-primary/5 p-4">
		<div>
			<div class="text-sm font-semibold">{m.scim_token_created()}</div>
			<p class="mt-1 text-xs text-muted-foreground">{m.api_key_save_warning()}</p>
		</div>
		<code class="block truncate rounded-xl border bg-background px-3 py-2 font-mono text-xs">{createdToken.key}</code>
		<div class="flex flex-wrap justify-end gap-2">
			<ArcaneButton
				action="base"
				tone="outline"
				customLabel={m.common_copy()}
				icon={CopyIcon}
				onclick={() => {
					void navigator.clipboard.writeText(createdToken!.key);
					toast.success(m.common_key_copied());
				}}
			/>
			<ArcaneButton action="cancel" tone="ghost" customLabel={m.common_ive_saved_it()} onclick={() => (createdToken = null)} />
		</div>
	</div>
{/if}
