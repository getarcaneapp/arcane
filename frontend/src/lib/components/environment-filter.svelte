<script lang="ts">
	import { refreshAll } from '$app/navigation';
	import * as Command from '@getarcaneapp/ui/command';
	import * as Popover from '@getarcaneapp/ui/popover';
	import * as Tooltip from '@getarcaneapp/ui/tooltip';
	import { cn } from '@getarcaneapp/ui/utils';
	import { mergeProps } from 'bits-ui';

	import { ArrowsUpDownIcon, CheckIcon, EnvironmentsIcon, FilterIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { environmentColor } from '#lib/stores/environment-colors.store.svelte.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import { getEnvironmentStatusLabel, isEnvironmentOnline, resolveEnvironmentStatus } from '#lib/utils/docker.js';

	let { mobile = false, isCollapsed = false }: { mobile?: boolean; isCollapsed?: boolean } = $props();

	let open = $state(false);

	const environments = $derived(environmentStore.filterable);
	const filter = $derived(environmentStore.filter);
	const picked = $derived(filter.length === 0 ? [] : environmentStore.shown);
	const title = $derived(picked.length === 0 ? m.all_environments() : picked.map((env) => env.name).join(', '));
	const subtitle = $derived(
		picked.length === 0
			? m.all_environments_count({ count: environments.length })
			: m.count_of_total_agents({ count: picked.length, total: environments.length })
	);
	const label = $derived(m.agent_filter_label({ current: title }));

	function apply(environmentIds: string[]) {
		environmentStore.setFilter(environmentIds);
		// The root load reads Swarm and Podman status for the shown environments only.
		void refreshAll();
	}

	function showAll() {
		apply([]);
		open = false;
	}

	function toggle(environmentId: string) {
		apply(filter.includes(environmentId) ? filter.filter((id) => id !== environmentId) : [...filter, environmentId]);
	}
</script>

{#snippet environmentOption(environment: (typeof environments)[number])}
	{const isPicked = $derived(filter.includes(environment.id))}
	<Command.Item
		value={environment.id}
		keywords={[environment.name]}
		onSelect={() => toggle(environment.id)}
		data-testid={`environment-filter-option-${environment.id}`}
	>
		<div
			class={cn(
				'flex size-4 shrink-0 items-center justify-center rounded-sm border border-primary',
				isPicked ? 'bg-primary text-primary-foreground' : 'opacity-50 [&_svg]:invisible'
			)}
			aria-hidden="true"
		>
			<CheckIcon class="size-6 text-foreground" />
		</div>
		<span
			class="size-2 shrink-0 rounded-full bg-(--environment-color)"
			style:--environment-color={environmentColor(environment.id)}
			aria-hidden="true"
		></span>
		<span class="min-w-0 flex-1 truncate">{environment.name}</span>
		{#if !isEnvironmentOnline(environment)}
			<span class="shrink-0 text-xs text-muted-foreground">
				{getEnvironmentStatusLabel(resolveEnvironmentStatus(environment))}
			</span>
		{/if}
	</Command.Item>
{/snippet}

<!-- With one environment there is nothing to narrow. -->
{#if environments.length > 1}
	<Popover.Root bind:open>
		{#if mobile}
			<Popover.Trigger>
				{#snippet child({ props })}
					<button
						{...props}
						type="button"
						aria-label={label}
						data-testid="environment-filter-trigger"
						class={cn(
							'flex w-full items-center gap-3 rounded-lg px-4 py-3 text-left text-sm font-medium transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-hidden',
							picked.length > 0 ? 'bg-primary/10 text-foreground' : 'text-muted-foreground hover:text-foreground'
						)}
					>
						<FilterIcon class="size-5 shrink-0" aria-hidden="true" />
						<span class="min-w-0 flex-1 truncate">{title}</span>
						<span class="shrink-0 text-xs font-normal text-muted-foreground tabular-nums">{subtitle}</span>
						<ArrowsUpDownIcon class="size-4 shrink-0 opacity-60" aria-hidden="true" />
					</button>
				{/snippet}
			</Popover.Trigger>
		{:else}
			<Tooltip.Root>
				<Tooltip.Trigger>
					{#snippet child({ props: tooltipProps })}
						<Popover.Trigger>
							{#snippet child({ props: popoverProps })}
								<button
									{...mergeProps(tooltipProps, popoverProps)}
									type="button"
									aria-label={label}
									data-testid="environment-filter-trigger"
									class={cn(
										'relative flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-md transition-colors focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-hidden',
										picked.length > 0
											? 'bg-primary/15 text-primary hover:bg-primary/25'
											: 'bg-sidebar-accent text-sidebar-foreground/60 hover:text-sidebar-foreground'
									)}
								>
									<FilterIcon class="size-4" aria-hidden="true" />
									{#if picked.length > 0}
										<span
											class="absolute -top-0.5 -right-0.5 flex min-w-4 items-center justify-center rounded-full bg-primary px-1 text-3xs leading-4 font-bold text-primary-foreground tabular-nums ring-2 ring-sidebar"
										>
											{picked.length}
										</span>
									{/if}
								</button>
							{/snippet}
						</Popover.Trigger>
					{/snippet}
				</Tooltip.Trigger>
				<Tooltip.Content side={isCollapsed ? 'right' : 'bottom'} hidden={open}>{label}</Tooltip.Content>
			</Tooltip.Root>
		{/if}
		<Popover.Content
			side={isCollapsed ? 'right' : 'bottom'}
			align={mobile || isCollapsed ? 'start' : 'end'}
			class={mobile ? 'w-(--bits-popover-anchor-width)' : 'w-64'}
			data-testid="environment-filter-content"
		>
			<Command.Root>
				<Command.Input placeholder={m.search_agents()} />
				<Command.List>
					<Command.Empty>{m.common_no_results_found()}</Command.Empty>
					<Command.Group>
						<Command.Item value={m.all_environments()} onSelect={showAll} data-testid="environment-filter-all">
							<span class="flex size-4 shrink-0 items-center justify-center">
								<EnvironmentsIcon class="size-4" aria-hidden="true" />
							</span>
							<span class="min-w-0 flex-1 truncate">{m.all_environments()}</span>
							{#if picked.length === 0}
								<CheckIcon class="size-5 text-foreground" aria-hidden="true" />
							{/if}
						</Command.Item>
					</Command.Group>
					<Command.Separator />
					<Command.Group>
						{#each environments as environment (environment.id)}
							{@render environmentOption(environment)}
						{/each}
					</Command.Group>
				</Command.List>
			</Command.Root>
		</Popover.Content>
	</Popover.Root>
{/if}
