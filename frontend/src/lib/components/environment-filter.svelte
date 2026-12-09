<script lang="ts">
	import { invalidateAll } from '$app/navigation';

	import * as Command from '#lib/components/ui/command/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import { AgentIcon, ArrowsUpDownIcon, CheckIcon, EnvironmentsIcon, FilterIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { environmentColor } from '#lib/stores/environment-colors.store.svelte.js';
	import { environmentStore, LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
	import { cn } from '#lib/utils.js';
	import { isEnvironmentOnline } from '#lib/utils/docker.js';

	let { mobile = false, isCollapsed = false }: { mobile?: boolean; isCollapsed?: boolean } = $props();

	let open = $state(false);

	const environments = $derived(environmentStore.filterable);
	const filter = $derived(environmentStore.filter);
	const picked = $derived(environments.filter((env) => filter.includes(env.id)));
	const title = $derived(picked.length === 0 ? m.all_environments() : picked.map((env) => env.name).join(', '));
	const subtitle = $derived(
		picked.length === 0
			? m.all_environments_count({ count: environments.length })
			: m.count_of_total_agents({ count: picked.length, total: environments.length })
	);
	const TriggerIcon = $derived.by(() => {
		if (picked.length > 1) return FilterIcon;
		if (picked.length === 1 && picked[0]!.id !== LOCAL_DOCKER_ENVIRONMENT_ID) return AgentIcon;
		return EnvironmentsIcon;
	});

	function apply(environmentIds: string[]) {
		environmentStore.setFilter(environmentIds);
		// The root load reads Swarm and Podman status for the shown environments only.
		void invalidateAll();
	}

	function showOnly(environmentIds: string[]) {
		apply(environmentIds);
		open = false;
	}

	function toggle(environmentId: string) {
		apply(filter.includes(environmentId) ? filter.filter((id) => id !== environmentId) : [...filter, environmentId]);
	}
</script>

<!-- With one environment there is nothing to narrow. -->
{#if environments.length > 1}
	<Popover.Root bind:open>
		<Popover.Trigger>
			{#snippet child({ props })}
				{#if mobile}
					<button
						{...props}
						type="button"
						aria-label={m.agent_filter_label({ current: title })}
						data-testid="environment-filter-trigger"
						class={cn(
							'flex w-full items-center gap-3 rounded-lg px-4 py-3 text-left text-sm font-medium transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-hidden',
							picked.length > 0 ? 'bg-primary/10 text-foreground' : 'text-muted-foreground hover:text-foreground'
						)}
					>
						<TriggerIcon class="size-5 shrink-0" aria-hidden="true" />
						<span class="min-w-0 flex-1 truncate">{title}</span>
						<span class="shrink-0 text-xs font-normal text-muted-foreground tabular-nums">{subtitle}</span>
						<ArrowsUpDownIcon class="size-4 shrink-0 opacity-60" aria-hidden="true" />
					</button>
				{:else}
					<button
						{...props}
						type="button"
						title={m.agent_filter_label({ current: title })}
						aria-label={m.agent_filter_label({ current: title })}
						data-testid="environment-filter-trigger"
						class={cn(
							'relative flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-lg transition-colors focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-hidden',
							picked.length > 0
								? 'bg-primary/15 text-primary hover:bg-primary/20'
								: 'text-sidebar-foreground/60 hover:bg-sidebar-accent hover:text-sidebar-accent-foreground'
						)}
					>
						<TriggerIcon class="size-4" aria-hidden="true" />
						{#if picked.length > 0}
							<span
								class="absolute -top-0.5 -right-0.5 flex min-w-4 items-center justify-center rounded-full bg-primary px-1 text-3xs leading-4 font-bold text-primary-foreground tabular-nums ring-2 ring-sidebar"
							>
								{picked.length}
							</span>
						{/if}
					</button>
				{/if}
			{/snippet}
		</Popover.Trigger>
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
						<Command.Item value={m.all_environments()} onSelect={() => showOnly([])} data-testid="environment-filter-all">
							<span class="flex size-6 shrink-0 items-center justify-center">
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
							{@const isPicked = filter.includes(environment.id)}
							<Command.Item
								value={environment.id}
								keywords={[environment.name]}
								onSelect={() => showOnly([environment.id])}
								data-testid={`environment-filter-option-${environment.id}`}
							>
								<!-- The row shows only this environment; the checkbox adds it to, or removes it from, the ones shown. -->
								<button
									type="button"
									role="checkbox"
									aria-checked={isPicked}
									aria-label={m.include_agent({ name: environment.name })}
									title={m.include_agent({ name: environment.name })}
									class="group/check flex size-6 shrink-0 items-center justify-center rounded-md hover:bg-foreground/10 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-hidden"
									onclick={(event) => {
										event.stopPropagation();
										toggle(environment.id);
									}}
									onkeydown={(event) => {
										// Enter and Space tick the box instead of picking the row; Escape still closes the popover.
										if (event.key === 'Enter' || event.key === ' ') event.stopPropagation();
									}}
								>
									<span
										class={cn(
											'flex size-4 items-center justify-center rounded-sm border border-primary',
											isPicked
												? 'bg-primary text-primary-foreground'
												: 'opacity-50 group-hover/check:opacity-100 [&_svg]:invisible'
										)}
									>
										<CheckIcon class="size-6 text-foreground" />
									</span>
								</button>
								<span
									class="size-2 shrink-0 rounded-full bg-(--environment-color)"
									style:--environment-color={environmentColor(environment.id)}
									aria-hidden="true"
								></span>
								<span class="min-w-0 flex-1 truncate">{environment.name}</span>
								{#if !isEnvironmentOnline(environment)}
									<span class="shrink-0 text-xs text-muted-foreground">{m.common_offline()}</span>
								{/if}
							</Command.Item>
						{/each}
					</Command.Group>
				</Command.List>
			</Command.Root>
		</Popover.Content>
	</Popover.Root>
{/if}
