<script lang="ts">
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import EnvironmentCell from '#lib/components/arcane-table/cells/environment-cell.svelte';
	import SegmentToggle from '#lib/components/segment-toggle.svelte';
	import * as StatStrip from '#lib/components/stat-strip/index.js';
	import { EmptyState } from '#lib/components/states/index.js';
	import TrendChart from '#lib/components/trend-chart.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { AlertIcon, UpdateIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { MergedUpdaterOverview } from '#lib/query/images.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import type { UpdatedResource } from '#lib/types/updater.js';
	import type { EnvironmentRow } from '#lib/utils/environments.js';
	import { formatDate, formatRelativeTime, plainDateToInstantString } from '#lib/utils/formatting.js';

	interface Props {
		overview: MergedUpdaterOverview;
		days: number;
		onDaysChange: (days: number) => void;
		onRetry: () => Promise<void>;
	}

	let { overview, days, onDaysChange, onRetry }: Props = $props();

	// One point per day; the server buckets by UTC day and only sends days with activity.
	const points = $derived.by(() => {
		const byDate = new Map(overview.trend.map((point) => [point.date, point]));
		const today = Temporal.Now.plainDateISO('UTC');
		return Array.from({ length: days }, (_, index) => {
			const date = today.subtract({ days: days - 1 - index });
			const point = byDate.get(date.toString());
			const updated = point?.updated ?? 0;
			const failed = point?.failed ?? 0;
			return {
				date: date.toString(),
				value: updated,
				secondary: failed,
				tooltip: m.updates_on_day({
					date: formatDate(plainDateToInstantString(date), { dateStyle: 'month-day' }),
					updated,
					failed
				})
			};
		});
	});
	// Even ceiling so the midpoint gridline is a whole number.
	const top = $derived(
		Math.max(2, Math.ceil(Math.max(...points.map((point) => Math.max(point.value, point.secondary))) / 2) * 2)
	);
	const hasActivity = $derived(overview.totals.updated + overview.totals.failed + overview.totals.blocked > 0);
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

{#snippet ResourceList(rows: EnvironmentRow<UpdatedResource>[], emptyLabel: string)}
	{#if rows.length === 0}
		<p class="py-6 text-sm text-muted-foreground">{emptyLabel}</p>
	{:else}
		{@const most = rows[0]?.updates ?? 1}
		<ol class="divide-y divide-border/40">
			{#each rows as row, index (`${row.environmentId}:${row.name}`)}
				<li
					class="-mx-2 grid grid-cols-index-content-action items-center gap-3 rounded-md px-2 py-3 transition-colors duration-150 hover:bg-row-hover"
				>
					<span class="text-xs text-muted-foreground tabular-nums">{index + 1}</span>
					<span class="min-w-0 space-y-1">
						<span class="block truncate text-sm font-medium">{row.name}</span>
						<EnvironmentCell value={row.environmentId} />
						<span class="block truncate text-xs text-muted-foreground">
							{row.project ? `${row.project} · ` : ''}{m.last_updated_time({ time: formatRelativeTime(row.lastUpdatedAt) })}
						</span>
					</span>
					<span class="flex items-center gap-3">
						<span class="h-1.5 w-20 overflow-hidden rounded-full bg-muted" aria-hidden="true">
							<span
								class="block h-full w-(--share-width) rounded-full bg-primary"
								style="--share-width: {(row.updates / most) * 100}%"
							></span>
						</span>
						<span class="w-8 text-right text-sm font-semibold tabular-nums">{row.updates}</span>
					</span>
				</li>
			{/each}
		</ol>
	{/if}
{/snippet}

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

<div class="space-y-12 py-6">
	<section class="space-y-4">
		<div class="flex flex-wrap items-center justify-between gap-3">
			<h3 class="text-sm font-medium">{m.updates_per_day()}</h3>
			<SegmentToggle
				label={m.updates_per_day()}
				options={[
					{ value: '30', label: m.security_risk_range_30d() },
					{ value: '90', label: m.security_risk_range_90d() }
				]}
				current={String(days)}
				onSelect={(value) => onDaysChange(Number(value))}
			/>
		</div>
		{#if hasActivity}
			<TrendChart {points} {days} max={top} ticks={[top / 2, top]} label={() => m.updates_per_day()} />
		{:else}
			<EmptyState icon={UpdateIcon} title={m.no_updates_applied()} description={m.no_updates_applied_description({ days })} />
		{/if}
	</section>

	{#if hasActivity}
		<StatStrip.Root class="sm:grid-cols-3 lg:grid-cols-5">
			<StatStrip.Item label={m.updates_applied()} value={overview.totals.updated} />
			<StatStrip.Item label={m.containers_updated()} value={overview.totals.containers} />
			<StatStrip.Item
				label={m.projects_updated()}
				help={projectsPartial ? m.project_updates_partial() : undefined}
				value={projectsMissing ? null : overview.totals.projects}
			>
				{#if projectsPartial}
					{m.jobs_status_partial()}
				{/if}
			</StatStrip.Item>
			<StatStrip.Item label={m.common_failed()} value={overview.totals.failed} />
			<StatStrip.Item label={m.blocked()} help={m.blocked_by_vulnerability_gate()} value={overview.totals.blocked} />
		</StatStrip.Root>

		<div class="grid gap-12 lg:grid-cols-3">
			<section class="min-w-0">
				<h3 class="mb-3 text-sm font-medium">{m.most_updated_containers()}</h3>
				{@render ResourceList(overview.topContainers, m.no_updates_applied())}
			</section>

			<section class="min-w-0">
				<h3 class="mb-3 text-sm font-medium">{m.most_updated_projects()}</h3>
				{#if projectsMissing}
					<p class="py-6 text-sm text-muted-foreground">{m.project_updates_unavailable()}</p>
				{:else}
					{#if projectsPartial}
						<p class="mb-3 text-xs text-muted-foreground">{m.project_updates_partial()}</p>
					{/if}
					{@render ResourceList(overview.topProjects, m.no_project_updates())}
				{/if}
			</section>

			<section class="min-w-0">
				<h3 class="mb-3 text-sm font-medium">{m.recent_updates()}</h3>
				<ul class="divide-y divide-border/40">
					{#each overview.recent as update (`${update.environmentId}:${update.name}:${update.updatedAt}`)}
						<li
							class="-mx-2 grid grid-cols-content-action items-center gap-4 rounded-md px-2 py-3 transition-colors duration-150 hover:bg-row-hover"
						>
							<span class="min-w-0 space-y-1">
								<span class="block truncate text-sm font-medium">{update.name}</span>
								<EnvironmentCell value={update.environmentId} />
								{#if update.image}
									<span class="block truncate font-mono text-xs text-muted-foreground">{update.image}</span>
								{/if}
							</span>
							<span class="text-xs whitespace-nowrap text-muted-foreground">{formatRelativeTime(update.updatedAt)}</span>
						</li>
					{/each}
				</ul>
			</section>
		</div>
	{/if}
</div>
