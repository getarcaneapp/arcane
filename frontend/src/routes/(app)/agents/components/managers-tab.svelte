<script lang="ts">
	import * as Alert from '@getarcaneapp/ui/alert';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Badge } from '@getarcaneapp/ui/badge';
	import { Spinner } from '@getarcaneapp/ui/spinner';
	import { createQuery } from '@tanstack/svelte-query';

	import { AddIcon, AlertIcon, MonitorIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { managersQuery } from '#lib/query/managers.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { formatRelativeTime } from '#lib/utils/formatting.js';

	import AddManagerSheet from './add-manager-sheet.svelte';

	const overviewQuery = createQuery(() => managersQuery());
	let addOpen = $state(false);
</script>

<section class="space-y-5">
	<div class="flex flex-wrap items-start justify-between gap-3">
		<div class="min-w-0">
			<h2 class="text-base font-semibold sm:text-lg">{m.managers()}</h2>
			<p class="mt-1 text-xs text-muted-foreground sm:text-sm">{m.managers_description()}</p>
		</div>
		<ArcaneButton
			action="create"
			customLabel={m.common_add_button({ resource: m.manager() })}
			icon={AddIcon}
			class="shrink-0"
			disabled={!overviewQuery.data}
			onclick={() => (addOpen = true)}
		/>
	</div>

	{#if overviewQuery.isError}
		<Alert.Root variant="destructive">
			<AlertIcon class="size-4" />
			<Alert.Title>{m.common_load_failed({ resource: m.managers() })}</Alert.Title>
			<Alert.Description>{extractApiErrorMessage(overviewQuery.error)}</Alert.Description>
		</Alert.Root>
	{:else}
		<div class="overflow-hidden rounded-xl border bg-background/60">
			{#if overviewQuery.isPending}
				<div class="flex items-center justify-center py-8">
					<Spinner class="size-6" />
				</div>
			{:else if overviewQuery.data.managers.length === 0}
				<div class="p-6 text-center text-sm text-muted-foreground">
					<MonitorIcon class="mx-auto mb-2 size-8 opacity-40" />
					{m.managers_empty()}
				</div>
			{:else}
				<ul class="divide-y divide-border/40">
					{#each overviewQuery.data.managers as manager (manager.url)}
						<li class="flex items-start justify-between gap-2 px-6 py-3">
							<div class="min-w-0 flex-1">
								<div class="truncate text-sm font-medium">{manager.url}</div>
								<div class="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
									<span>{m.common_version()} {manager.version}</span>
									<span aria-hidden="true">·</span>
									<span>{m.dashboard_all_last_seen()} {formatRelativeTime(manager.lastSeen)}</span>
									{#if manager.localDocker}
										<span aria-hidden="true">·</span>
										<span>{m.manager_local_docker()}</span>
									{/if}
								</div>
							</div>
							{#if !manager.online}
								<Badge variant="red">{m.common_offline()}</Badge>
							{:else if manager.active}
								<Badge variant="green">{m.common_active()}</Badge>
							{:else}
								<Badge variant="gray">{m.manager_standby()}</Badge>
							{/if}
						</li>
					{/each}
				</ul>
			{/if}
		</div>
	{/if}
</section>

{#if addOpen && overviewQuery.data}
	<AddManagerSheet
		bind:open={
			() => addOpen,
			(open) => {
				addOpen = open;
				overviewQuery.refetch();
			}
		}
		overview={overviewQuery.data}
	/>
{/if}
