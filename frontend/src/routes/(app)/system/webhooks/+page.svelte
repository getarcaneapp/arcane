<script lang="ts">
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import type { ActionButton } from '#lib/components/action-button-group/types.js';
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import WebhookFormSheet from '#lib/components/sheets/webhook-form-sheet.svelte';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { Snippet } from '#lib/components/ui/snippet/index.js';
	import { SettingsPageLayout } from '#lib/layouts/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { webhookListQuery } from '#lib/query/webhooks.js';
	import { webhookService } from '#lib/services/webhook-service.js';
	import type { WebhookCreate } from '#lib/types/ui/webhook.js';
	import type { Webhook, WebhookCreated } from '#lib/types/webhook.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { type EnvironmentRow, hasShownPermission, readableEnvironments } from '#lib/utils/environments.js';
	import { ResourceListPageState, scopedQueryOptions } from '#lib/utils/resource-list-page.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import WebhookTable from './components/webhook-table.svelte';

	let { data } = $props();
	const queryClient = useQueryClient();

	const pageState = new ResourceListPageState(untrack(() => data.webhookRequestOptions));

	const webhooksQuery = createQuery(() =>
		scopedQueryOptions(
			pageState.scope,
			webhookListQuery(pageState.scope, readableEnvironments('webhooks:list'), pageState.requestOptions)
		)
	);

	const resourcesReady = $derived(webhooksQuery.data?.envId === pageState.scope);
	const webhooks = $derived(webhooksQuery.data?.value ?? data.webhooks);

	const isDialogOpen = $state({
		form: false,
		showToken: false
	});

	let newlyCreatedWebhook = $state.raw<WebhookCreated | null>(null);

	let editing = $state.raw<EnvironmentRow<Webhook>>();
	let saving = $state(false);

	let newlyCreatedWebhookUrl = $derived.by(() => {
		if (!newlyCreatedWebhook?.token) {
			return '';
		}

		const origin = globalThis.location?.origin ?? '';
		return `${origin}/api/webhooks/trigger/${encodeURIComponent(newlyCreatedWebhook.token)}`;
	});

	async function handleSaveWebhook(webhook: WebhookCreate, environmentId: string) {
		saving = true;
		if (editing) {
			const { name, targetType, actionType, ...targets } = webhook;
			await handleApiResultWithCallbacks({
				result: await tryCatch(webhookService.update(editing.id, targets, environmentId)),
				message: m.common_update_failed({ resource: name }),
				setLoadingState: (value) => (saving = value),
				onSuccess: async () => {
					toast.success(m.common_update_success({ resource: name }));
					isDialogOpen.form = false;
					await queryClient.invalidateQueries({ queryKey: queryKeys.webhooks.all });
				}
			});
			return;
		}
		const result = await tryCatch(webhookService.create(webhook, environmentId));
		await handleApiResultWithCallbacks({
			result,
			message: m.webhook_create_failed({ name: webhook.name }),
			setLoadingState: (value) => (saving = value),
			onSuccess: async (created) => {
				toast.success(m.webhook_create_success({ name: webhook.name }));
				await queryClient.invalidateQueries({ queryKey: queryKeys.webhooks.all });
				isDialogOpen.form = false;
				newlyCreatedWebhook = created as WebhookCreated;
				isDialogOpen.showToken = true;
			}
		});
	}

	const actionButtons: ActionButton[] = $derived.by(() => {
		if (!hasShownPermission('webhooks:create')) return [];
		return [
			{
				id: 'create',
				action: 'create',
				placement: 'primary',
				label: m.create_webhook(),
				onclick: () => {
					editing = undefined;
					isDialogOpen.form = true;
				},
				loading: saving,
				disabled: saving
			}
		];
	});
</script>

<SettingsPageLayout
	title={m.webhook_page_title()}
	description={m.webhook_page_description()}
	pageType="management"
	{actionButtons}
>
	{#snippet mainContent()}
		{#if resourcesReady}
			{#key pageState.scope}
				<WebhookTable
					{webhooks}
					bind:requestOptions={pageState.requestOptions}
					onRetry={() => webhooksQuery.refetch()}
					onEdit={(item) => {
						editing = item;
						isDialogOpen.form = true;
					}}
				/>
			{/key}
		{/if}
	{/snippet}

	{#snippet additionalContent()}
		{#if isDialogOpen.form}
			<WebhookFormSheet
				bind:open={isDialogOpen.form}
				existing={editing}
				onSubmit={handleSaveWebhook}
				isLoading={saving}
			/>
		{/if}

		<ResponsiveDialog.Root
			bind:open={isDialogOpen.showToken}
			title={m.webhook_created_title()}
			description={m.webhook_created_description()}
			contentClass="!max-w-fit"
		>
			<div class="space-y-4 py-4">
				<div class="rounded-lg bg-muted p-4">
					<p class="mb-2 text-sm font-medium text-muted-foreground">{m.webhook_url()}</p>
					<Snippet
						text={newlyCreatedWebhookUrl}
						onCopy={(status) => {
							if (status === 'success') {
								toast.success(m.webhook_token_copied());
							}
						}}
					/>
				</div>
				<div class="rounded-lg border border-warning/30 bg-warning/10 p-4">
					<p class="text-sm text-warning">
						<strong>{m.common_important()}:</strong>
						{m.webhook_token_warning()}
					</p>
				</div>
			</div>
			{#snippet footer()}
				<ArcaneButton action="confirm" onclick={() => (isDialogOpen.showToken = false)} customLabel={m.common_done()} />
			{/snippet}
		</ResponsiveDialog.Root>
	{/snippet}
</SettingsPageLayout>
