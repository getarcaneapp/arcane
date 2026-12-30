<script module lang="ts">
	import { m } from '#lib/paraglide/messages.js';

	export interface NotificationProviderTestOption {
		label: string;
		testType?: string;
	}

	export function getDefaultNotificationProviderTestOptions(): NotificationProviderTestOption[] {
		return [
			{ label: m.notifications_email_test_simple(), testType: 'simple' },
			{ label: m.notifications_email_test_image_update(), testType: 'image-update' },
			{ label: m.notifications_email_test_batch_image_update(), testType: 'batch-image-update' },
			{ label: m.notifications_test_vulnerability_notification(), testType: 'vulnerability-found' },
			{ label: m.notifications_test_prune_report_notification(), testType: 'prune-report' },
			{ label: m.notifications_test_auto_heal_notification(), testType: 'auto-heal' },
			{ label: m.notifications_test_metrics_alert_notification(), testType: 'metrics-alert' },
			{ label: m.risk_score_alert(), testType: 'risk-alert' },
			{ label: m.notifications_test_container_event_notification(), testType: 'container-event' },
			{ label: m.deployment_successful(), testType: 'deployment-successful' },
			{ label: m.progress_deploy_failed(), testType: 'deployment-failed' }
		];
	}
</script>

<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';

	import { ArrowDownIcon, SendEmailIcon, type IconType } from '#lib/icons/index.js';

	interface Props {
		disabled?: boolean;
		isTesting?: boolean;
		onTest?: (testType?: string) => void;
		options?: NotificationProviderTestOption[];
		label?: string;
		icon?: IconType;
		inline?: boolean;
	}

	let {
		disabled = false,
		isTesting = false,
		onTest,
		options = getDefaultNotificationProviderTestOptions(),
		label = m.notifications_test_notification(),
		icon = SendEmailIcon,
		inline = false
	}: Props = $props();

	const ItemIcon = $derived(icon);
</script>

{#snippet menu()}
	<DropdownMenu.Root>
		<DropdownMenu.Trigger disabled={disabled || isTesting}>
			<ArcaneButton
				action="base"
				tone="outline"
				disabled={disabled || isTesting}
				loading={isTesting}
				{icon}
				customLabel={label}
			>
				<ArrowDownIcon class="ml-2 size-4" />
			</ArcaneButton>
		</DropdownMenu.Trigger>
		<DropdownMenu.Content align="start">
			{#each options as option (`${option.label}-${option.testType ?? 'default'}`)}
				<DropdownMenu.Item onclick={() => onTest?.(option.testType)}>
					<ItemIcon class="size-4" />
					{option.label}
				</DropdownMenu.Item>
			{/each}
		</DropdownMenu.Content>
	</DropdownMenu.Root>
{/snippet}

{#if onTest}
	{#if inline}
		{@render menu()}
	{:else}
		<div class="flex justify-end px-5 py-4">
			{@render menu()}
		</div>
	{/if}
{/if}
