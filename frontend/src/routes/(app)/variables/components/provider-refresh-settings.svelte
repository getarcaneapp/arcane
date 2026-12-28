<script lang="ts">
	import type { Provider, Settings } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Switch } from '@getarcaneapp/ui/switch';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import JobScheduleButton from '#lib/components/job-card/job-schedule-button.svelte';
	import JobScheduleDialog from '#lib/components/job-card/job-schedule-dialog.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { ResetIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { environmentJobsQuery } from '#lib/query/jobs.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { providerService } from '#lib/services/provider-service.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import { LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
	import { GLOBAL_SCOPE } from '#lib/types/ui/role.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	type ScheduleTarget = {
		name: string;
		settingsKey: 'providerRefreshInterval' | 'refreshInterval';
		schedule: string;
		save: (update: Record<string, string>) => Promise<void>;
	};

	let { providers }: { providers: Provider[] } = $props();

	const queryClient = useQueryClient();
	const defaultSchedule = $derived(settingsStore.current?.providerRefreshInterval);
	const defaultEnabled = $derived(settingsStore.current?.providerRefreshEnabled);
	const canEditDefault = $derived(!settingsStore.readOnly && hasPermission('settings:update', GLOBAL_SCOPE));
	const canEditProviders = $derived(hasPermission('variables:providers:update', GLOBAL_SCOPE));
	const jobsQuery = createQuery(() => ({
		...environmentJobsQuery(LOCAL_DOCKER_ENVIRONMENT_ID),
		enabled: hasPermission('jobs:list', LOCAL_DOCKER_ENVIRONMENT_ID)
	}));

	let savingEnabled = $state(false);
	let resettingId = $state<string | null>(null);
	let scheduleTarget = $state.raw<ScheduleTarget | null>(null);
	let scheduleOpen = $state(false);

	async function saveDefault(changes: Partial<Settings>) {
		await settingsStore.save(changes);
		await queryClient.invalidateQueries({ queryKey: queryKeys.jobs.list(LOCAL_DOCKER_ENVIRONMENT_ID) });
	}

	async function saveProvider(provider: Provider, refreshInterval: string) {
		await providerService.update(provider.id, { refreshInterval });
		await Promise.all([
			queryClient.invalidateQueries({ queryKey: queryKeys.providers.all }),
			queryClient.invalidateQueries({ queryKey: queryKeys.jobs.list(LOCAL_DOCKER_ENVIRONMENT_ID) })
		]);
	}

	async function setEnabled(enabled: boolean) {
		savingEnabled = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(saveDefault({ providerRefreshEnabled: enabled })),
			message: m.common_update_failed({ resource: m.settings() }),
			setLoadingState: (value) => (savingEnabled = value),
			onSuccess: () => {
				toast.success(m.common_update_success({ resource: m.settings() }));
			}
		});
	}

	async function resetProvider(provider: Provider) {
		resettingId = provider.id;
		await handleApiResultWithCallbacks({
			result: await tryCatch(saveProvider(provider, '')),
			message: m.jobs_schedule_update_failed(),
			setLoadingState: (value) => (resettingId = value ? provider.id : null),
			onSuccess: () => {
				toast.success(m.jobs_schedule_updated());
			}
		});
	}

	function openSchedule(target: ScheduleTarget) {
		scheduleTarget = target;
		scheduleOpen = true;
	}

	function providerStatus(provider: Provider): string | undefined {
		if (!provider.enabled) return m.common_disabled();
		if (!provider.refreshInterval && defaultEnabled === false) return m.default_schedule_off();
		return undefined;
	}
</script>

<div class="space-y-8">
	{#if defaultSchedule}
		<SettingsSection title={m.default_schedule()}>
			<SettingsRow
				for="providerRefreshEnabled"
				label={m.common_enabled()}
				description={m.default_provider_schedule_description()}
				layout="switch"
				lock={settingsStore.lock('providerRefreshEnabled')}
			>
				{#snippet children({ describedBy })}
					<Switch
						id="providerRefreshEnabled"
						aria-label={m.default_schedule()}
						checked={defaultEnabled === true}
						disabled={!canEditDefault || savingEnabled}
						onCheckedChange={(checked) => void setEnabled(checked)}
						aria-describedby={describedBy}
					/>
				{/snippet}
			</SettingsRow>
			<SettingsRow label={m.jobs_schedule()} layout="switch" lock={settingsStore.lock('providerRefreshInterval')}>
				<JobScheduleButton
					schedule={defaultSchedule}
					disabled={!canEditDefault || settingsStore.isLocked('providerRefreshInterval')}
					onclick={() =>
						openSchedule({
							name: m.default_schedule(),
							settingsKey: 'providerRefreshInterval',
							schedule: defaultSchedule,
							save: saveDefault
						})
					}
				/>
			</SettingsRow>
		</SettingsSection>
	{/if}

	{#if providers.length > 0}
		<SettingsSection title={m.providers()}>
			{#each providers as provider (provider.id)}
				<SettingsRow label={provider.name} description={providerStatus(provider)} layout="switch">
					<div class="flex items-center gap-2">
						{#if provider.refreshInterval && canEditProviders}
							<ArcaneButton
								action="base"
								size="icon"
								icon={ResetIcon}
								title={m.use_default_schedule()}
								aria-label={m.use_default_schedule()}
								loading={resettingId === provider.id}
								disabled={resettingId !== null}
								onclick={() => resetProvider(provider)}
							/>
						{/if}
						<JobScheduleButton
							schedule={provider.refreshInterval}
							disabled={!canEditProviders}
							onclick={() =>
								openSchedule({
									name: provider.name,
									settingsKey: 'refreshInterval',
									schedule: provider.refreshInterval || defaultSchedule || '',
									save: ({ refreshInterval = '' }) => saveProvider(provider, refreshInterval)
								})
							}
						/>
					</div>
				</SettingsRow>
			{/each}
		</SettingsSection>
	{/if}
</div>

{#if scheduleTarget}
	{#key scheduleTarget}
		<JobScheduleDialog
			name={scheduleTarget.name}
			settingsKey={scheduleTarget.settingsKey}
			schedule={scheduleTarget.schedule}
			timezone={jobsQuery.data?.timezone}
			save={scheduleTarget.save}
			bind:open={scheduleOpen}
			onUpdate={() => (scheduleOpen = false)}
		/>
	{/key}
{/if}
