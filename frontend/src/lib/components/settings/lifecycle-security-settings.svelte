<script lang="ts">
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { AlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { SettingKey } from '#lib/types/settings.js';
	import type { MixedSettingValue } from '#lib/types/ui/settings.js';

	type LifecycleSecurityFormValues = {
		lifecycleEnabled: boolean;
		lifecycleDefaultRunnerImage: string;
		lifecycleMaxTimeoutSec: number;
	};

	type FormField<T> = {
		value: T;
		error: string | null;
	};

	type LifecycleSecurityFormInputs = Record<string, FormField<unknown>> & {
		[K in keyof LifecycleSecurityFormValues]: FormField<LifecycleSecurityFormValues[K]>;
	};

	let {
		formInputs = $bindable(),
		mixed
	}: { formInputs: LifecycleSecurityFormInputs; mixed: (key: SettingKey) => MixedSettingValue[] | undefined } =
		$props();
</script>

<SettingsSection title={m.security_lifecycle_hooks_heading()}>
	{#snippet actions()}
		<Alert.Root variant="warning" size="sm" class="max-w-xl">
			<AlertIcon class="size-4" />
			<Alert.Description>{m.security_lifecycle_hooks_note()}</Alert.Description>
		</Alert.Root>
	{/snippet}

	<SettingsRow
		for="lifecycleEnabledSwitch"
		label={m.security_lifecycle_enabled_label()}
		description={m.security_lifecycle_enabled_description()}
		layout="switch"
		mixed={mixed('lifecycleEnabled')}
	>
		{#snippet children({ describedBy })}
			<Switch
				id="lifecycleEnabledSwitch"
				bind:checked={formInputs.lifecycleEnabled.value}
				data-mixed={!!mixed('lifecycleEnabled') || undefined}
				aria-describedby={describedBy}
			/>
		{/snippet}
	</SettingsRow>

	<SettingsRow
		for="lifecycleDefaultRunnerImage"
		label={m.security_lifecycle_runner_image_label()}
		description={m.security_lifecycle_runner_image_description()}
		helpText={m.security_lifecycle_runner_image_help()}
		error={formInputs.lifecycleDefaultRunnerImage.error}
		mixed={mixed('lifecycleDefaultRunnerImage')}
	>
		{#snippet children({ describedBy, errorId })}
			<Input
				id="lifecycleDefaultRunnerImage"
				bind:value={formInputs.lifecycleDefaultRunnerImage.value}
				placeholder={mixed('lifecycleDefaultRunnerImage') ? m.mixed() : 'alpine:latest'}
				aria-invalid={!!formInputs.lifecycleDefaultRunnerImage.error}
				aria-describedby={describedBy}
				aria-errormessage={errorId}
			/>
		{/snippet}
	</SettingsRow>

	<SettingsRow
		for="lifecycleMaxTimeoutSec"
		label={m.security_lifecycle_max_timeout_label()}
		description={m.security_lifecycle_max_timeout_description()}
		helpText={m.security_lifecycle_max_timeout_help()}
		error={formInputs.lifecycleMaxTimeoutSec.error}
		mixed={mixed('lifecycleMaxTimeoutSec')}
	>
		{#snippet children({ describedBy, errorId })}
			<Input
				id="lifecycleMaxTimeoutSec"
				type="number"
				bind:value={formInputs.lifecycleMaxTimeoutSec.value}
				aria-invalid={!!formInputs.lifecycleMaxTimeoutSec.error}
				placeholder={mixed('lifecycleMaxTimeoutSec') ? m.mixed() : undefined}
				aria-describedby={describedBy}
				aria-errormessage={errorId}
			/>
		{/snippet}
	</SettingsRow>
</SettingsSection>
