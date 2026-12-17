<script lang="ts">
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import ArcaneTableHeader from '#lib/components/arcane-table/arcane-table-header.svelte';
	import EnvironmentCell from '#lib/components/arcane-table/cells/environment-cell.svelte';
	import SegmentToggle from '#lib/components/segment-toggle.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import { AlertIcon, ArrowDownIcon, UpdateIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { MergedUpdaterOverview } from '#lib/query/images.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import { formatDateTime, formatRelativeTime } from '#lib/utils/formatting.js';

	import UpdateActivity from './update-activity.svelte';

	interface Props {
		overview: MergedUpdaterOverview;
		days: number;
		onDaysChange: (days: number) => void;
		onRetry: () => Promise<void>;
	}

	type SortKey = 'name' | 'environmentName' | 'updates' | 'lastUpdatedAt';
	let { overview, days, onDaysChange, onRetry }: Props = $props();
	let ranking = $state('containers');
	let showAllRecent = $state(false);
	let showAllRanked = $state(false);
	let sortKey = $state<SortKey>('updates');
	let descending = $state(true);
	const previewSize = 5;
	const projects = $derived(ranking === 'projects');
	const rows = $derived(
		(projects ? overview.topProjects : overview.topContainers).toSorted((a, b) => {
			let order: number;
			if (sortKey === 'updates') order = a.updates - b.updates;
			else if (sortKey === 'lastUpdatedAt') order = Date.parse(a.lastUpdatedAt) - Date.parse(b.lastUpdatedAt);
			else order = a[sortKey].localeCompare(b[sortKey], undefined, { numeric: true });
			return descending ? -order : order;
		})
	);
	const recent = $derived(
		[
			...overview.recent.map((update) => ({ ...update, failed: false })),
			...overview.failures.map((failure) => ({ ...failure, updatedAt: failure.failedAt, failed: true, image: undefined }))
		].sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt))
	);
	const totals = $derived(overview.totals);
	const hasActivity = $derived(totals.updated + totals.failed + totals.blocked > 0);
	const hasProjectData = $derived(
		overview.byEnvironment.length > 0
			? overview.byEnvironment.some(({ data }) => !data.projectsUnavailable)
			: overview.topProjects.length > 0
	);
	const anyProjectsUnavailable = $derived(
		Boolean(overview.projectsUnavailable || overview.byEnvironment.some(({ data }) => data.projectsUnavailable))
	);
	const projectsMissing = $derived(anyProjectsUnavailable && !hasProjectData);
	const projectsPartial = $derived(anyProjectsUnavailable && hasProjectData);
</script>

{#if overview.failedEnvironments.length > 0}
	<Alert.Root variant="warning-subtle" size="sm" icon={AlertIcon}>
		<div class="flex flex-wrap items-center justify-between gap-2">
			<Alert.Description>
				{m.all_environments_unavailable({
					environments: overview.failedEnvironments
						.map(({ environment, message }) => `${environment.name} (${message})`)
						.join(', ')
				})}
			</Alert.Description>
			<ArcaneButton action="refresh" customLabel={m.common_retry()} onClickPromise={onRetry} />
		</div>
	</Alert.Root>
{/if}

{#if overview.excludedEnvironments.length > 0}
	<Alert.Root variant="warning-subtle" size="sm" icon={AlertIcon} class="mt-3">
		<Alert.Description>
			{m.all_environments_excluded({
				count: overview.excludedEnvironments.length,
				limit: settingsStore.current?.allEnvironmentsLimit ?? 0
			})}
		</Alert.Description>
	</Alert.Root>
{/if}

{#snippet more(count: number, expanded: boolean, toggle: () => void)}
	{#if count > previewSize}
		<button type="button" class="text-xs font-medium text-primary-text hover:underline" aria-expanded={expanded} onclick={toggle}>
			{expanded ? m.show_less() : m.count_more({ count: count - previewSize })}
		</button>
	{/if}
{/snippet}

{#snippet heading(key: SortKey, title: string)}
	{@const direction = descending ? 'descending' : 'ascending'}
	<Table.Head aria-sort={sortKey === key ? direction : undefined}>
		<ArcaneTableHeader
			{title}
			align={key === 'updates' ? 'right' : 'left'}
			column={{
				getCanSort: () => true,
				getIsSorted: () => {
					if (key !== sortKey) return false;
					return descending ? 'desc' : 'asc';
				},
				toggleSorting: () => {
					descending = sortKey === key ? !descending : key === 'updates' || key === 'lastUpdatedAt';
					sortKey = key;
				}
			}}
		/>
	</Table.Head>
{/snippet}

<div class="mx-auto max-w-7xl space-y-7 py-3">
	<div class="flex items-center justify-between gap-3">
		<h3 class="text-base font-semibold">{m.activity()}</h3>
		<SegmentToggle
			label={m.update_history_range()}
			options={[
				{ value: '30', label: m.security_risk_range_30d() },
				{ value: '90', label: m.security_risk_range_90d() }
			]}
			current={String(days)}
			onSelect={(value) => onDaysChange(Number(value))}
		/>
	</div>
	{#if !hasActivity}
		<EmptyState icon={UpdateIcon} title={m.no_updates_applied()} description={m.no_updates_applied_description({ days })} />
	{:else}
		<div class="grid items-center gap-6 lg:grid-cols-3 lg:gap-12">
			<div class="space-y-5 tabular-nums">
				<dl class="flex flex-wrap gap-x-8 gap-y-3">
					{#each [{ label: m.updates_applied(), count: totals.updated, color: 'bg-primary', help: undefined }, { label: m.common_failed(), count: totals.failed, color: 'bg-destructive', help: undefined }, { label: m.blocked(), count: totals.blocked, color: 'bg-warning', help: m.blocked_by_vulnerability_gate() }] as outcome (outcome.label)}
						<div title={outcome.help}>
							<dt class="flex items-center gap-2 text-xs text-muted-foreground">
								<span class={['size-2 rounded-sm', outcome.color]}></span>{outcome.label}
							</dt>
							<dd class="mt-1 text-3xl font-semibold">{outcome.count}</dd>
						</div>
					{/each}
				</dl>
				<dl class="space-y-1 text-sm text-muted-foreground">
					<div class="flex justify-between gap-2">
						<dt>{m.containers_updated()}</dt>
						<dd class="font-medium text-foreground">{totals.containers}</dd>
					</div>
					<div class="flex justify-between gap-2">
						<dt>{m.projects_updated()}</dt>
						<dd class="font-medium text-foreground">{projectsMissing ? m.common_unavailable() : totals.projects}</dd>
					</div>
				</dl>
				{#if projectsPartial}<p class="text-xs text-muted-foreground">{m.project_updates_partial()}</p>{/if}
			</div>
			<div class="min-w-0 lg:col-span-2"><UpdateActivity trend={overview.trend} {days} /></div>
		</div>

		{#if overview.failures.length}
			<details class="group text-sm">
				<summary class="flex cursor-pointer list-none items-center gap-2 font-medium text-destructive">
					<AlertIcon class="size-4" />{m.recent_failures()} ({overview.failures.length})<ArrowDownIcon
						class="size-4 group-open:rotate-180"
					/>
				</summary>
				<ul class="divide-y divide-border/50">
					{#each overview.failures as failure (`${failure.environmentId}:${failure.name}:${failure.failedAt}`)}
						<li class="space-y-1 py-3 wrap-anywhere">
							<div class="flex flex-wrap items-center gap-3 font-medium">
								{failure.name}
								<EnvironmentCell value={failure.environmentId} />
								<time datetime={failure.failedAt} class="text-xs text-muted-foreground">{formatDateTime(failure.failedAt)}</time>
							</div>
							<p class="whitespace-pre-wrap text-muted-foreground">{failure.error || m.no_error_recorded()}</p>
						</li>
					{/each}
				</ul>
			</details>
		{/if}

		<section class="space-y-2">
			<div class="flex flex-wrap items-center justify-between gap-2">
				<div class="flex items-center gap-3">
					<h3 class="text-base font-semibold">{m.most_updated()}</h3>
					{@render more(rows.length, showAllRanked, () => (showAllRanked = !showAllRanked))}
				</div>
				<SegmentToggle
					label={m.most_updated()}
					options={[
						{ value: 'containers', label: m.containers() },
						{ value: 'projects', label: m.projects_title() }
					]}
					current={ranking}
					onSelect={(value) => (ranking = value)}
				/>
			</div>
			{#if projects && projectsMissing}
				<p class="py-4 text-sm text-muted-foreground">{m.project_updates_unavailable()}</p>
			{:else if rows.length === 0}
				<p class="py-4 text-sm text-muted-foreground">{projects ? m.no_project_updates() : m.no_updates_applied()}</p>
			{:else}
				<div class="overflow-x-auto">
					<Table.Root>
						<Table.Header>
							<Table.Row>
								{@render heading('name', projects ? m.project() : m.container())}
								{@render heading('environmentName', m.environment())}
								{@render heading('updates', m.updates())}
								{@render heading('lastUpdatedAt', m.last_updated())}
							</Table.Row>
						</Table.Header>
						<Table.Body>
							{#each showAllRanked ? rows : rows.slice(0, previewSize) as row (`${row.environmentId}:${row.name}`)}
								<Table.Row>
									<Table.Cell title={row.project}>{row.name}</Table.Cell>
									<Table.Cell><EnvironmentCell value={row.environmentId} /></Table.Cell>
									<Table.Cell class="text-right">{row.updates}</Table.Cell>
									<Table.Cell>
										<time datetime={row.lastUpdatedAt} title={formatDateTime(row.lastUpdatedAt)}>
											{formatRelativeTime(row.lastUpdatedAt)}
										</time>
									</Table.Cell>
								</Table.Row>
							{/each}
						</Table.Body>
					</Table.Root>
				</div>
			{/if}
		</section>

		{#if recent.length}
			<section class="space-y-2">
				<div class="flex items-center gap-3">
					<h3 class="text-base font-semibold">{m.recent_updates()}</h3>
					{@render more(recent.length, showAllRecent, () => (showAllRecent = !showAllRecent))}
				</div>
				<div class="overflow-x-auto">
					<Table.Root>
						<Table.Header>
							<Table.Row>
								<Table.Head>{m.common_status()}</Table.Head><Table.Head>{m.container()}</Table.Head><Table.Head>
									{m.environment()}
								</Table.Head><Table.Head>{m.common_image()}</Table.Head><Table.Head class="text-right">
									{m.events_col_time()}
								</Table.Head>
							</Table.Row>
						</Table.Header>
						<Table.Body>
							{#each showAllRecent ? recent : recent.slice(0, previewSize) as update (`${update.environmentId}:${update.name}:${update.updatedAt}:${update.failed}`)}
								<Table.Row>
									<Table.Cell>
										<span class={update.failed ? 'text-destructive' : 'text-success'}>
											{update.failed ? m.common_failed() : m.common_updated()}
										</span>
									</Table.Cell>
									<Table.Cell>{update.name}</Table.Cell>
									<Table.Cell><EnvironmentCell value={update.environmentId} /></Table.Cell>
									<Table.Cell>
										<code class="block max-w-80 truncate text-xs" title={update.image}>{update.image || '—'}</code>
									</Table.Cell>
									<Table.Cell class="text-right">
										<time datetime={update.updatedAt}>{formatDateTime(update.updatedAt)}</time>
									</Table.Cell>
								</Table.Row>
							{/each}
						</Table.Body>
					</Table.Root>
				</div>
			</section>
		{/if}
	{/if}
</div>
