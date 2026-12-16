<script lang="ts">
	import { resolve } from '$app/paths';

	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { SettingKey } from '#lib/types/settings.js';
	import type { MixedSettingValue } from '#lib/types/ui/settings.js';

	type ImagePatchFormValues = {
		imagePatchSuffix: string;
		imagePatchTimeoutSec: number;
		imagePatchAllPlatforms: boolean;
	};

	type FormField<T> = {
		value: T;
		error: string | null;
	};

	type ImagePatchFormInputs = Record<string, FormField<unknown>> & {
		[K in keyof ImagePatchFormValues]: FormField<ImagePatchFormValues[K]>;
	};

	let {
		scheduleEnvironmentId,
		formInputs = $bindable(),
		mixed
	}: {
		scheduleEnvironmentId?: string;
		formInputs: ImagePatchFormInputs;
		mixed: (key: SettingKey) => MixedSettingValue[] | undefined;
	} = $props();
</script>

<SettingsSection title={m.security_image_patching_heading()}>
	{#snippet actions()}
		{#if scheduleEnvironmentId}
			<a
				class="text-sm text-primary-text hover:underline"
				href={resolve(`/(app)/settings/automations?env=${encodeURIComponent(scheduleEnvironmentId)}#image-patching`)}
			>
				{m.security_image_auto_patch_enabled_label()}
			</a>
		{/if}
	{/snippet}
	<SettingsRow
		for="imagePatchAllPlatformsSwitch"
		label={m.security_image_patch_all_platforms_label()}
		description={m.security_image_patch_all_platforms_description()}
		layout="switch"
		mixed={mixed('imagePatchAllPlatforms')}
	>
		{#snippet children({ describedBy })}
			<Switch
				id="imagePatchAllPlatformsSwitch"
				bind:checked={formInputs.imagePatchAllPlatforms.value}
				data-mixed={!!mixed('imagePatchAllPlatforms') || undefined}
				aria-describedby={describedBy}
			/>
		{/snippet}
	</SettingsRow>

	<SettingsRow
		for="imagePatchSuffix"
		label={m.security_image_patch_suffix_label()}
		description={m.security_image_patch_suffix_description()}
		error={formInputs.imagePatchSuffix.error}
		mixed={mixed('imagePatchSuffix')}
	>
		{#snippet children({ describedBy, errorId })}
			<Input
				id="imagePatchSuffix"
				bind:value={formInputs.imagePatchSuffix.value}
				placeholder={mixed('imagePatchSuffix') ? m.mixed() : 'patched'}
				aria-invalid={!!formInputs.imagePatchSuffix.error}
				aria-describedby={describedBy}
				aria-errormessage={errorId}
			/>
		{/snippet}
	</SettingsRow>

	<SettingsRow
		for="imagePatchTimeoutSec"
		label={m.security_image_patch_timeout_label()}
		description={m.security_image_patch_timeout_description()}
		error={formInputs.imagePatchTimeoutSec.error}
		mixed={mixed('imagePatchTimeoutSec')}
	>
		{#snippet children({ describedBy, errorId })}
			<Input
				id="imagePatchTimeoutSec"
				type="number"
				bind:value={formInputs.imagePatchTimeoutSec.value}
				placeholder={mixed('imagePatchTimeoutSec') ? m.mixed() : '600'}
				aria-invalid={!!formInputs.imagePatchTimeoutSec.error}
				aria-describedby={describedBy}
				aria-errormessage={errorId}
			/>
		{/snippet}
	</SettingsRow>
</SettingsSection>
