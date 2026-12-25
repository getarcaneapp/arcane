<script lang="ts">
	import { resolve } from '$app/paths';
	import { createQuery } from '@tanstack/svelte-query';
	import { onDestroy, tick } from 'svelte';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import FormInput from '#lib/components/form/form-input.svelte';
	import KeyValueEditor from '#lib/components/form/key-value-editor.svelte';
	import NetworkAttachmentEditor from '#lib/components/form/network-attachment-editor.svelte';
	import PortMappingEditor from '#lib/components/form/port-mapping-editor.svelte';
	import SearchableSelect from '#lib/components/form/searchable-select.svelte';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import VolumeMountEditor from '#lib/components/form/volume-mount-editor.svelte';
	import { TabBar, type TabItem } from '#lib/components/tab-bar/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import {
		CloseIcon,
		ContainersIcon,
		NetworksIcon,
		SettingsIcon,
		VariableIcon,
		VolumesIcon
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { networkListForEnvironmentQuery } from '#lib/query/networks.js';
	import { volumeListForEnvironmentQuery } from '#lib/query/volumes.js';
	import { imageService } from '#lib/services/image-service.js';
	import type { ImageSearchResult } from '#lib/types/image.js';
	import { preventDefault, createForm } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import {
		LINUX_CAPABILITIES,
		containerFormSchema,
		type ContainerFormRows,
		type ContainerRowErrors
	} from './container-form-state';

	let {
		mode,
		form,
		rows = $bindable(),
		rowErrors,
		submitting = false,
		cancelHref = resolve('/(app)/containers'),
		environmentId,
		hostnamePlaceholder = m.container_hostname_placeholder(),
		onSubmit
	}: {
		mode: 'create' | 'edit';
		environmentId: string;
		form: ReturnType<typeof createForm<typeof containerFormSchema>>;
		rows: ContainerFormRows;
		rowErrors: ContainerRowErrors;
		submitting?: boolean;
		cancelHref?: string;
		hostnamePlaceholder?: string;
		onSubmit: () => void;
	} = $props();

	const inputs = $derived(form.inputs);

	let selectedTab = $state('general');

	const tabItems: TabItem[] = [
		{ value: 'general', label: m.common_general(), icon: ContainersIcon },
		{ value: 'environment', label: m.environment(), icon: VariableIcon },
		{ value: 'ports', label: m.common_ports(), icon: NetworksIcon },
		{ value: 'volumes', label: m.resource_volumes_cap(), icon: VolumesIcon },
		{ value: 'networks', label: m.resource_networks_cap(), icon: NetworksIcon },
		{ value: 'advanced', label: m.common_advanced(), icon: SettingsIcon }
	];

	const restartPolicies = [
		{ value: 'no', label: m.common_no() },
		{ value: 'always', label: m.common_always() },
		{ value: 'unless-stopped', label: m.restart_policy_unless_stopped() },
		{ value: 'on-failure', label: m.restart_policy_on_failure() }
	];

	const healthModes = [
		{ value: 'inherit', label: m.health_inherit_from_image() },
		{ value: 'custom', label: m.common_custom() },
		{ value: 'disable', label: m.common_disabled() }
	];

	const listOptions = { pagination: { page: 1, limit: 500 } };
	const volumesQuery = createQuery(() => volumeListForEnvironmentQuery(environmentId, listOptions));
	const networksQuery = createQuery(() => networkListForEnvironmentQuery(environmentId, listOptions));

	const volumeNames = $derived((volumesQuery.data?.data ?? []).map((volume) => volume.name));
	const networkNames = $derived(
		(networksQuery.data?.data ?? []).map((network) => network.name).filter((name) => name !== 'host' && name !== 'none')
	);

	let imageSuggestions = $state.raw<ImageSearchResult[]>([]);
	let imageSearchTimer: ReturnType<typeof setTimeout> | undefined;
	onDestroy(() => clearTimeout(imageSearchTimer));
	function onImageInput() {
		clearTimeout(imageSearchTimer);
		const term = inputs.image.value.trim();
		if (term.length < 2 || term.includes(':')) {
			imageSuggestions = [];
			return;
		}
		imageSearchTimer = setTimeout(async () => {
			const found = await tryCatch(imageService.searchImages(term, environmentId));
			if (found.error !== null) {
				imageSuggestions = [];
				return;
			}
			imageSuggestions = found.data.slice(0, 6);
		}, 350);
	}

	function applyImageSuggestion(name: string) {
		form.setValue('image', name);
		imageSuggestions = [];
	}

	async function handleSubmit(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
		// A number input reports text such as "1e" as empty, so the schema can't reject it. The browser can.
		const numberInputs = event.currentTarget.querySelectorAll<HTMLInputElement>('input[type="number"]');
		const unreadable = [...numberInputs].find((input) => input.validity.badInput);
		if (unreadable) {
			selectedTab = 'advanced';
			await tick();
			unreadable.reportValidity();
			return;
		}

		onSubmit();
		if (inputs.name.error || inputs.image.error) {
			selectedTab = 'general';
		} else if (rowErrors.env || rowErrors.labels) {
			selectedTab = 'environment';
		} else if (rowErrors.ports) {
			selectedTab = 'ports';
		} else if (rowErrors.volumes) {
			selectedTab = 'volumes';
		} else if (rowErrors.networks || inputs.hostname.error) {
			selectedTab = 'networks';
		} else if (Object.values(inputs).some((input) => input.error)) {
			// Every other field that can fail validation is on this tab.
			selectedTab = 'advanced';
		}
	}

	const availableCapAdd = $derived(
		LINUX_CAPABILITIES.map((cap) => ({ value: cap, label: cap })).filter((item) => !rows.capAdd.includes(item.value))
	);
	const availableCapDrop = $derived(
		[{ value: 'ALL', label: 'ALL' }, ...LINUX_CAPABILITIES.map((cap) => ({ value: cap, label: cap }))].filter(
			(item) => !rows.capDrop.includes(item.value)
		)
	);
</script>

{#snippet capabilitySelector(label: string, field: 'capAdd' | 'capDrop', available: { label: string; value: string }[])}
	<div class="space-y-2">
		<Label>{label}</Label>
		<div class="flex flex-wrap gap-1.5">
			{#each rows[field] as cap (cap)}
				<Badge variant="secondary">
					{cap}
					<button
						type="button"
						onclick={() => (rows[field] = rows[field].filter((c) => c !== cap))}
						disabled={submitting}
					>
						<CloseIcon class="size-3" />
					</button>
				</Badge>
			{/each}
		</div>
		<SearchableSelect
			items={available}
			showCheckboxes={false}
			disabled={submitting}
			onSelect={(cap) => {
				if (cap) rows[field] = [...rows[field], cap];
			}}
		/>
	</div>
{/snippet}

{#snippet rowsError(errors: string[] | undefined)}
	{#if errors?.[0]}
		<p class="text-xs font-medium text-destructive">{errors[0]}</p>
	{/if}
{/snippet}

{#snippet groupTitle(title: string, description?: string)}
	<div>
		<h3 class="text-base font-semibold">{title}</h3>
		{#if description}
			<p class="mt-1 text-xs text-muted-foreground">{description}</p>
		{/if}
	</div>
{/snippet}

<form class="flex min-h-0 flex-col" onsubmit={preventDefault(handleSubmit)} novalidate>
	<Tabs.Root value={selectedTab} class="flex min-h-0 flex-1 flex-col">
		<TabBar items={tabItems} onValueChange={(value) => (selectedTab = value)} />

		<div class="flex-1 py-6">
			<Tabs.Content value="general" class="mt-0">
				<div class="space-y-6">
					<div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
						<div class="space-y-2">
							<Label for="container-name">{m.container_name_label()} <span class="text-destructive">*</span></Label>
							<Input
								id="container-name"
								type="text"
								placeholder={m.container_name_placeholder()}
								disabled={submitting}
								bind:value={inputs.name.value}
								aria-invalid={!!inputs.name.error}
							/>
							{#if inputs.name.error}
								<p class="text-xs text-destructive">{inputs.name.error}</p>
							{/if}
						</div>
						<div class="relative space-y-2">
							<Label for="container-image">{m.common_image()} <span class="text-destructive">*</span></Label>
							<Input
								id="container-image"
								type="text"
								placeholder={m.nginx_latest_placeholder()}
								disabled={submitting}
								bind:value={inputs.image.value}
								oninput={onImageInput}
								aria-invalid={!!inputs.image.error}
								autocomplete="off"
							/>
							{#if imageSuggestions.length > 0}
								<div class="absolute z-10 w-full rounded-md border bg-popover shadow-md">
									{#each imageSuggestions as suggestion (suggestion.name)}
										<button
											type="button"
											class="block w-full px-3 py-2 text-left text-sm hover:bg-accent"
											onclick={() => applyImageSuggestion(suggestion.name)}
										>
											<span class="font-mono">{suggestion.name}</span>
											{#if suggestion.official}
												<Badge variant="secondary" size="xs" class="ml-2">official</Badge>
											{/if}
										</button>
									{/each}
								</div>
							{/if}
							{#if inputs.image.error}
								<p class="text-xs text-destructive">{inputs.image.error}</p>
							{/if}
							{#if mode === 'edit'}
								<p class="text-xs text-muted-foreground">{m.image_pull_if_missing_note()}</p>
							{/if}
						</div>
						<FormInput
							label={m.common_command()}
							type="text"
							placeholder={m.container_command_placeholder()}
							disabled={submitting}
							bind:input={inputs.command}
						/>
						<FormInput
							label={m.common_entrypoint()}
							type="text"
							placeholder="/docker-entrypoint.sh"
							disabled={submitting}
							bind:input={inputs.entrypoint}
						/>
						<FormInput
							label={m.common_working_directory()}
							type="text"
							placeholder={m.app_placeholder()}
							disabled={submitting}
							bind:input={inputs.workingDir}
						/>
						<FormInput
							label={m.common_user()}
							type="text"
							placeholder={m.container_user_placeholder()}
							disabled={submitting}
							bind:input={inputs.user}
						/>
						{#if mode === 'create'}
							<div class="flex items-center gap-2">
								<Checkbox id="open-stdin" bind:checked={inputs.openStdin.value} disabled={submitting} />
								<Label for="open-stdin" weight="normal">{m.keep_stdin_open()}</Label>
							</div>
							<div class="flex items-center gap-2">
								<Checkbox id="tty" bind:checked={inputs.tty.value} disabled={submitting} />
								<Label for="tty" weight="normal">{m.allocate_a_pseudo_tty()}</Label>
							</div>
						{/if}
					</div>
				</div>
			</Tabs.Content>

			<Tabs.Content value="environment" class="mt-0">
				<div class="space-y-8">
					<div class="space-y-4">
						{@render groupTitle(m.common_environment_variables())}
						<KeyValueEditor bind:rows={rows.env} disabled={submitting} />
						{@render rowsError(rowErrors.env)}
					</div>
					<div class="space-y-4">
						{@render groupTitle(m.common_labels())}
						<KeyValueEditor
							bind:rows={rows.labels}
							disabled={submitting}
							keyPlaceholder="com.example.key"
							valuePlaceholder="value"
						/>
						{@render rowsError(rowErrors.labels)}
					</div>
				</div>
			</Tabs.Content>

			<Tabs.Content value="ports" class="mt-0">
				<div class="space-y-4">
					{@render groupTitle(m.common_port_mappings())}
					<PortMappingEditor bind:rows={rows.ports} disabled={submitting} />
					{@render rowsError(rowErrors.ports)}
				</div>
			</Tabs.Content>

			<Tabs.Content value="volumes" class="mt-0">
				<div class="space-y-4">
					{@render groupTitle(m.resource_volumes_cap(), mode === 'edit' ? m.mount_options_note() : undefined)}
					<VolumeMountEditor bind:rows={rows.volumes} volumes={volumeNames} disabled={submitting} />
					{@render rowsError(rowErrors.volumes)}
				</div>
			</Tabs.Content>

			<Tabs.Content value="networks" class="mt-0">
				<div class="space-y-4">
					{@render groupTitle(m.resource_networks_cap(), m.aliases_note())}
					<NetworkAttachmentEditor bind:rows={rows.networks} networks={networkNames} disabled={submitting} />
					{@render rowsError(rowErrors.networks)}
					<FormInput
						label={m.hostname()}
						type="text"
						placeholder={hostnamePlaceholder}
						disabled={submitting}
						bind:input={inputs.hostname}
					/>
				</div>
			</Tabs.Content>

			<Tabs.Content value="advanced" class="mt-0">
				<div class="space-y-8">
					<div class="space-y-4">
						{@render groupTitle(m.common_resources())}
						<div class="grid grid-cols-1 gap-6 sm:grid-cols-2 lg:grid-cols-4">
							<FormInput
								label={m.memory_limit_mb()}
								type="number"
								placeholder="0"
								disabled={submitting}
								bind:input={inputs.memoryMb}
							/>
							<FormInput
								label={m.memory_swap_mb()}
								type="number"
								placeholder="0"
								disabled={submitting}
								bind:input={inputs.memorySwapMb}
							/>
							<FormInput
								label={m.common_cpus()}
								type="number"
								placeholder="0"
								disabled={submitting}
								bind:input={inputs.cpus}
							/>
							<FormInput
								label={m.cpu_shares()}
								type="number"
								placeholder="0"
								disabled={submitting}
								bind:input={inputs.cpuShares}
							/>
						</div>
						<div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
							<SelectWithLabel
								id="restart-policy"
								bind:value={inputs.restartPolicy.value}
								label={m.restart_policy_label()}
								options={restartPolicies}
								placeholder={m.container_select_restart_policy()}
								error={inputs.restartPolicy.error}
								disabled={submitting}
							/>
							{#if inputs.restartPolicy.value === 'on-failure'}
								<FormInput
									label={m.max_retry_label()}
									type="number"
									placeholder={m.max_retry_placeholder()}
									disabled={submitting}
									bind:input={inputs.restartMaxRetries}
								/>
							{/if}
						</div>
						<div class="flex items-center space-x-2">
							<Checkbox id="auto-remove" bind:checked={inputs.autoRemove.value} disabled={submitting} />
							<Label for="auto-remove" weight="normal">{m.auto_remove_label()}</Label>
						</div>
					</div>

					<div class="space-y-4 border-t border-border/50 pt-6">
						{@render groupTitle(m.common_security())}
						<div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
							<div class="flex items-center space-x-2">
								<Checkbox id="privileged" bind:checked={inputs.privileged.value} disabled={submitting} />
								<Label for="privileged" weight="normal">{m.privileged_label()}</Label>
							</div>
							<div class="flex items-center space-x-2">
								<Checkbox id="readonly-rootfs" bind:checked={inputs.readonlyRootfs.value} disabled={submitting} />
								<Label for="readonly-rootfs" weight="normal">{m.readonly_rootfs_label()}</Label>
							</div>
						</div>
						<div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
							{@render capabilitySelector(m.cap_add(), 'capAdd', availableCapAdd)}
							{@render capabilitySelector(m.cap_drop(), 'capDrop', availableCapDrop)}
						</div>
					</div>

					<div class="space-y-4 border-t border-border/50 pt-6">
						{@render groupTitle(m.health_configuration())}
						<div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
							<SelectWithLabel
								id="health-mode"
								bind:value={inputs.healthMode.value}
								label={m.common_mode()}
								options={healthModes}
								error={inputs.healthMode.error}
								disabled={submitting}
							/>
							{#if inputs.healthMode.value === 'custom'}
								<FormInput
									label={m.health_test_command()}
									type="text"
									placeholder="curl -f http://localhost/ || exit 1"
									disabled={submitting}
									bind:input={inputs.healthTest}
								/>
							{/if}
						</div>
						{#if inputs.healthMode.value === 'custom'}
							<div class="grid grid-cols-2 gap-6 lg:grid-cols-4">
								<FormInput
									label={`${m.health_interval()} (s)`}
									type="number"
									placeholder="30"
									disabled={submitting}
									bind:input={inputs.healthInterval}
								/>
								<FormInput
									label={`${m.health_timeout()} (s)`}
									type="number"
									placeholder="30"
									disabled={submitting}
									bind:input={inputs.healthTimeout}
								/>
								<FormInput
									label={`${m.health_start_period()} (s)`}
									type="number"
									placeholder="0"
									disabled={submitting}
									bind:input={inputs.healthStartPeriod}
								/>
								<FormInput
									label={m.health_retries()}
									type="number"
									placeholder="3"
									disabled={submitting}
									bind:input={inputs.healthRetries}
								/>
							</div>
						{/if}
					</div>
				</div>
			</Tabs.Content>
		</div>
	</Tabs.Root>

	<div class="flex flex-col-reverse gap-2 border-t pt-4 pb-6 sm:flex-row sm:justify-end">
		<ArcaneButton action="cancel" tone="outline" href={cancelHref} disabled={submitting} class="w-full sm:w-auto" />
		<ArcaneButton
			action={mode === 'create' ? 'create' : 'save'}
			type="submit"
			disabled={submitting}
			loading={submitting}
			class="w-full sm:w-auto"
			customLabel={mode === 'create' ? m.common_create_button({ resource: m.container() }) : m.common_save()}
		/>
	</div>
</form>
