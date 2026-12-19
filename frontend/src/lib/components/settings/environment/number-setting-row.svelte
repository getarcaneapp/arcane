<script lang="ts">
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { SettingState } from '#lib/types/settings.js';
	import type { FormInput } from '#lib/types/ui/form.js';
	import type { MixedSettingValue } from '#lib/types/ui/settings.js';

	interface Props {
		id: string;
		label: string;
		info: string;
		min: number;
		max: number;
		input: FormInput<number>;
		lock?: SettingState;
		mixed?: MixedSettingValue[];
	}

	let { id, label, info, min, max, input = $bindable(), lock, mixed }: Props = $props();
</script>

<SettingsRow for={id} {label} layout="switch" {info} error={input.error} {lock} {mixed}>
	{#snippet children({ describedBy, errorId })}
		<Input
			{id}
			class="w-28"
			type="number"
			{min}
			{max}
			bind:value={input.value}
			aria-invalid={!!input.error}
			placeholder={mixed ? m.mixed() : undefined}
			aria-describedby={describedBy}
			aria-errormessage={errorId}
		/>
	{/snippet}
</SettingsRow>
