<script lang="ts">
	import { Label } from '#lib/components/ui/label/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { FormInput } from '#lib/types/ui/form.js';
	import { buildGlobalEnvironmentOptions, createRoleEnvironmentLabelers } from '#lib/utils/options.js';

	interface Option {
		id: string;
		name: string;
		description?: string | null;
	}

	interface Props {
		idPrefix: string;
		scopeLabel: string;
		globalLabel: string;
		roles: Option[];
		environments: Option[];
		role: FormInput<string>;
		environment: FormInput<string>;
		disabled?: boolean;
		class?: string;
	}

	let {
		idPrefix,
		scopeLabel,
		globalLabel,
		roles,
		environments,
		role = $bindable(),
		environment = $bindable(),
		disabled = false,
		class: className = 'grid gap-4'
	}: Props = $props();

	const envOptions = $derived(buildGlobalEnvironmentOptions(environments, globalLabel));
	const selectedLabel = $derived(createRoleEnvironmentLabelers(roles, envOptions, m.common_select_option()));
</script>

<div class={className}>
	<div class="space-y-2">
		<Label for="{idPrefix}-role" class="mb-0">{m.common_role()}</Label>
		<Select.Root type="single" bind:value={role.value} {disabled}>
			<Select.Trigger id="{idPrefix}-role" class="w-full" aria-invalid={!!role.error}>
				<span>{selectedLabel.role(role.value)}</span>
			</Select.Trigger>
			<Select.Content>
				{#each roles as option (option.id)}
					<Select.Item value={option.id} label={option.name}>
						<div class="flex flex-col items-start gap-0.5">
							<span class="font-medium">{option.name}</span>
							{#if option.description}
								<span class="text-xs text-muted-foreground">{option.description}</span>
							{/if}
						</div>
					</Select.Item>
				{/each}
			</Select.Content>
		</Select.Root>
		{#if role.error}
			<p class="text-xs font-medium text-destructive">{role.error}</p>
		{/if}
	</div>
	<div class="space-y-2">
		<Label for="{idPrefix}-env" class="mb-0">{scopeLabel}</Label>
		<Select.Root type="single" bind:value={environment.value} {disabled}>
			<Select.Trigger id="{idPrefix}-env" class="w-full">
				<span>{selectedLabel.environment(environment.value)}</span>
			</Select.Trigger>
			<Select.Content>
				{#each envOptions as option (option.id)}
					<Select.Item value={option.id} label={option.name}>
						{option.name}
					</Select.Item>
				{/each}
			</Select.Content>
		</Select.Root>
	</div>
</div>
