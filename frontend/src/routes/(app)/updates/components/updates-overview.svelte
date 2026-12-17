<script lang="ts">
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import type { ColumnSpec } from '#lib/components/arcane-table/arcane-table.types.svelte.js';
	import UniversalMobileCard from '#lib/components/arcane-table/cards/universal-mobile-card.svelte';
	import EnvironmentCell from '#lib/components/arcane-table/cells/environment-cell.svelte';
	import { environmentColumns } from '#lib/components/arcane-table/environment-column.js';
	import SegmentToggle from '#lib/components/segment-toggle.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import MonoCell from '#lib/components/vulnerability/mono-cell.svelte';
	import { AlertIcon, ArrowDownIcon, ContainersIcon, ImagesIcon, ProjectsIcon, UpdateIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { MergedUpdaterOverview } from '#lib/query/images.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import type { RecentUpdate, UpdatedResource } from '#lib/types/updater.js';
	import { ENVIRONMENT_FILTER, environmentFilterIds, type EnvironmentRow } from '#lib/utils/environments.js';
	import { formatDateTime, formatRelativeTime } from '#lib/utils/formatting.js';

	import UpdateActivity from './update-activity.svelte';

	interface Props {
		overview: MergedUpdaterOverview;
		days: number;
		onDaysChange: (days: number) => void;
		onRetry: () => Promise<void>;
	}

	type RankedRow = EnvironmentRow<UpdatedResource> & { id: string };
	type RecentRow = EnvironmentRow<RecentUpdate> & { id: string; status: 'updated' | 'failed'; error?: string };

	let { overview, days, onDaysChange, onRetry }: Props = $props();
	let ranking = $state('containers');
	let rankedOptions = $state<SearchPaginationSortRequest>({
		pagination: { page: 1, limit: 20 },
		sort: { column: 'updates', direction: 'desc' }
	});
	let recentOptions = $state<SearchPaginationSortRequest>({
		pagination: { page: 1, limit: 20 },
		sort: { column: 'updatedAt', direction: 'desc' }
	});
	const statuses = {
		updated: { label: m.common_updated(), variant: 'green' },
		failed: { label: m.common_failed(), variant: 'red' }
	} as const;
	const projects = $derived(ranking === 'projects');

	// The overview arrives whole, so search, filters, sorting and paging run in the browser.
	function localPage<T extends { environmentId: string; environmentName: string }>(
		rows: T[],
		options: SearchPaginationSortRequest,
		searchable: (keyof T)[]
	) {
		const query = options.search?.trim().toLowerCase();
		const agents = environmentFilterIds(options.filters?.[ENVIRONMENT_FILTER]);
		const filters = Object.entries(options.filters ?? {}).filter(([key]) => key !== ENVIRONMENT_FILTER);
		const matches = rows.filter((row) => {
			if (agents.length && !agents.includes(row.environmentId)) return false;
			for (const [key, value] of filters) {
				const allowed = [value].flat().map(String);
				if (allowed.length && !allowed.includes(String(row[key as keyof T]))) return false;
			}
			return (
				!query ||
				searchable.some((key) =>
					String(row[key] ?? '')
						.toLowerCase()
						.includes(query)
				)
			);
		});
		const sort = options.sort;
		if (sort) {
			const column = (sort.column === ENVIRONMENT_FILTER ? 'environmentName' : sort.column) as keyof T;
			const sign = sort.direction === 'asc' ? 1 : -1;
			matches.sort((a, b) => {
				const x = a[column];
				const y = b[column];
				let order: number;
				if (typeof x === 'number' && typeof y === 'number') order = x - y;
				else if (String(column).endsWith('At')) order = Date.parse(String(x)) - Date.parse(String(y));
				else order = String(x ?? '').localeCompare(String(y ?? ''), undefined, { numeric: true });
				return order * sign;
			});
		}
		const { page, limit } = options.pagination!;
		const totalPages = limit > 0 ? Math.ceil(matches.length / limit) : 1;
		const currentPage = Math.min(page, Math.max(1, totalPages));
		return {
			data: limit > 0 ? matches.slice((currentPage - 1) * limit, currentPage * limit) : matches,
			pagination: { currentPage, totalPages, totalItems: matches.length, itemsPerPage: limit }
		};
	}

	const rankedRows = $derived<RankedRow[]>(
		(projects ? overview.topProjects : overview.topContainers).map((row) => ({ ...row, id: row.name }))
	);
	const recentRows = $derived<RecentRow[]>([
		...overview.recent.map((update) => ({
			...update,
			id: `${update.name}:${update.updatedAt}:updated`,
			status: 'updated' as const
		})),
		...overview.failures.map((failure) => ({
			...failure,
			id: `${failure.name}:${failure.failedAt}:failed`,
			updatedAt: failure.failedAt,
			status: 'failed' as const
		}))
	]);
	const rankedItems = $derived(localPage(rankedRows, rankedOptions, ['name', 'project', 'environmentName']));
	const recentItems = $derived(localPage(recentRows, recentOptions, ['name', 'project', 'image', 'error', 'environmentName']));
	const rankedColumns = $derived([
		...environmentColumns<RankedRow>(),
		{ accessorKey: 'name', title: projects ? m.project() : m.container(), sortable: true, card: 'title' },
		{ accessorKey: 'updates', title: m.updates(), sortable: true, width: 'min', align: 'right' },
		{ accessorKey: 'lastUpdatedAt', title: m.last_updated(), sortable: true, cell: relativeTimeCell }
	] satisfies ColumnSpec<RankedRow>[]);
	const recentColumns = $derived([
		...environmentColumns<RecentRow>(),
		{
			accessorKey: 'status',
			title: m.common_status(),
			sortable: true,
			width: 'min',
			cell: statusCell,
			filterOptions: Object.entries(statuses).map(([value, { label }]) => ({ value, label }))
		},
		{ accessorKey: 'name', title: m.container(), sortable: true, card: 'title' },
		{ accessorKey: 'image', title: m.common_image(), sortable: true, cell: imageCell },
		{ accessorKey: 'updatedAt', title: m.events_col_time(), sortable: true, cell: dateTimeCell }
	] satisfies ColumnSpec<RecentRow>[]);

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

{#snippet relativeTimeCell({ value }: { value: unknown })}
	<time datetime={String(value)} title={formatDateTime(String(value))}>{formatRelativeTime(String(value))}</time>
{/snippet}
{#snippet dateTimeCell({ value }: { value: unknown })}
	<time datetime={String(value)}>{formatDateTime(String(value))}</time>
{/snippet}
{#snippet imageCell({ value }: { value: unknown })}
	{#if value}<MonoCell value={String(value)} />{:else}—{/if}
{/snippet}
{#snippet statusCell({ item }: { item: RecentRow })}
	<Badge variant={statuses[item.status].variant} size="sm" title={item.error}>{statuses[item.status].label}</Badge>
{/snippet}
{#snippet rankedCard({ item }: { item: RankedRow })}
	<UniversalMobileCard
		{item}
		icon={{ component: projects ? ProjectsIcon : ContainersIcon, variant: 'blue' }}
		title={(row) => row.name}
		subtitle={(row) => row.environmentName}
		fields={[
			{ label: m.updates(), getValue: (row) => String(row.updates) },
			{ label: m.last_updated(), getValue: (row) => formatRelativeTime(row.lastUpdatedAt) }
		]}
	/>
{/snippet}
{#snippet recentCard({ item }: { item: RecentRow })}
	<UniversalMobileCard
		{item}
		icon={{ component: UpdateIcon, variant: item.status === 'failed' ? 'red' : 'emerald' }}
		title={(row) => row.name}
		subtitle={(row) => row.environmentName}
		badges={[{ text: statuses[item.status].label, variant: statuses[item.status].variant }]}
		fields={[
			{ label: m.common_image(), getValue: (row) => row.image, icon: ImagesIcon, type: 'mono', show: !!item.image },
			{ label: m.events_col_time(), getValue: (row) => formatDateTime(row.updatedAt) },
			{ label: m.common_error(), getValue: (row) => row.error, layout: 'stacked', show: !!item.error }
		]}
	/>
{/snippet}

<div class="space-y-7 py-3">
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

		<section class="space-y-3">
			<div class="flex flex-wrap items-center justify-between gap-2">
				<h3 class="text-base font-semibold">{m.most_updated()}</h3>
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
			{:else}
				<ArcaneTable
					persistKey="arcane-updates-most-updated-table"
					items={rankedItems}
					columns={rankedColumns}
					mobileCard={rankedCard}
					bind:requestOptions={rankedOptions}
					selectionDisabled
				>
					{#snippet emptyState()}
						<p class="py-10 text-center text-sm text-muted-foreground">
							{projects ? m.no_project_updates() : m.no_updates_applied()}
						</p>
					{/snippet}
				</ArcaneTable>
			{/if}
		</section>

		<section class="space-y-3">
			<h3 class="text-base font-semibold">{m.recent_updates()}</h3>
			<ArcaneTable
				persistKey="arcane-updates-recent-table"
				items={recentItems}
				columns={recentColumns}
				mobileCard={recentCard}
				bind:requestOptions={recentOptions}
				selectionDisabled
			>
				{#snippet emptyState()}
					<p class="py-10 text-center text-sm text-muted-foreground">{m.no_updates_applied()}</p>
				{/snippet}
			</ArcaneTable>
		</section>
	{/if}
</div>
