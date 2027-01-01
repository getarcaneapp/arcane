<script lang="ts">
	import type { GetHostMetricsRange, ProjectMetricsBreakdownItem } from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { Skeleton } from '@getarcaneapp/ui/skeleton';
	import { createQuery } from '@tanstack/svelte-query';
	import { SvelteMap } from 'svelte/reactivity';

	import { usagePercent } from '#lib/components/metric-ring.svelte';
	import {
		AlertIcon,
		ArrowDownIcon,
		ArrowUpIcon,
		ArrowsUpDownIcon,
		CpuIcon,
		MemoryStickIcon,
		ProjectsIcon,
		UpdateIcon
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { isAgentOutdatedError, projectMetricsBreakdownQuery } from '#lib/query/metrics.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { environmentHref } from '#lib/utils/environments.js';
	import { bytes } from '#lib/utils/formatting.js';

	type SortColumn = 'name' | 'containers' | 'cpu' | 'memory';
	type SortDirection = 'ascending' | 'descending';

	interface BudgetSegment {
		key: string;
		label: string;
		share: number;
		detail: string;
		colorClass: string;
		interactive: boolean;
	}

	interface Props {
		environmentId: string;
		range: GetHostMetricsRange;
	}

	const PROJECT_COLORS = [
		'bg-metric-cpu',
		'bg-metric-memory',
		'bg-success',
		'bg-warning',
		'bg-rose',
		'bg-metric-disk'
	] as const;

	const MAX_COLORED_PROJECTS = PROJECT_COLORS.length;
	const COLLAPSED_PROJECT_LIMIT = 8;
	const OVERHEAD_DISPLAY_THRESHOLD = 0.05;
	const nameCollator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

	let { environmentId, range }: Props = $props();

	let sortColumn = $state<SortColumn>('memory');
	let sortDirection = $state<SortDirection>('descending');
	let sortAnnouncement = $state('');
	let hoveredId = $state<string | null>(null);
	let showAll = $state(false);

	const uid = $props.id();
	const captionId = `${uid}-caption`;
	const sortableDescId = `${uid}-sortable`;

	const breakdownQuery = createQuery(() => projectMetricsBreakdownQuery(environmentId, range));
	const agentOutdated = $derived(isAgentOutdatedError(breakdownQuery.error));
	const breakdown = $derived(breakdownQuery.data);
	const canReadProjects = $derived(hasPermission('projects:read', environmentId));

	// Axis ticks read cleanly; small values keep enough decimals to stay distinct (0.25%).
	function formatPercent(value: number) {
		if (value <= 0) return '0%';
		if (Number.isInteger(value) || value >= 10) return `${value.toFixed(0)}%`;
		if (value < 1) return `${Number(value.toFixed(2))}%`;
		return `${value.toFixed(1)}%`;
	}

	const formatBytes = (value: number) => bytes.format(value, { decimalPlaces: 1 }) ?? '';

	// Assign a stable color slot by initial rank so CPU bar, memory bar, and table dots always agree.
	const projectColors = $derived.by(() => {
		const map = new SvelteMap<string, string>();
		const projects = breakdown?.projects ?? [];
		projects.forEach((item, index) => {
			map.set(
				item.projectId,
				index < MAX_COLORED_PROJECTS ? (PROJECT_COLORS[index] ?? 'bg-muted-foreground/60') : 'bg-muted-foreground/60'
			);
		});
		return map;
	});

	const sortedProjects = $derived.by(() => {
		const items = [...(breakdown?.projects ?? [])];
		const factor = sortDirection === 'ascending' ? 1 : -1;
		items.sort((a, b) => {
			switch (sortColumn) {
				case 'name':
					return factor * nameCollator.compare(a.projectName, b.projectName);
				case 'containers':
					return factor * (a.containers - b.containers) || nameCollator.compare(a.projectName, b.projectName);
				case 'cpu':
					return factor * (a.cpuPercent - b.cpuPercent) || nameCollator.compare(a.projectName, b.projectName);
				case 'memory':
					return factor * (a.memoryUsedBytes - b.memoryUsedBytes) || nameCollator.compare(a.projectName, b.projectName);
			}
		});
		return items;
	});

	const visibleProjects = $derived(showAll ? sortedProjects : sortedProjects.slice(0, COLLAPSED_PROJECT_LIMIT));
	const hasMoreProjects = $derived(sortedProjects.length > COLLAPSED_PROJECT_LIMIT);

	function columnLabel(column: SortColumn): string {
		switch (column) {
			case 'name':
				return m.project();
			case 'containers':
				return m.containers();
			case 'cpu':
				return m.cpu_usage();
			case 'memory':
				return m.memory_usage();
		}
	}

	function toggleSort(column: SortColumn) {
		if (sortColumn === column) {
			sortDirection = sortDirection === 'ascending' ? 'descending' : 'ascending';
		} else {
			sortColumn = column;
			sortDirection = column === 'name' ? 'ascending' : 'descending';
		}
		sortAnnouncement = m.metrics_projects_sort_status({
			column: columnLabel(sortColumn),
			direction: sortDirection,
			count: sortedProjects.length
		});
	}

	function buildBudget(
		projects: ProjectMetricsBreakdownItem[],
		metric: 'cpu' | 'memory',
		untrackedValue: number,
		overheadValue: number
	): { segments: BudgetSegment[]; scaleMax: number; availableShare: number } {
		const ordered = [...projects].sort((a, b) =>
			metric === 'cpu' ? b.cpuPercent - a.cpuPercent : b.memoryPercent - a.memoryPercent
		);
		const valueOf = (item: ProjectMetricsBreakdownItem) => (metric === 'cpu' ? item.cpuPercent : item.memoryPercent);
		const formatDetail = (share: number, bytesValue?: number) =>
			metric === 'memory' && bytesValue !== undefined
				? `${formatBytes(bytesValue)} (${formatPercent(share)})`
				: formatPercent(share);

		const segments: BudgetSegment[] = [];
		let otherProjectsShare = 0;
		let otherProjectsBytes = 0;

		ordered.forEach((item, index) => {
			const share = valueOf(item);
			if (share <= 0) return;
			if (index < MAX_COLORED_PROJECTS) {
				segments.push({
					key: item.projectId,
					label: item.projectName,
					share,
					detail: formatDetail(share, item.memoryUsedBytes),
					colorClass: projectColors.get(item.projectId) ?? 'bg-muted-foreground/60',
					interactive: true
				});
			} else {
				otherProjectsShare += share;
				otherProjectsBytes += item.memoryUsedBytes;
			}
		});

		if (otherProjectsShare > 0) {
			segments.push({
				key: 'other-projects',
				label: m.metrics_projects_other_projects(),
				share: otherProjectsShare,
				detail: formatDetail(otherProjectsShare, otherProjectsBytes),
				colorClass: 'bg-muted-foreground/60',
				interactive: false
			});
		}

		if (untrackedValue > 0) {
			segments.push({
				key: 'untracked',
				label: m.metrics_projects_other_containers(),
				share: untrackedValue,
				detail: formatDetail(untrackedValue, breakdown?.untracked?.memoryUsedBytes),
				colorClass: 'bg-muted-foreground/40',
				interactive: true
			});
		}

		if (overheadValue >= OVERHEAD_DISPLAY_THRESHOLD) {
			segments.push({
				key: 'host-overhead',
				label: m.metrics_projects_host_overhead(),
				share: overheadValue,
				detail: formatDetail(overheadValue, metric === 'memory' ? hostOverheadMem : undefined),
				colorClass: 'bg-muted-foreground/20',
				interactive: true
			});
		}

		const usedTotal = segments.reduce((sum, segment) => sum + segment.share, 0);
		const scaleMax = Math.max(100, usedTotal);
		return {
			segments,
			scaleMax,
			availableShare: Math.max(0, 100 - usedTotal)
		};
	}

	const containersCpu = $derived(
		(breakdown?.projects.reduce((sum, p) => sum + p.cpuPercent, 0) ?? 0) + (breakdown?.untracked?.cpuPercent ?? 0)
	);
	const containersMem = $derived(
		(breakdown?.projects.reduce((sum, p) => sum + p.memoryUsedBytes, 0) ?? 0) +
			(breakdown?.untracked?.memoryUsedBytes ?? 0)
	);
	const hostOverheadCpu = $derived(Math.max(0, (breakdown?.hostCpuPercent ?? 0) - containersCpu));
	const hostOverheadMem = $derived(Math.max(0, (breakdown?.hostMemoryUsedBytes ?? 0) - containersMem));
	const hostOverheadMemPercent = $derived(usagePercent(hostOverheadMem, breakdown?.hostMemoryTotalBytes ?? 0));

	const cpuBudget = $derived(
		buildBudget(breakdown?.projects ?? [], 'cpu', breakdown?.untracked?.cpuPercent ?? 0, hostOverheadCpu)
	);
	const memoryBudget = $derived(
		buildBudget(breakdown?.projects ?? [], 'memory', breakdown?.untracked?.memoryPercent ?? 0, hostOverheadMemPercent)
	);

	const showUntrackedRow = $derived(Boolean(breakdown?.untracked && breakdown.untracked.containers > 0));
	const showOverheadRow = $derived(hostOverheadCpu >= OVERHEAD_DISPLAY_THRESHOLD || hostOverheadMem > 0);
	const hasAnyData = $derived(Boolean(breakdown && (breakdown.projects.length > 0 || breakdown.untracked)));
</script>

{#snippet sortIcon(column: SortColumn)}
	{#if sortColumn === column}
		{#if sortDirection === 'ascending'}
			<ArrowUpIcon class="size-3.5 shrink-0 text-foreground" aria-hidden="true" />
		{:else}
			<ArrowDownIcon class="size-3.5 shrink-0 text-foreground" aria-hidden="true" />
		{/if}
	{:else}
		<ArrowsUpDownIcon class="size-3.5 shrink-0 text-muted-foreground/60" aria-hidden="true" />
	{/if}
{/snippet}

{#snippet budgetCard(
	title: string,
	Icon: typeof CpuIcon,
	summary: string,
	budget: { segments: BudgetSegment[]; scaleMax: number; availableShare: number }
)}
	<div class="space-y-2.5">
		<div class="flex items-baseline justify-between gap-3">
			<h4 class="flex items-center gap-2 text-sm font-medium">
				<Icon class="size-4 text-muted-foreground" />
				{title}
			</h4>
			<span class="text-xs text-muted-foreground tabular-nums">{summary}</span>
		</div>

		<div class="flex h-2.5 w-full gap-px overflow-hidden rounded-full bg-muted" aria-hidden="true">
			{#each budget.segments as segment (segment.key)}
				{const widthPercent = $derived((segment.share / budget.scaleMax) * 100)}
				{const dimmed = $derived(hoveredId !== null && hoveredId !== segment.key)}
				<span
					role="presentation"
					class={[
						'h-full w-(--bar-width) transition-opacity',
						segment.colorClass,
						dimmed ? 'opacity-30' : 'opacity-100',
						segment.interactive && 'cursor-pointer'
					]}
					style:--bar-width="{widthPercent}%"
					title="{segment.label}: {segment.detail}"
					onmouseenter={() => {
						if (segment.interactive) hoveredId = segment.key;
					}}
					onmouseleave={() => {
						if (hoveredId === segment.key) hoveredId = null;
					}}
				></span>
			{/each}
		</div>

		<ul class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
			{#each budget.segments as segment (segment.key)}
				{const dimmed = $derived(hoveredId !== null && hoveredId !== segment.key)}
				<li
					class={['inline-flex items-center gap-1.5 transition-opacity', dimmed ? 'opacity-40' : 'opacity-100']}
					onmouseenter={() => {
						if (segment.interactive) hoveredId = segment.key;
					}}
					onmouseleave={() => {
						if (hoveredId === segment.key) hoveredId = null;
					}}
				>
					<span class={['size-2 shrink-0 rounded-full', segment.colorClass]} aria-hidden="true"></span>
					<span class="max-w-36 truncate">{segment.label}</span>
					<span class="text-foreground tabular-nums">{formatPercent(segment.share)}</span>
				</li>
			{/each}
			{#if budget.availableShare >= OVERHEAD_DISPLAY_THRESHOLD}
				<li class="inline-flex items-center gap-1.5">
					<span class="size-2 shrink-0 rounded-full bg-muted ring-1 ring-border ring-inset" aria-hidden="true"></span>
					<span>{m.metrics_projects_available()}</span>
					<span class="tabular-nums">{formatPercent(budget.availableShare)}</span>
				</li>
			{/if}
		</ul>
	</div>
{/snippet}

<section class="space-y-4 border-t border-border/60 pt-6">
	<div class="space-y-0.5">
		<h3 class="flex items-center gap-2 text-sm font-medium">
			<ProjectsIcon class="size-4 text-muted-foreground" />
			{m.metrics_projects_budget_title()}
		</h3>
		<p class="text-xs text-muted-foreground">{m.metrics_projects_budget_description()}</p>
	</div>

	{#if agentOutdated}
		<Alert.Root variant="warning-subtle" size="sm" icon={UpdateIcon}>
			<Alert.Description>{m.metrics_projects_agent_outdated()}</Alert.Description>
		</Alert.Root>
	{:else if breakdownQuery.isError}
		<Alert.Root variant="warning-subtle" size="sm" icon={AlertIcon}>
			<Alert.Description>{extractApiErrorMessage(breakdownQuery.error)}</Alert.Description>
		</Alert.Root>
	{:else if !breakdown}
		<div class="grid gap-6 lg:grid-cols-2 lg:gap-x-8">
			<div class="space-y-2.5">
				<Skeleton class="h-4 w-32" />
				<Skeleton class="h-2.5 w-full" />
				<Skeleton class="h-3 w-3/4" />
			</div>
			<div class="space-y-2.5">
				<Skeleton class="h-4 w-32" />
				<Skeleton class="h-2.5 w-full" />
				<Skeleton class="h-3 w-3/4" />
			</div>
		</div>
		<Skeleton class="h-36 w-full" />
	{:else if !hasAnyData}
		<p class="rounded-lg border border-border/60 px-4 py-3 text-xs text-muted-foreground">
			{m.metrics_projects_empty()}
		</p>
	{:else}
		<div class="grid gap-6 lg:grid-cols-2 lg:gap-x-8">
			{@render budgetCard(m.metrics_projects_cpu_budget(), CpuIcon, formatPercent(breakdown.hostCpuPercent), cpuBudget)}
			{@render budgetCard(
				m.metrics_projects_memory_budget(),
				MemoryStickIcon,
				`${m.usage_of_total({
					used: formatBytes(breakdown.hostMemoryUsedBytes),
					total: formatBytes(breakdown.hostMemoryTotalBytes)
				})} · ${formatPercent(breakdown.hostMemoryPercent)}`,
				memoryBudget
			)}
		</div>

		<span class="sr-only" role="status">{sortAnnouncement}</span>
		<span id={sortableDescId} class="sr-only">{m.metrics_projects_sortable()}</span>

		<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
		<div
			tabindex="0"
			role="region"
			aria-labelledby={captionId}
			class="overflow-x-auto rounded-lg border border-border/60"
		>
			<table class="w-full min-w-xl border-collapse text-sm">
				<caption id={captionId} class="sr-only">
					{m.metrics_projects_budget_title()}
				</caption>
				<thead class="border-b border-border/60 bg-muted/40 text-xs font-medium text-muted-foreground">
					<tr>
						<th scope="col" aria-sort={sortColumn === 'name' ? sortDirection : undefined} class="p-0 text-left">
							<button
								type="button"
								aria-describedby={sortableDescId}
								onclick={() => toggleSort('name')}
								class="flex w-full items-center gap-1.5 px-3 py-2 text-left hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
							>
								<span>{m.project()}</span>
								{@render sortIcon('name')}
							</button>
						</th>
						<th
							scope="col"
							aria-sort={sortColumn === 'containers' ? sortDirection : undefined}
							class="w-28 p-0 text-right"
						>
							<button
								type="button"
								aria-describedby={sortableDescId}
								onclick={() => toggleSort('containers')}
								class="flex w-full items-center justify-end gap-1.5 px-3 py-2 hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
							>
								<span>{m.containers()}</span>
								{@render sortIcon('containers')}
							</button>
						</th>
						<th scope="col" aria-sort={sortColumn === 'cpu' ? sortDirection : undefined} class="w-48 p-0 text-right">
							<button
								type="button"
								aria-describedby={sortableDescId}
								onclick={() => toggleSort('cpu')}
								class="flex w-full items-center justify-end gap-1.5 px-3 py-2 hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
							>
								<span>{m.cpu_usage()}</span>
								{@render sortIcon('cpu')}
							</button>
						</th>
						<th scope="col" aria-sort={sortColumn === 'memory' ? sortDirection : undefined} class="w-56 p-0 text-right">
							<button
								type="button"
								aria-describedby={sortableDescId}
								onclick={() => toggleSort('memory')}
								class="flex w-full items-center justify-end gap-1.5 px-3 py-2 hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
							>
								<span>{m.memory_usage()}</span>
								{@render sortIcon('memory')}
							</button>
						</th>
					</tr>
				</thead>

				<tbody class="divide-y divide-border/50">
					{#each visibleProjects as item (item.projectId)}
						{const dotColor = $derived(projectColors.get(item.projectId) ?? 'bg-muted-foreground/60')}
						<tr
							class={['transition-colors hover:bg-muted/30', hoveredId === item.projectId && 'bg-muted/40']}
							onmouseenter={() => (hoveredId = item.projectId)}
							onmouseleave={() => {
								if (hoveredId === item.projectId) hoveredId = null;
							}}
						>
							<th scope="row" class="max-w-xs px-3 py-2.5 text-left font-medium">
								<div class="flex min-w-0 items-center gap-2">
									<span class={['size-2 shrink-0 rounded-full', dotColor]} aria-hidden="true"></span>
									{#if canReadProjects}
										<a
											href={environmentHref(
												`/projects/${encodeURIComponent(item.projectId)}?tab=metrics`,
												environmentId
											)}
											class="truncate hover:underline focus-visible:underline focus-visible:outline-none"
										>
											{item.projectName}
										</a>
									{:else}
										<span class="truncate">{item.projectName}</span>
									{/if}
								</div>
							</th>
							<td class="px-3 py-2.5 text-right text-muted-foreground tabular-nums">{item.containers}</td>
							<td class="px-3 py-2.5 text-right">
								<div class="space-y-1">
									<div class="flex items-baseline justify-end gap-2 tabular-nums">
										<span class="font-medium text-foreground">{formatPercent(item.cpuPercent)}</span>
										<span class="text-xs text-muted-foreground">
											{m.metrics_projects_peak({ value: formatPercent(item.peakCpuPercent) })}
										</span>
									</div>
									<div class="h-1.5 w-full overflow-hidden rounded-full bg-muted" aria-hidden="true">
										<div
											class="h-full w-(--bar-width) rounded-full bg-metric-cpu"
											style:--bar-width="{Math.min(100, Math.max(0, item.cpuPercent))}%"
										></div>
									</div>
								</div>
							</td>
							<td class="px-3 py-2.5 text-right">
								<div class="space-y-1">
									<div class="flex items-baseline justify-end gap-2 tabular-nums">
										<span class="font-medium text-foreground">{formatBytes(item.memoryUsedBytes)}</span>
										<span class="text-xs text-muted-foreground">{formatPercent(item.memoryPercent)}</span>
									</div>
									<div class="flex items-center justify-end gap-2">
										<span class="shrink-0 text-xs text-muted-foreground tabular-nums">
											{m.metrics_projects_peak({ value: formatBytes(item.peakMemoryUsedBytes) })}
										</span>
										<div class="h-1.5 w-20 shrink-0 overflow-hidden rounded-full bg-muted" aria-hidden="true">
											<div
												class="h-full w-(--bar-width) rounded-full bg-metric-memory"
												style:--bar-width="{Math.min(100, Math.max(0, item.memoryPercent))}%"
											></div>
										</div>
									</div>
								</div>
							</td>
						</tr>
					{/each}
				</tbody>

				{#if showUntrackedRow || showOverheadRow}
					<tfoot class="divide-y divide-border/50 border-t border-border/60 bg-muted/20 text-xs">
						{#if showUntrackedRow && breakdown.untracked}
							<tr
								class={['transition-colors hover:bg-muted/30', hoveredId === 'untracked' && 'bg-muted/40']}
								onmouseenter={() => (hoveredId = 'untracked')}
								onmouseleave={() => {
									if (hoveredId === 'untracked') hoveredId = null;
								}}
							>
								<th scope="row" class="px-3 py-2 text-left font-normal text-muted-foreground">
									<div class="flex items-center gap-2">
										<span class="size-2 shrink-0 rounded-full bg-muted-foreground/40" aria-hidden="true"></span>
										<span>{m.metrics_projects_other_containers()}</span>
									</div>
								</th>
								<td class="px-3 py-2 text-right text-muted-foreground tabular-nums">
									{breakdown.untracked.containers}
								</td>
								<td class="px-3 py-2 text-right text-muted-foreground tabular-nums">
									{formatPercent(breakdown.untracked.cpuPercent)}
									<span class="ml-1 opacity-80">
										{m.metrics_projects_peak({ value: formatPercent(breakdown.untracked.peakCpuPercent) })}
									</span>
								</td>
								<td class="px-3 py-2 text-right text-muted-foreground tabular-nums">
									{formatBytes(breakdown.untracked.memoryUsedBytes)}
									<span class="ml-1 opacity-80">{formatPercent(breakdown.untracked.memoryPercent)}</span>
								</td>
							</tr>
						{/if}
						{#if showOverheadRow}
							<tr
								class={['transition-colors hover:bg-muted/30', hoveredId === 'host-overhead' && 'bg-muted/40']}
								onmouseenter={() => (hoveredId = 'host-overhead')}
								onmouseleave={() => {
									if (hoveredId === 'host-overhead') hoveredId = null;
								}}
							>
								<th scope="row" class="px-3 py-2 text-left font-normal text-muted-foreground">
									<div class="flex items-center gap-2">
										<span class="size-2 shrink-0 rounded-full bg-muted-foreground/20" aria-hidden="true"></span>
										<span>{m.metrics_projects_host_overhead()}</span>
									</div>
								</th>
								<td class="px-3 py-2 text-right text-muted-foreground">—</td>
								<td class="px-3 py-2 text-right text-muted-foreground tabular-nums">
									{formatPercent(hostOverheadCpu)}
								</td>
								<td class="px-3 py-2 text-right text-muted-foreground tabular-nums">
									{formatBytes(hostOverheadMem)}
									<span class="ml-1 opacity-80">{formatPercent(hostOverheadMemPercent)}</span>
								</td>
							</tr>
						{/if}
					</tfoot>
				{/if}
			</table>
		</div>

		{#if hasMoreProjects}
			<div class="flex justify-center">
				<button
					type="button"
					onclick={() => (showAll = !showAll)}
					class="text-xs font-medium text-muted-foreground hover:text-foreground focus-visible:underline focus-visible:outline-none"
				>
					{showAll ? m.metrics_projects_show_fewer() : m.metrics_projects_show_all({ count: sortedProjects.length })}
				</button>
			</div>
		{/if}
	{/if}
</section>
