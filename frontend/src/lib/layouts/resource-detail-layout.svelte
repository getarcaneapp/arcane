<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { cn } from '@getarcaneapp/ui/utils';
	import type { Snippet } from 'svelte';

	import ActionButtonGroup from '#lib/components/action-button-group/action-button-group.svelte';
	import type { ActionButton } from '#lib/components/action-button-group/types.js';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import { ArrowLeftIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	interface Props {
		backUrl?: string;
		backLabel?: string;
		title: string;
		environmentId?: string;
		subtitle?: string;
		actions?: ActionButton[];
		badges?: Snippet;
		headerExtra?: Snippet;
		children: Snippet;
		class?: string;
	}

	let {
		backUrl,
		backLabel,
		title,
		environmentId,
		subtitle,
		actions = [],
		badges,
		headerExtra,
		children,
		class: className = ''
	}: Props = $props();

	const backTitle = $derived(backLabel ? m.common_back_to({ resource: backLabel }) : undefined);
	let scrollY = $state(0);
	const showFloatingHeader = $derived(scrollY > 120);
</script>

<svelte:window bind:scrollY />

{#if showFloatingHeader}
	<div
		class="fixed top-4 left-1/2 z-(--arcane-z-page-floating) w-full-inset max-w-fit -translate-x-1/2 animate-in px-2 duration-200 fade-in slide-in-from-top-2 sm:w-auto sm:px-0"
	>
		<div
			class="bubble-shadow-lg flex items-center gap-3 rounded-lg border border-border/60 bg-popover/95 px-4 py-2 backdrop-blur-md supports-backdrop-filter:bg-popover/85"
		>
			{#if backUrl}
				<ArcaneButton
					action="base"
					tone="ghost"
					href={backUrl}
					class="size-8 rounded-md p-0"
					title={backTitle}
					aria-label={backTitle}
				>
					<ArrowLeftIcon class="size-4" />
				</ArcaneButton>

				<div class="h-4 w-px bg-border/60"></div>
			{/if}

			<span class="max-w-50 truncate text-sm font-semibold">{title}</span>

			{#if actions.length > 0}
				<div class="h-4 w-px bg-border/60"></div>
				<ActionButtonGroup buttons={actions} />
			{/if}
		</div>
	</div>
{/if}

<div class={cn('space-y-4 pb-8', className)}>
	<div class="@container space-y-3 px-4 pt-3">
		<div class="flex items-start gap-3 @max-xl:flex-wrap">
			<div class="flex max-w-7-10 min-w-0 items-start gap-2 @max-xl:contents">
				{#if backUrl}
					<ArcaneButton action="base" tone="ghost" href={backUrl} title={backTitle} aria-label={backTitle}>
						<ArrowLeftIcon class="size-4" />
						{m.common_back()}
					</ArcaneButton>
				{/if}
				<div class="min-w-0 @max-xl:order-last @max-xl:w-full">
					<div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
						<div class="flex min-h-9 min-w-0 items-center @max-xl:flex-wrap">
							{#if environmentId}
								<EnvironmentDestinationSelect value={environmentId} variant="prefix" readonly />
							{/if}
							<h1 class="truncate text-sm font-semibold" {title}>{title}</h1>
						</div>
						{@render badges?.()}
					</div>
					{#if subtitle}
						<p class="mt-0.5 text-sm text-muted-foreground">{subtitle}</p>
					{/if}
				</div>
			</div>

			<ActionButtonGroup buttons={actions} class="min-w-9 flex-1 basis-0" />
		</div>

		{@render headerExtra?.()}
	</div>

	<div class="space-y-6 px-1 sm:px-4">
		{@render children()}
	</div>
</div>
