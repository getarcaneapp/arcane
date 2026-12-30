<script lang="ts">
	import type { EnvironmentRef } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Label } from '@getarcaneapp/ui/label';
	import * as Select from '@getarcaneapp/ui/select';
	import { Select as SelectPrimitive } from 'bits-ui';

	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import { AlertIcon, ArrowDownIcon, AgentConnectionIcon, EnvironmentsIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { environmentColor } from '#lib/stores/environment-colors.store.svelte.js';
	import { environmentStore, LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { getEnvironmentStatusLabel, isEnvironmentOnline, resolveEnvironmentStatus } from '#lib/utils/docker.js';
	import { environmentName } from '#lib/utils/environments.js';

	let {
		value = $bindable(),
		permission,
		environments,
		variant = 'toolbar',
		allOption = false,
		readonly = false
	}: {
		value?: string;
		permission?: string;
		environments?: (EnvironmentRef & { offline?: boolean })[];
		variant?: 'toolbar' | 'field' | 'prefix';
		allOption?: boolean;
		readonly?: boolean;
	} = $props();

	const permitted: (EnvironmentRef & { offline?: boolean })[] = $derived(
		(environments ?? environmentStore.shown).filter((env) => !permission || hasPermission(permission, env.id))
	);
	const options = $derived([
		...(allOption ? [{ value: '', label: m.all_environments() }] : []),
		...permitted.map((env) => ({ value: env.id, label: env.name }))
	]);
	const currentId = $derived(value ?? options[0]?.value ?? '');
	const current = $derived(permitted.find((env) => env.id === currentId));
	const hasChoice = $derived(!readonly && (allOption || permitted.length > 1));

	function pick(environmentId: string) {
		value = environmentId;
	}

	function unavailableLabel(environmentId: string): string {
		const environment = environmentStore.available.find((env) => env.id === environmentId);
		if (!environment || isEnvironmentOnline(environment)) return m.common_unavailable();
		return getEnvironmentStatusLabel(resolveEnvironmentStatus(environment));
	}

	function environmentIcon(environmentId: string) {
		if (environmentId === LOCAL_DOCKER_ENVIRONMENT_ID) return EnvironmentsIcon;
		return AgentConnectionIcon;
	}
</script>

{#snippet environmentGlyph(environmentId: string)}
	{const Icon = $derived(environmentIcon(environmentId))}
	<span
		class="environment-glyph inline-flex shrink-0"
		style:--environment-color={environmentColor(environmentId) ?? 'var(--muted-foreground)'}
	>
		<Icon class="size-4" />
	</span>
{/snippet}

{#snippet prefixSeparator()}
	<span class="text-sm text-muted-foreground/60">/</span>
{/snippet}

{#if variant === 'field'}
	{#if hasChoice}
		<SelectWithLabel
			id="destination-environment"
			label={m.resource_environment_cap()}
			bind:value={() => currentId, pick}
			{options}
		/>
	{/if}
{:else if hasChoice}
	<Label for="page-environment" class="sr-only">{m.resource_environment_cap()}</Label>
	<div class={variant === 'prefix' ? 'flex shrink-0 items-center pr-3' : 'flex shrink-0 items-center'}>
		<Select.Root type="single" bind:value={() => currentId, pick}>
			<SelectPrimitive.Trigger id="page-environment">
				{#snippet child({ props })}
					<ArcaneButton
						{...props}
						action="base"
						tone={variant === 'prefix' ? 'ghost' : undefined}
						title={current?.name}
						class="shrink-0"
					>
						{#if current}
							{#if variant === 'toolbar' && !allOption}
								<span class="hidden text-muted-foreground sm:inline">{m.deploy_to()}</span>
							{/if}
							{@render environmentGlyph(current.id)}
							<span class="hidden max-w-48 truncate sm:inline">{current.name}</span>
						{:else if allOption}
							<EnvironmentsIcon class="size-4 text-muted-foreground" />
							<span class="hidden max-w-48 truncate sm:inline">{m.all_environments()}</span>
						{/if}
						<ArrowDownIcon class="size-3.5 opacity-60" />
					</ArcaneButton>
				{/snippet}
			</SelectPrimitive.Trigger>
			<Select.Content class="w-auto max-w-72 min-w-48">
				{#if allOption}
					<Select.Item value="" label={m.all_environments()}>
						<EnvironmentsIcon class="size-4 text-muted-foreground" />
						<span class="truncate">{m.all_environments()}</span>
					</Select.Item>
				{/if}
				{#each permitted as env (env.id)}
					<Select.Item value={env.id} label={env.name} disabled={env.offline}>
						{#if env.offline}
							<AlertIcon class="size-4 text-warning" />
							<span class="truncate text-muted-foreground">
								{env.name}<span class="sr-only">— {unavailableLabel(env.id)}</span>
							</span>
						{:else}
							{@render environmentGlyph(env.id)}
							<span class="truncate">{env.name}</span>
						{/if}
					</Select.Item>
				{/each}
			</Select.Content>
		</Select.Root>
		{#if variant === 'prefix'}
			{@render prefixSeparator()}
		{/if}
	</div>
{:else if variant === 'prefix' && currentId}
	<div
		class="flex min-w-0 items-baseline gap-2 pr-2 text-sm text-muted-foreground sm:shrink-0"
		title={environmentName(currentId)}
	>
		<span class="inline-flex min-w-0 items-center gap-1.5">
			{@render environmentGlyph(currentId)}
			<span class="max-w-24 self-baseline truncate sm:max-w-48">{environmentName(currentId)}</span>
		</span>
		{@render prefixSeparator()}
	</div>
{/if}

<style>
	.environment-glyph {
		color: color-mix(in srgb, var(--environment-color) 75%, var(--foreground));
	}
</style>
