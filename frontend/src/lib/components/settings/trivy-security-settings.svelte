<script lang="ts">
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { onMount, type Snippet } from 'svelte';
	import { toast } from 'svelte-sonner';

	import FeatureDisabled from '#lib/components/features/feature-disabled.svelte';
	import SearchableSelect from '#lib/components/form/searchable-select.svelte';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import SettingsPanels from '#lib/components/settings/settings-panels.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { networkListForEnvironmentQuery } from '#lib/query/networks.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { featureStore } from '#lib/stores/features.store.svelte.js';
	import type { SettingKey, Settings } from '#lib/types/settings.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import type { MixedSettingValue } from '#lib/types/ui/settings.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { arcaneImageRegistryOptions, arcaneTrivyDbImages } from '#lib/utils/registry.js';

	type TrivySecurityFormValues = Pick<
		Settings,
		| 'trivyDbRegistry'
		| 'trivyNetwork'
		| 'trivySecurityOpts'
		| 'trivyPrivileged'
		| 'trivyResourceLimitsEnabled'
		| 'trivyCpuLimit'
		| 'trivyMemoryLimitMb'
		| 'trivyConcurrentScanContainers'
		| 'trivyServerEnabled'
		| 'trivyServerUrl'
		| 'trivyServerToken'
		| 'trivyIgnoreUnfixed'
		| 'vulnerabilityThreatIntelEnabled'
		| 'trivyConfig'
		| 'trivyIgnore'
	>;

	type FormField<T> = {
		value: T;
		error: string | null;
	};

	type TrivySecurityFormInputs = Record<string, FormField<unknown>> & {
		[K in keyof TrivySecurityFormValues]: FormField<TrivySecurityFormValues[K]>;
	};

	let {
		formInputs = $bindable(),
		environmentId,
		updateGate,
		mixed
	}: {
		formInputs: TrivySecurityFormInputs;
		environmentId: string;
		updateGate?: Snippet;
		mixed: (key: SettingKey) => MixedSettingValue[] | undefined;
	} = $props();

	type TrivyNetworkOption = {
		value: string;
		label: string;
		description?: string;
	};

	const baseTrivyNetworkOptions: TrivyNetworkOption[] = [
		{
			value: '',
			label: m.auto(),
			description: m.security_trivy_network_auto_description()
		},
		{ value: 'bridge', label: m.security_trivy_network_bridge() },
		{ value: 'host', label: m.security_trivy_network_host() },
		{ value: 'none', label: m.security_trivy_network_none() }
	];

	const queryClient = useQueryClient();
	const networkRequest: SearchPaginationSortRequest = {
		pagination: { page: 1, limit: 1000 },
		sort: { column: 'name', direction: 'asc' }
	};
	const vulnerabilityManagementEnabled = $derived(featureStore.isEnabled('vulnerabilityManagement', environmentId));
	const networksQuery = createQuery(() => {
		const requestedEnvironmentId = environmentId;
		return {
			...networkListForEnvironmentQuery(requestedEnvironmentId, networkRequest),
			enabled: vulnerabilityManagementEnabled && hasPermission('networks:list', requestedEnvironmentId)
		};
	});
	const customTrivyNetworkOptions = $derived(
		[...new Set((networksQuery.data?.data ?? []).map((network) => network.name).filter(Boolean))]
			.sort((a, b) => a.localeCompare(b))
			.map((name) => ({ value: name, label: name }))
	);

	const trivyNetworkOptions = $derived.by(() => {
		const options = [...baseTrivyNetworkOptions];

		for (const option of customTrivyNetworkOptions) {
			if (!options.some((existing) => existing.value === option.value)) {
				options.push(option);
			}
		}

		const selectedNetwork = (formInputs.trivyNetwork.value || '').trim();
		if (selectedNetwork && !options.some((option) => option.value === selectedNetwork)) {
			options.push({
				value: selectedNetwork,
				label: selectedNetwork,
				description: m.security_trivy_network_current_value_note()
			});
		}

		return options;
	});

	function handleTrivyResourceLimitsChange(checked: boolean) {
		formInputs.trivyResourceLimitsEnabled.value = checked;
		if (!checked) {
			formInputs.trivyCpuLimit.value = 0;
			formInputs.trivyMemoryLimitMb.value = 0;
		}
	}

	onMount(() => {
		const cache = queryClient.getQueryCache();
		let lastError: unknown;
		function reportNetworkError(error: unknown) {
			if (!error || error === lastError || !hasPermission('networks:list', environmentId)) return;
			lastError = error;
			toast.info(m.security_trivy_network_fetch_failed());
		}
		reportNetworkError(networksQuery.error);
		return cache.subscribe((event) => {
			if (event.type !== 'updated' && event.type !== 'observerResultsUpdated') return;
			if (event.query === cache.find({ queryKey: queryKeys.networks.list(environmentId, networkRequest), exact: true })) {
				reportNetworkError(event.query.state.error);
			}
		});
	});
	function status(key: 'trivyServerEnabled' | 'trivyResourceLimitsEnabled' | 'vulnerabilityUpdateGateEnabled') {
		if (mixed(key)) return m.mixed();
		return formInputs[key]?.value ? m.common_enabled() : m.common_disabled();
	}
</script>

{#snippet codeEditorRow(opts: {
	key: 'trivyConfig' | 'trivyIgnore';
	label: string;
	description: string;
	language: 'yaml' | 'plaintext';
	placeholder: string;
})}
	<SettingsRow label={opts.label} description={opts.description} layout="wide" mixed={mixed(opts.key)}>
		{#snippet children({ describedBy })}
			<div class="overflow-hidden rounded-md border border-border/60">
				{#await import('#lib/components/code-editor/editor.svelte')}
					<p class="p-4 text-sm text-muted-foreground">{m.common_loading()}</p>
				{:then { default: CodeEditor }}
					<CodeEditor
						bind:value={formInputs[opts.key].value}
						aria-label={opts.label}
						aria-describedby={describedBy}
						language={opts.language}
						validationMode="none"
						autoHeight={true}
						statusBar={false}
						fontSize="13px"
						placeholder={opts.placeholder}
					/>
				{:catch}
					<p class="p-4 text-sm text-destructive">{m.code_editor_load_failed()}</p>
				{/await}
			</div>
		{/snippet}
	</SettingsRow>
{/snippet}

{#if vulnerabilityManagementEnabled}
	{#snippet scanningPanel()}
		<SettingsSection title={m.security_vulnerability_scanning_heading()}>
			<SettingsRow
				for="trivyDbRegistry"
				label={m.trivy_db_registry_label()}
				info={m.trivy_db_registry_description()}
				mixed={mixed('trivyDbRegistry')}
			>
				{#snippet children({ describedBy })}
					<SelectWithLabel
						id="trivyDbRegistry"
						name="trivyDbRegistry"
						hideLabel
						bind:value={formInputs.trivyDbRegistry.value}
						label={m.trivy_db_registry_label()}
						options={arcaneImageRegistryOptions()}
						onValueChange={(v) => (formInputs.trivyDbRegistry.value = v as 'ghcr.io' | 'docker.io')}
						placeholder={mixed('trivyDbRegistry') ? m.mixed() : undefined}
						aria-describedby={describedBy}
					/>
				{/snippet}
				{#snippet helpText()}
					<ul class="space-y-0.5 font-mono">
						{#each arcaneTrivyDbImages(formInputs.trivyDbRegistry.value) as image (image)}
							<li>{image}</li>
						{/each}
					</ul>
				{/snippet}
			</SettingsRow>

			<SettingsRow
				for="trivyIgnoreUnfixedSwitch"
				label={m.security_trivy_ignore_unfixed_label()}
				info={m.security_trivy_ignore_unfixed_description()}
				layout="switch"
				mixed={mixed('trivyIgnoreUnfixed')}
			>
				{#snippet children({ describedBy })}
					<Switch
						id="trivyIgnoreUnfixedSwitch"
						bind:checked={formInputs.trivyIgnoreUnfixed.value}
						data-mixed={!!mixed('trivyIgnoreUnfixed') || undefined}
						aria-describedby={describedBy}
					/>
				{/snippet}
			</SettingsRow>

			<SettingsRow
				for="vulnerabilityThreatIntelEnabledSwitch"
				label={m.security_threat_intel_enabled_label()}
				info={m.security_threat_intel_enabled_description()}
				layout="switch"
				mixed={mixed('vulnerabilityThreatIntelEnabled')}
			>
				{#snippet children({ describedBy })}
					<Switch
						id="vulnerabilityThreatIntelEnabledSwitch"
						bind:checked={formInputs.vulnerabilityThreatIntelEnabled.value}
						data-mixed={!!mixed('vulnerabilityThreatIntelEnabled') || undefined}
						aria-describedby={describedBy}
					/>
				{/snippet}
			</SettingsRow>

			{@render codeEditorRow({
				key: 'trivyConfig',
				label: m.security_trivy_config_label(),
				description: m.security_trivy_config_description(),
				language: 'yaml',
				placeholder: m.security_trivy_config_placeholder()
			})}

			{@render codeEditorRow({
				key: 'trivyIgnore',
				label: m.security_trivy_ignore_label(),
				description: m.security_trivy_ignore_description(),
				language: 'plaintext',
				placeholder: m.security_trivy_ignore_placeholder()
			})}

			<SettingsRow
				for="trivyNetwork"
				label={m.security_trivy_network_label()}
				info={m.security_trivy_network_description()}
				helpText={m.security_trivy_network_help()}
				error={formInputs.trivyNetwork.error}
				mixed={mixed('trivyNetwork')}
			>
				{#snippet children({ describedBy, errorId })}
					<SearchableSelect
						triggerId="trivyNetwork"
						items={trivyNetworkOptions.map((option) => ({
							value: option.value,
							label: option.label,
							hint: option.description
						}))}
						bind:value={formInputs.trivyNetwork.value}
						onSelect={(value) => (formInputs.trivyNetwork.value = value)}
						placeholder={!!mixed('trivyNetwork')}
						displayText={mixed('trivyNetwork') ? m.mixed() : undefined}
						class="w-full justify-between"
						aria-describedby={describedBy}
						aria-errormessage={errorId}
					/>
				{/snippet}
			</SettingsRow>

			<SettingsRow
				label={m.security_trivy_security_opts_label()}
				description={m.security_trivy_security_opts_description()}
				helpText={m.security_trivy_security_opts_help()}
				error={formInputs.trivySecurityOpts.error}
				layout="wide"
				mixed={mixed('trivySecurityOpts')}
			>
				{#snippet children({ describedBy, errorId })}
					<Textarea
						bind:value={formInputs.trivySecurityOpts.value}
						aria-label={m.security_trivy_security_opts_label()}
						mono
						class="min-h-28"
						placeholder={mixed('trivySecurityOpts') ? m.mixed() : m.security_trivy_security_opts_placeholder()}
						rows={4}
						aria-invalid={!!formInputs.trivySecurityOpts.error}
						aria-describedby={describedBy}
						aria-errormessage={errorId}
					/>
				{/snippet}
			</SettingsRow>

			<SettingsRow
				for="trivyPrivilegedSwitch"
				label={m.security_trivy_privileged_label()}
				description={m.security_trivy_privileged_description()}
				warningText={formInputs.trivyPrivileged.value ? m.security_trivy_privileged_note() : undefined}
				layout="switch"
				mixed={mixed('trivyPrivileged')}
			>
				{#snippet children({ describedBy })}
					<Switch
						id="trivyPrivilegedSwitch"
						bind:checked={formInputs.trivyPrivileged.value}
						data-mixed={!!mixed('trivyPrivileged') || undefined}
						aria-describedby={describedBy}
					/>
				{/snippet}
			</SettingsRow>
		</SettingsSection>
	{/snippet}
	{#snippet serverPanel()}
		<SettingsSection title={m.security_trivy_server_section()}>
			<SettingsRow
				for="trivyServerEnabledSwitch"
				label={m.security_trivy_server_enabled_label()}
				description={m.security_trivy_server_enabled_description()}
				layout="switch"
				mixed={mixed('trivyServerEnabled')}
			>
				{#snippet children({ describedBy })}
					<Switch
						id="trivyServerEnabledSwitch"
						bind:checked={formInputs.trivyServerEnabled.value}
						data-mixed={!!mixed('trivyServerEnabled') || undefined}
						aria-describedby={describedBy}
					/>
				{/snippet}
			</SettingsRow>
			{#if formInputs.trivyServerEnabled.value}
				<SettingsRow
					for="trivyServerUrl"
					label={m.security_trivy_server_url_label()}
					info={m.security_trivy_server_url_description()}
					error={formInputs.trivyServerUrl.error}
					mixed={mixed('trivyServerUrl')}
				>
					{#snippet children({ describedBy, errorId })}
						<Input
							id="trivyServerUrl"
							type="url"
							autocomplete="off"
							bind:value={formInputs.trivyServerUrl.value}
							placeholder={mixed('trivyServerUrl') ? m.mixed() : m.security_trivy_server_url_placeholder()}
							aria-invalid={!!formInputs.trivyServerUrl.error}
							aria-describedby={describedBy}
							aria-errormessage={errorId}
						/>
					{/snippet}
				</SettingsRow>
				<SettingsRow
					for="trivyServerToken"
					label={m.security_trivy_server_token_label()}
					info={m.security_trivy_server_token_description()}
					error={formInputs.trivyServerToken.error}
					helpText={m.security_trivy_server_note()}
					mixed={mixed('trivyServerToken')}
				>
					{#snippet children({ describedBy, errorId })}
						<Input
							id="trivyServerToken"
							type="password"
							autocomplete="new-password"
							bind:value={formInputs.trivyServerToken.value}
							aria-invalid={!!formInputs.trivyServerToken.error}
							placeholder={mixed('trivyServerToken') ? m.mixed() : undefined}
							aria-describedby={describedBy}
							aria-errormessage={errorId}
						/>
					{/snippet}
				</SettingsRow>
			{/if}
		</SettingsSection>
	{/snippet}
	{#snippet limitsPanel()}
		<SettingsSection title={m.security_trivy_resource_section()}>
			<SettingsRow
				for="trivyResourceLimitsEnabledSwitch"
				label={m.security_trivy_resource_limits_label()}
				info={m.security_trivy_resource_limits_description()}
				layout="switch"
				mixed={mixed('trivyResourceLimitsEnabled')}
			>
				{#snippet children({ describedBy })}
					<Switch
						id="trivyResourceLimitsEnabledSwitch"
						bind:checked={formInputs.trivyResourceLimitsEnabled.value}
						onCheckedChange={handleTrivyResourceLimitsChange}
						data-mixed={!!mixed('trivyResourceLimitsEnabled') || undefined}
						aria-describedby={describedBy}
					/>
				{/snippet}
			</SettingsRow>
			{#if formInputs.trivyResourceLimitsEnabled.value}
				<SettingsRow
					for="trivyCpuLimit"
					label={m.security_trivy_cpu_limit_label()}
					info={m.security_trivy_cpu_limit_help()}
					error={formInputs.trivyCpuLimit.error}
					mixed={mixed('trivyCpuLimit')}
				>
					{#snippet children({ describedBy, errorId })}
						<Input
							id="trivyCpuLimit"
							type="number"
							min={0}
							step="any"
							bind:value={formInputs.trivyCpuLimit.value}
							aria-invalid={!!formInputs.trivyCpuLimit.error}
							placeholder={mixed('trivyCpuLimit') ? m.mixed() : undefined}
							aria-describedby={describedBy}
							aria-errormessage={errorId}
						/>
					{/snippet}
				</SettingsRow>
				<SettingsRow
					for="trivyMemoryLimitMb"
					label={m.security_trivy_memory_limit_label()}
					error={formInputs.trivyMemoryLimitMb.error}
					mixed={mixed('trivyMemoryLimitMb')}
				>
					{#snippet children({ describedBy, errorId })}
						<Input
							id="trivyMemoryLimitMb"
							type="number"
							bind:value={formInputs.trivyMemoryLimitMb.value}
							aria-invalid={!!formInputs.trivyMemoryLimitMb.error}
							placeholder={mixed('trivyMemoryLimitMb') ? m.mixed() : undefined}
							aria-describedby={describedBy}
							aria-errormessage={errorId}
						/>
					{/snippet}
				</SettingsRow>
				<SettingsRow
					for="trivyConcurrentScanContainers"
					label={m.security_trivy_concurrent_scan_containers_label()}
					info={m.security_trivy_concurrent_scan_containers_help()}
					error={formInputs.trivyConcurrentScanContainers.error}
					mixed={mixed('trivyConcurrentScanContainers')}
				>
					{#snippet children({ describedBy, errorId })}
						<Input
							id="trivyConcurrentScanContainers"
							type="number"
							bind:value={formInputs.trivyConcurrentScanContainers.value}
							aria-invalid={!!formInputs.trivyConcurrentScanContainers.error}
							placeholder={mixed('trivyConcurrentScanContainers') ? m.mixed() : undefined}
							aria-describedby={describedBy}
							aria-errormessage={errorId}
						/>
					{/snippet}
				</SettingsRow>
			{/if}
		</SettingsSection>
	{/snippet}
	<SettingsPanels
		panels={[
			{ title: m.security_vulnerability_scanning_heading(), content: scanningPanel },
			{
				title: m.security_trivy_server_section(),
				content: serverPanel,
				summary: status('trivyServerEnabled')
			},
			{
				title: m.security_trivy_resource_section(),
				content: limitsPanel,
				summary: status('trivyResourceLimitsEnabled')
			},
			...(updateGate
				? [{ title: m.scan_images_before_updating(), content: updateGate, summary: status('vulnerabilityUpdateGateEnabled') }]
				: [])
		]}
	/>
{:else}
	<FeatureDisabled {environmentId} />
{/if}
