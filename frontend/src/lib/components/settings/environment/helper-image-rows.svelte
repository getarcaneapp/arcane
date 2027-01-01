<script lang="ts">
	import { Switch } from '@getarcaneapp/ui/switch';
	import { createQuery } from '@tanstack/svelte-query';

	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { helperImageVersionsQuery } from '#lib/query/container-registries.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { arcaneHelperImage, arcaneImageRegistryOptions, type HelperImage } from '#lib/utils/registry.js';

	import type { DockerTabProps } from './tab-props';

	interface Props extends DockerTabProps {
		image: HelperImage;
		registryLabel: string;
		registryDescription: string;
		versionLabel: string;
		alwaysPullLabel: string;
	}

	let {
		formInputs = $bindable(),
		environmentId,
		mixed,
		image,
		registryLabel,
		registryDescription,
		versionLabel,
		alwaysPullLabel
	}: Props = $props();

	const registryKey = $derived(`${image}ImageRegistry` as const);
	const versionKey = $derived(`${image}ImageVersion` as const);
	const alwaysPullKey = $derived(`${image}ImageAlwaysPull` as const);

	const registryOptions = arcaneImageRegistryOptions();
	const versions = createQuery(() => ({
		...helperImageVersionsQuery(environmentId, image, formInputs[registryKey]?.value),
		enabled: !!environmentId && !!formInputs[versionKey] && !mixed(registryKey)
	}));
	const versionOptions = $derived.by(() => {
		const available = versions.data?.versions ?? [];
		const selected = formInputs[versionKey].value;
		const options = available.map((version) => ({ value: version, label: version }));
		if (selected && selected !== 'latest' && !available.includes(selected))
			options.push({ value: selected, label: selected });
		return [{ value: 'latest', label: m.images_tag_latest(), badge: versions.data?.latest }, ...options];
	});
</script>

{#if formInputs[registryKey]}
	<SettingsRow for={registryKey} label={registryLabel} info={registryDescription} mixed={mixed(registryKey)}>
		{#snippet children({ describedBy })}
			<SelectWithLabel
				id={registryKey}
				name={registryKey}
				hideLabel
				bind:value={formInputs[registryKey].value}
				label={registryLabel}
				options={registryOptions}
				onValueChange={(v) => (formInputs[registryKey].value = v as 'ghcr.io' | 'docker.io')}
				placeholder={mixed(registryKey) ? m.mixed() : undefined}
				aria-describedby={describedBy}
			/>
		{/snippet}
	</SettingsRow>
{/if}

{#if formInputs[versionKey] && formInputs[alwaysPullKey]}
	<SettingsRow
		for={versionKey}
		label={versionLabel}
		info={m.tools_image_version_description()}
		mixed={mixed(versionKey)}
	>
		{#snippet children({ describedBy })}
			<SelectWithLabel
				id={versionKey}
				name={versionKey}
				hideLabel
				bind:value={formInputs[versionKey].value}
				label={versionLabel}
				options={versionOptions}
				placeholder={mixed(versionKey) ? m.mixed() : undefined}
				aria-describedby={describedBy}
			/>
		{/snippet}
		{#snippet helpText()}
			{#if !mixed(registryKey) && !mixed(versionKey)}
				<span class="font-mono">
					{arcaneHelperImage(image, formInputs[registryKey].value, formInputs[versionKey].value)}
				</span>
			{/if}
			{#if versions.isError}
				<span role="alert" class="block text-destructive">{extractApiErrorMessage(versions.error)}</span>
			{:else if versions.isLoading}
				<span class="block">{m.image_update_querying_registry()}</span>
			{/if}
		{/snippet}
	</SettingsRow>

	<SettingsRow
		for={alwaysPullKey}
		label={alwaysPullLabel}
		description={m.always_pull_tools_image_description()}
		layout="switch"
		mixed={mixed(alwaysPullKey)}
	>
		{#snippet children({ describedBy })}
			<Switch
				id={alwaysPullKey}
				bind:checked={formInputs[alwaysPullKey].value}
				aria-describedby={describedBy}
				data-mixed={!!mixed(alwaysPullKey) || undefined}
			/>
		{/snippet}
	</SettingsRow>
{/if}
