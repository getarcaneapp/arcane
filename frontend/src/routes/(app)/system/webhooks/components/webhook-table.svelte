<script lang="ts">
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import type { ColumnSpec, MobileFieldVisibility } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import IfPermitted from '#lib/components/if-permitted.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { CopyButton } from '#lib/components/ui/copy-button/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { EditIcon, EyeOffIcon, EyeOnIcon, TrashIcon, GlobeIcon } from '#lib/icons/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { webhookService } from '#lib/services/webhook-service.js';
	import type { Paginated } from '#lib/types/base.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import type { Webhook } from '#lib/types/webhook.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import type { EnvironmentPage, EnvironmentRow } from '#lib/utils/environments.js';
	import { formatDateTime } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	type WebhookRow = EnvironmentRow<Webhook>;

	let {
		webhooks,
		requestOptions = $bindable(),
		onRetry,
		onEdit
	}: {
		webhooks: EnvironmentPage<Paginated<Webhook>>;
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
		onEdit: (item: WebhookRow) => void;
	} = $props();

	const queryClient = useQueryClient();

	const isLoading = $state({ removing: false, toggling: false });
	let mobileFieldVisibility = $state.raw<MobileFieldVisibility>({});

	function formatDate(dateString?: string): string {
		if (!dateString) return '-';
		return formatDateTime(dateString) || dateString;
	}

	function targetTypeLabel(type: string): string {
		switch (type) {
			case 'container':
				return m.container();
			case 'project':
				return m.project();
			case 'updater':
				return m.updater();
			case 'gitops':
				return m.gitops();
			case 'provider':
				return m.provider();
			default:
				return type;
		}
	}

	function actionTypeLabel(type: string): string {
		switch (type) {
			case 'update':
				return m.common_update();
			case 'start':
				return m.common_start();
			case 'stop':
				return m.common_stop();
			case 'restart':
				return m.common_restart();
			case 'redeploy':
				return m.common_redeploy();
			case 'up':
				return m.common_up();
			case 'down':
				return m.common_down();
			case 'run':
				return m.webhook_action_type_run();
			case 'sync':
				return m.resource_sync_cap();
			case 'refresh':
				return m.common_refresh();
			default:
				return type;
		}
	}

	function targetNameLabel(webhook: Webhook): string {
		let target = webhook.targetName?.trim() || webhook.targetId || '-';
		if (webhook.targetMode === 'all') target = m.all_on_this_agent();
		else if (webhook.targetMode === 'repository')
			target = `${m.resource_repository_cap()}: ${webhook.targetName || webhook.repositoryId}`;
		else if (webhook.resourceIds && webhook.resourceIds.length > 1)
			target = m.selected_count({ count: webhook.resourceIds.length });
		return [
			target,
			webhook.branch,
			webhook.changedFilesOnly && m.changed_managed_files_only(),
			webhook.skipDisabled && m.skip_disabled_syncs()
		]
			.filter(Boolean)
			.join(' · ');
	}

	function webhookStatusLabel(webhook: Webhook): string {
		return webhook.enabled ? m.common_enabled() : m.common_disabled();
	}

	function webhookStatusVariant(webhook: Webhook): 'green' | 'gray' {
		return webhook.enabled ? 'green' : 'gray';
	}

	async function handleToggleWebhook(webhook: WebhookRow) {
		const name = webhook.name;
		const enabling = !webhook.enabled;
		isLoading.toggling = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(webhookService.update(webhook.id, { enabled: enabling }, webhook.environmentId)),
			message: enabling ? m.webhook_enable_failed({ name }) : m.webhook_disable_failed({ name }),
			setLoadingState: (value) => (isLoading.toggling = value),
			onSuccess: async () => {
				toast.success(enabling ? m.webhook_enable_success({ name }) : m.webhook_disable_success({ name }));
				await queryClient.invalidateQueries({ queryKey: queryKeys.webhooks.all });
			}
		});
	}

	async function handleDeleteWebhook(webhook: WebhookRow) {
		const name = webhook.name;
		openConfirmDialog({
			title: m.webhook_delete_title({ name }),
			message: m.webhook_delete_message({ name }),
			confirm: {
				label: m.common_delete(),
				destructive: true,
				action: async () => {
					isLoading.removing = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(webhookService.delete(webhook.id, webhook.environmentId)),
						message: m.webhook_delete_failed({ name }),
						setLoadingState: (value) => (isLoading.removing = value),
						onSuccess: async () => {
							toast.success(m.webhook_delete_success({ name }));
							await queryClient.invalidateQueries({ queryKey: queryKeys.webhooks.all });
						}
					});
				}
			}
		});
	}

	const columns = $derived([
		{ accessorKey: 'name', title: m.common_name(), sortable: true, cell: NameCell },
		...environmentColumns<WebhookRow>(),
		{ accessorKey: 'enabled', title: m.common_status(), sortable: true, cell: StatusCell },
		{ accessorKey: 'tokenPrefix', title: m.webhook_col_token_prefix(), sortable: true, cell: TokenPrefixCell },
		{ accessorKey: 'targetType', title: m.target_type(), sortable: true, cell: TargetTypeCell },
		{ accessorKey: 'actionType', title: m.webhook_col_action_type(), sortable: true, cell: ActionTypeCell },
		{ accessorKey: 'targetName', title: m.target(), sortable: true, cell: TargetNameCell },
		{ accessorKey: 'lastTriggeredAt', title: m.webhook_col_last_triggered(), sortable: true, cell: LastTriggeredCell },
		{ accessorKey: 'createdAt', title: m.common_created(), sortable: true, cell: CreatedCell }
	] satisfies ColumnSpec<WebhookRow>[]);

	const mobileFields = [
		{ id: 'enabled', label: m.common_status(), defaultVisible: true },
		{ id: 'tokenPrefix', label: m.webhook_col_token_prefix(), defaultVisible: true },
		{ id: 'targetType', label: m.target_type(), defaultVisible: true },
		{ id: 'actionType', label: m.webhook_col_action_type(), defaultVisible: true },
		{ id: 'targetName', label: m.target(), defaultVisible: true },
		{ id: 'lastTriggeredAt', label: m.webhook_col_last_triggered(), defaultVisible: true },
		{ id: 'createdAt', label: m.common_created(), defaultVisible: false }
	];
</script>

<ArcaneTable
	persistKey="arcane-webhooks-table"
	items={webhooks}
	bind:requestOptions
	bind:mobileFieldVisibility
	selectionDisabled={true}
	withoutSearch
	{onRetry}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={WebhookMobileCardSnippet}
>
	{#snippet emptyState()}
		<EmptyState icon={GlobeIcon} title={m.webhook_empty_title()} description={m.webhook_empty_description()} />
	{/snippet}
</ArcaneTable>

{#snippet NameCell({ item }: { item: WebhookRow })}
	<span class="font-medium">{item.name}</span>
{/snippet}

{#snippet StatusCell({ item }: { item: WebhookRow })}
	<Badge variant={webhookStatusVariant(item)} minWidth="20">{webhookStatusLabel(item)}</Badge>
{/snippet}

{#snippet TokenPrefixCell({ item }: { item: WebhookRow })}
	<div class="flex items-center gap-2">
		<code class="rounded-xl bg-muted px-2 py-1 text-xs">{item.tokenPrefix}...</code>
		<CopyButton text={item.tokenPrefix} class="size-6" />
	</div>
{/snippet}

{#snippet TargetTypeCell({ item }: { item: WebhookRow })}
	<span class="rounded-xl bg-muted px-2 py-1 text-xs font-medium">{targetTypeLabel(item.targetType)}</span>
{/snippet}

{#snippet ActionTypeCell({ item }: { item: WebhookRow })}
	<span class="rounded-xl bg-muted px-2 py-1 text-xs font-medium">{actionTypeLabel(item.actionType)}</span>
{/snippet}

{#snippet TargetNameCell({ item }: { item: WebhookRow })}
	<span class="block max-w-xs text-wrap wrap-anywhere text-muted-foreground" title={item.resourceIds?.join(', ')}>
		{targetNameLabel(item)}
	</span>
{/snippet}

{#snippet LastTriggeredCell({ item }: { item: WebhookRow })}
	<span class="text-muted-foreground">{formatDate(item.lastTriggeredAt)}</span>
{/snippet}

{#snippet CreatedCell({ item }: { item: WebhookRow })}
	<span class="text-muted-foreground">{formatDate(item.createdAt)}</span>
{/snippet}

{#snippet WebhookMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: WebhookRow;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={{ component: GlobeIcon, variant: 'blue' }}
		title={(item: Webhook) => item.name}
		subtitle={(item: Webhook) => ((mobileFieldVisibility['targetName'] ?? true) ? targetNameLabel(item) : null)}
		badges={[
			(item: Webhook) => ({
				variant: webhookStatusVariant(item),
				text: webhookStatusLabel(item)
			})
		]}
		fields={[
			{
				label: m.webhook_col_token_prefix(),
				getValue: (item: Webhook) => `${item.tokenPrefix}...`,
				icon: GlobeIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['tokenPrefix'] ?? true
			},
			{
				label: m.target_type(),
				getValue: (item: Webhook) => targetTypeLabel(item.targetType),
				icon: GlobeIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['targetType'] ?? true
			},
			{
				label: m.webhook_col_action_type(),
				getValue: (item: Webhook) => actionTypeLabel(item.actionType),
				icon: GlobeIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['actionType'] ?? true
			},
			{
				label: m.target(),
				getValue: (item: Webhook) => targetNameLabel(item),
				icon: GlobeIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['targetName'] ?? true
			},
			{
				label: m.webhook_col_last_triggered(),
				getValue: (item: Webhook) => formatDate(item.lastTriggeredAt),
				icon: GlobeIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['lastTriggeredAt'] ?? true
			},
			{
				label: m.common_created(),
				getValue: (item: Webhook) => formatDate(item.createdAt),
				icon: GlobeIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['createdAt'] ?? false
			}
		]}
		rowActions={RowActions}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: WebhookRow })}
	<RowActionsMenu name={item.name}>
		<IfPermitted perm="webhooks:update" envId={item.environmentId}>
			{#if item.targetType === 'project' || item.targetType === 'gitops'}
				<DropdownMenu.Item onclick={() => onEdit(item)}>
					<EditIcon class="size-4" />
					{m.edit_webhook_targets()}
				</DropdownMenu.Item>
			{/if}
			<DropdownMenu.Item onclick={() => handleToggleWebhook(item)} disabled={isLoading.toggling}>
				{#if item.enabled}
					<EyeOffIcon class="size-4" />
					{m.common_disable()}
				{:else}
					<EyeOnIcon class="size-4" />
					{m.common_enable()}
				{/if}
			</DropdownMenu.Item>
		</IfPermitted>
		<IfPermitted perm="webhooks:delete" envId={item.environmentId}>
			<DropdownMenu.Separator />
			<DropdownMenu.Item variant="destructive" onclick={() => handleDeleteWebhook(item)}>
				<TrashIcon class="size-4" />
				{m.common_delete()}
			</DropdownMenu.Item>
		</IfPermitted>
	</RowActionsMenu>
{/snippet}
