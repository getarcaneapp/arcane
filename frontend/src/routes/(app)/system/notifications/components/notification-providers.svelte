<script lang="ts">
	import { useQueryClient } from '@tanstack/svelte-query';
	import { Tabs } from 'bits-ui';
	import { onMount, type Snippet } from 'svelte';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import SettingsSidebar, { sidebarItem } from '#lib/components/settings/settings-sidebar.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { getSettingsFormContext } from '#lib/hooks/settings-form-context.js';
	import { NotificationsIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { notificationSettingsQuery } from '#lib/query/notifications.js';
	import { notificationService } from '#lib/services/notification-service.js';
	import { NOTIFICATION_PROVIDER_KEYS, type NotificationProviderKey } from '#lib/types/ui/notification.js';
	import { GLOBAL_SCOPE } from '#lib/types/ui/role.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import {
		cloneNotificationProviderFormState,
		createNotificationProviderFormState,
		createNotificationSettingsByProvider,
		getNotificationProviderDefinition,
		notificationProviderFormValuesToSettings,
		type NotificationProviderFormState,
		type NotificationSettingsByProvider,
		updateNotificationProviderFormState
	} from '#lib/utils/notification-providers.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import { BuiltInProviderForm } from './providers';

	let { disabled, general }: { disabled: boolean; general: Snippet } = $props();
	const canTestNotifications = $derived(hasPermission('notifications:test', GLOBAL_SCOPE));

	const queryClient = useQueryClient();
	let isLoaded = $state(false);
	let loadError = $state<string | null>(null);
	let isLoading = $state(false);
	let isTesting = $state(false);
	let showUnsavedDialog = $state(false);
	let pendingTestAction: (() => Promise<void>) | null = $state(null);
	let providerTab = $state('general');

	const providerFormRefs = $state<Partial<Record<NotificationProviderKey, BuiltInProviderForm>>>({});
	let savedSettings = $state.raw<NotificationSettingsByProvider>(createNotificationSettingsByProvider());
	let providerValues = $state<NotificationProviderFormState>(createNotificationProviderFormState());
	let providerBaselines = $state.raw<NotificationProviderFormState>(createNotificationProviderFormState());
	const changedProviders = $derived.by(() =>
		NOTIFICATION_PROVIDER_KEYS.filter(
			(provider) => JSON.stringify(providerValues[provider]) !== JSON.stringify(providerBaselines[provider])
		)
	);
	const hasChanges = $derived(changedProviders.length > 0);
	const formContext = getSettingsFormContext();
	let hasSaved = $state(false);
	const form = {
		get hasChanges() {
			return hasChanges;
		},
		get isLoading() {
			return isLoading;
		},
		get hasSaved() {
			return hasSaved;
		},
		saveFunction: onSubmit,
		resetFunction: resetForm
	};
	$effect(() => {
		if (!isLoaded || disabled || (providerTab === 'general' && !hasChanges)) return;
		formContext.register(form);
		return () => formContext.release(form);
	});

	function hasSavedCredential(settings: NotificationSettingsByProvider[NotificationProviderKey], field: string) {
		return settings?.config ? Object.prototype.hasOwnProperty.call(settings.config, field) : false;
	}

	async function loadSettings() {
		loadError = null;
		const result = await tryCatch(
			queryClient.fetchQuery({ ...notificationSettingsQuery(), staleTime: 0, retry: false })
		);
		if (result.error !== null) {
			loadError = extractApiErrorMessage(result.error);
			return;
		}
		savedSettings = createNotificationSettingsByProvider(result.data);
		providerValues = createNotificationProviderFormState(savedSettings);
		providerBaselines = cloneNotificationProviderFormState(providerValues);
		isLoaded = true;
	}

	onMount(() => {
		void loadSettings();
	});

	async function onSubmit() {
		const invalid = changedProviders.find((provider) => !providerFormRefs[provider]?.validate());
		if (invalid) {
			providerTab = invalid;
			toast.error(m.common_form_errors());
			return;
		}

		isLoading = true;
		const errors: string[] = [];
		for (const provider of changedProviders) {
			// Read again, so edits made while an earlier provider was saving are sent too.
			const values = providerFormRefs[provider]?.validate();
			if (!values) continue;
			const settings = notificationProviderFormValuesToSettings(provider, values);
			const result = await tryCatch(notificationService.updateSettings(settings));
			if (result.error !== null) {
				errors.push(
					m.notifications_saved_failed({
						provider: getNotificationProviderDefinition(provider).label(),
						error: extractApiErrorMessage(result.error)
					})
				);
				continue;
			}
			savedSettings = { ...savedSettings, [provider]: result.data };
			if (provider === 'ntfy' && settings.config['password'] === null) {
				providerValues.ntfy.password = '';
				providerValues.ntfy.clearPassword = false;
			}
			providerBaselines = updateNotificationProviderFormState(providerBaselines, provider, providerValues[provider]);
		}
		isLoading = false;

		if (errors.length === 0) {
			hasSaved = true;
			toast.success(m.general_settings_saved());
		} else {
			errors.forEach((err) => toast.error(err));
		}
	}

	function resetForm() {
		providerValues = cloneNotificationProviderFormState(providerBaselines);
	}

	async function testNotification(provider: NotificationProviderKey, testType: string = 'simple') {
		if (hasChanges) {
			pendingTestAction = () => executeTest(provider, testType);
			showUnsavedDialog = true;
			return;
		}
		await executeTest(provider, testType);
	}

	async function executeTest(provider: NotificationProviderKey, testType: string = 'simple') {
		isTesting = true;
		const result = await tryCatch(notificationService.testNotification(provider, testType));
		isTesting = false;
		if (result.error !== null) {
			toast.error(m.notifications_test_failed({ error: extractApiErrorMessage(result.error) }));
			return;
		}
		if (result.data.warning) {
			toast.warning(m.notifications_test_warning({ warning: result.data.warning }));
		} else {
			toast.success(m.notifications_test_success({ provider: getNotificationProviderDefinition(provider).label() }));
		}
	}

	async function handleSaveAndTest() {
		showUnsavedDialog = false;
		await onSubmit();
		if (!hasChanges && pendingTestAction) {
			await pendingTestAction();
		}
		pendingTestAction = null;
	}
</script>

<Tabs.Root
	bind:value={providerTab}
	orientation="vertical"
	class="flex w-full min-w-0 flex-col gap-6 xl:flex-row xl:items-start"
>
	<SettingsSidebar label={m.notifications_title()}>
		<Tabs.List class="contents" aria-label={m.notifications_title()}>
			<Tabs.Trigger
				value="general"
				class={sidebarItem}
				aria-current={providerTab === 'general' ? 'location' : undefined}
			>
				<span class="text-sm font-semibold">{m.common_general()}</span>
			</Tabs.Trigger>
			{#each NOTIFICATION_PROVIDER_KEYS as provider (provider)}
				<Tabs.Trigger
					value={provider}
					class={sidebarItem}
					aria-current={providerTab === provider ? 'location' : undefined}
				>
					<span class="text-sm font-semibold">{getNotificationProviderDefinition(provider).label()}</span>
					{#if isLoaded && providerValues[provider].enabled}
						<span class="text-xs text-muted-foreground">
							{m.common_enabled()}
						</span>
					{/if}
				</Tabs.Trigger>
			{/each}
		</Tabs.List>
	</SettingsSidebar>
	<div class="min-w-0 space-y-4 xl:flex-1">
		<Tabs.Content value="general">{@render general()}</Tabs.Content>
		{#if loadError && providerTab !== 'general'}
			<EmptyState
				icon={NotificationsIcon}
				title={m.common_load_failed({ resource: m.notifications_title() })}
				description={loadError}
				actionLabel={m.common_retry()}
				onAction={loadSettings}
			/>
		{:else if isLoaded}
			{#each NOTIFICATION_PROVIDER_KEYS as provider (provider)}
				<Tabs.Content value={provider}>
					<div class="space-y-4">
						<BuiltInProviderForm
							bind:this={providerFormRefs[provider]}
							{provider}
							bind:values={providerValues[provider]}
							{disabled}
							{isTesting}
							hasExistingCredentials={
								provider === 'matrix'
									? hasSavedCredential(savedSettings.matrix, 'password')
									: savedSettings[provider] !== null
							}
							hasExistingPassword={hasSavedCredential(savedSettings[provider], 'password')}
							hasExistingToken={provider === 'signal' && hasSavedCredential(savedSettings.signal, 'token')}
							onTest={canTestNotifications ? (testType) => testNotification(provider, testType) : undefined}
						/>
					</div>
				</Tabs.Content>
			{/each}
		{/if}
	</div>
</Tabs.Root>

<ResponsiveDialog.Root
	bind:open={showUnsavedDialog}
	title={m.notifications_unsaved_changes_title()}
	contentClass="sm:max-w-lg"
>
	<Dialog.Description>{m.notifications_unsaved_changes_description()}</Dialog.Description>

	{#snippet footer()}
		<ArcaneButton action="cancel" onclick={() => (showUnsavedDialog = false)} />
		<ArcaneButton
			action="confirm"
			onclick={handleSaveAndTest}
			customLabel={m.notifications_unsaved_changes_save_and_test()}
		/>
	{/snippet}
</ResponsiveDialog.Root>
