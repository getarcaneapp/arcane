<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { CopyButton } from '#lib/components/ui/copy-button/index.js';
	import { InfoIcon, RefreshIcon, TrashIcon } from '#lib/icons/index.js';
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
	let createdToken = $state.raw<ApiKeyCreatedDto | null>(null);
	let busy = $state(false);

	function rotate() {
		confirmAndRun({
			title: token ? m.rotate_token() : m.generate_token(),
			message: token ? m.rotate_token_message() : m.generate_token_message(),
			confirmLabel: token ? m.rotate_token() : m.generate_token(),
			destructive: !!token,
			button: 'confirm',
			setLoading: (loading) => (busy = loading),
			run: () => scimService.rotateToken(),
			failureMessage: m.failed_to_update_the_scim_token(),
			onSuccess: async (created) => {
				createdToken = created;
				await configQuery.refetch();
			}
		});
	}

	function revoke() {
		confirmAndRun({
			title: m.revoke_token(),
			message: m.revoke_token_message(),
			confirmLabel: m.revoke_token(),
			destructive: true,
			setLoading: (loading) => (busy = loading),
			run: () => scimService.revokeToken(),
			failureMessage: m.failed_to_update_the_scim_token(),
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
		<Alert.Title>{m.oidc_account_merging_is_off()}</Alert.Title>
		<Alert.Description>{m.oidc_account_merging_description()}</Alert.Description>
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

		<SettingsRow label={m.bearer_token()} description={m.bearer_token_description()}>
			<div class="space-y-3">
				{#if token}
					<div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
						<code class="rounded-xl bg-muted/40 px-1.5 py-0.5 font-mono">{token.keyPrefix}…</code>
						<span>{m.common_created()} {formatDate(token.createdAt)}</span>
						<span aria-hidden="true">·</span>
						<span>{m.last_used()} {formatRelativeTime(token.lastUsedAt) || m.common_never()}</span>
					</div>
				{:else}
					<p class="text-xs text-muted-foreground">{m.no_token_yet()}</p>
				{/if}
				<div class="flex flex-wrap gap-2">
					<ArcaneButton
						action="create"
						tone="outline"
						icon={RefreshIcon}
						customLabel={token ? m.rotate_token() : m.generate_token()}
						loading={busy}
						disabled={busy}
						onclick={rotate}
					/>
					{#if token}
						<ArcaneButton
							action="remove"
							tone="ghost"
							icon={TrashIcon}
							customLabel={m.revoke_token()}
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
			<CopyButton
				text={createdToken.key}
				variant="outline"
				tabindex={0}
				onCopy={(status) => {
					if (status === 'success') toast.success(m.common_key_copied());
					else toast.error(m.common_copy_failed());
				}}
			>
				{m.common_copy()}
			</CopyButton>
			<ArcaneButton
				action="cancel"
				tone="ghost"
				customLabel={m.common_ive_saved_it()}
				onclick={() => (createdToken = null)}
			/>
		</div>
	</div>
{/if}
