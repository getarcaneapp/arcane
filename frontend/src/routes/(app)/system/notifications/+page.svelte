<script lang="ts">
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { SettingsPageLayout } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { apnsStatusQuery } from '#lib/query/notifications.js';
	import { apnsService } from '#lib/services/apns-service.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import type { ApnsDevice } from '#lib/types/apns.js';
	import { GLOBAL_SCOPE } from '#lib/types/role.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { formatRelativeTime } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import NotificationProviders from './components/notification-providers.svelte';

	const isReadOnly = $derived(settingsStore.readOnly);
	const canListNotifications = $derived(hasPermission('notifications:list', GLOBAL_SCOPE));
	const canUpdateNotifications = $derived(hasPermission('notifications:update', GLOBAL_SCOPE));
	const canWriteSettings = $derived(hasPermission('settings:update', GLOBAL_SCOPE));
	const mobilePushEnabled = $derived(settingsStore.current?.apnsEnabled === true);
	let savingMobilePush = $state(false);
	const releaseLinksEnabled = $derived(settingsStore.current?.notificationsIncludeReleaseLinks !== false);
	let savingReleaseLinks = $state(false);
	const queryClient = useQueryClient();
	const mobileDevicesQuery = createQuery(() => ({
		...apnsStatusQuery(),
		enabled: mobilePushEnabled,
		staleTime: 0
	}));
	const mobileDevices = $derived<ApnsDevice[]>(mobilePushEnabled ? (mobileDevicesQuery.data?.devices ?? []) : []);
	let testingDeviceId = $state<string | null>(null);

	async function handleMobilePushToggle(enabled: boolean) {
		savingMobilePush = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(settingsStore.save({ apnsEnabled: enabled })),
			message: m.common_update_failed({ resource: m.settings() }),
			setLoadingState: (value) => (savingMobilePush = value),
			onSuccess: () => {
				if (!enabled) queryClient.removeQueries({ queryKey: apnsStatusQuery().queryKey });
				toast.success(m.common_update_success({ resource: m.settings() }));
			}
		});
	}

	async function handleReleaseLinksToggle(enabled: boolean) {
		savingReleaseLinks = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(settingsStore.save({ notificationsIncludeReleaseLinks: enabled })),
			message: m.common_update_failed({ resource: m.settings() }),
			setLoadingState: (value) => (savingReleaseLinks = value),
			onSuccess: () => {
				toast.success(m.common_update_success({ resource: m.settings() }));
			}
		});
	}

	async function testMobileDevice(device: ApnsDevice) {
		testingDeviceId = device.id;
		const { error } = await tryCatch(apnsService.testDevice(device.id));
		testingDeviceId = null;
		if (error) {
			toast.error(extractApiErrorMessage(error));
			return;
		}
		toast.success(m.notifications_mobile_test_sent({ device: device.label || device.id }));
	}

	function removeMobileDevice(device: ApnsDevice) {
		const deviceName = device.label || device.id;
		openConfirmDialog({
			title: m.common_remove_title({ resource: deviceName }),
			message: m.common_remove_confirm({ resource: deviceName }),
			confirm: {
				label: m.common_remove(),
				destructive: true,
				action: async () => {
					const { error } = await tryCatch(apnsService.deleteDevice(device.id));
					if (error) {
						toast.error(extractApiErrorMessage(error));
						return;
					}
					toast.success(m.notifications_mobile_device_removed({ device: deviceName }));
					await mobileDevicesQuery.refetch();
				}
			}
		});
	}
</script>

<SettingsPageLayout
	title={m.notifications_title()}
	description={m.notifications_description()}
	pageType="form"
	showReadOnlyTag={isReadOnly}
>
	{#snippet mainContent()}
		<fieldset disabled={isReadOnly} class="relative w-full min-w-0">
			<SettingsSection>
				<SettingsRow
					for="apnsEnabled"
					label={m.notifications_mobile_push_label()}
					description={m.notifications_mobile_push_description()}
					warningText={m.notifications_mobile_push_external_warning()}
					layout="switch"
					lock={settingsStore.lock('apnsEnabled')}
				>
					{#snippet children({ describedBy })}
						<Switch
							id="apnsEnabled"
							checked={mobilePushEnabled}
							disabled={isReadOnly || !canWriteSettings || savingMobilePush}
							onCheckedChange={(checked) => void handleMobilePushToggle(checked)}
							aria-describedby={describedBy}
						/>
					{/snippet}
				</SettingsRow>
				<SettingsRow
					for="notificationsIncludeReleaseLinks"
					label={m.notifications_release_links_label()}
					description={m.notifications_release_links_description()}
					layout="switch"
					lock={settingsStore.lock('notificationsIncludeReleaseLinks')}
				>
					{#snippet children({ describedBy })}
						<Switch
							id="notificationsIncludeReleaseLinks"
							checked={releaseLinksEnabled}
							disabled={isReadOnly || !canWriteSettings || savingReleaseLinks}
							onCheckedChange={(checked) => void handleReleaseLinksToggle(checked)}
							aria-describedby={describedBy}
						/>
					{/snippet}
				</SettingsRow>
				{#if mobilePushEnabled}
					<SettingsRow label={m.notifications_mobile_devices()} layout="wide">
						{#if mobileDevices.length === 0}
							<p class="text-xs text-muted-foreground">{m.notifications_mobile_devices_empty()}</p>
						{:else}
							<ul class="divide-y divide-border/40">
								{#each mobileDevices as device (device.id)}
									<li class="flex items-center justify-between gap-3 py-2">
										<div class="min-w-0">
											<p class="truncate text-sm">{device.label || device.id}</p>
											{#if device.lastSeenAt}
												<p class="text-xs text-muted-foreground">{formatRelativeTime(device.lastSeenAt)}</p>
											{/if}
										</div>
										<div class="flex shrink-0 items-center gap-2">
											<ArcaneButton
												action="test"
												loading={testingDeviceId === device.id}
												onclick={() => testMobileDevice(device)}
											/>
											<ArcaneButton action="remove" onclick={() => removeMobileDevice(device)} />
										</div>
									</li>
								{/each}
							</ul>
						{/if}
					</SettingsRow>
				{/if}
			</SettingsSection>
			{#if canListNotifications}
				<SettingsSection
					title={m.notifications_providers_title()}
					description={m.notifications_providers_description()}
					variant="plain"
					class="mt-6"
				>
					<NotificationProviders disabled={isReadOnly || !canUpdateNotifications} />
				</SettingsSection>
			{/if}
		</fieldset>
	{/snippet}
</SettingsPageLayout>
