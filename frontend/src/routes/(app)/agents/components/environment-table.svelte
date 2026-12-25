<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { onDestroy, untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import ArcaneTable from '#lib/components/arcane-table/arcane-table.svelte';
	import type { FilterOption, TableViewMode } from '#lib/components/arcane-table/arcane-table.types.svelte.js';
	import type { ColumnSpec, MobileFieldVisibility, BulkAction } from '#lib/components/arcane-table/index.js';
	import { UniversalMobileCard } from '#lib/components/arcane-table/index.js';
	import RowActionsMenu from '#lib/components/arcane-table/row-actions-menu.svelte';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import UpdateCenterDialog from '#lib/components/dialogs/update-center-dialog.svelte';
	import { formatTemperature } from '#lib/components/metric-ring.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { useEasyJoinCandidates } from '#lib/hooks/use-easy-join-candidates.svelte.js';
	import {
		EyeOnIcon,
		TrashIcon,
		EnvironmentsIcon,
		InspectIcon,
		StatsIcon,
		EyeOffIcon,
		TestIcon,
		ThermometerIcon,
		ConnectionIcon
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { environmentManagementService } from '#lib/services/env-mgmt-service.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import type { Paginated } from '#lib/types/base.js';
	import type { Environment } from '#lib/types/environment.js';
	import { GLOBAL_SCOPE } from '#lib/types/role.js';
	import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';
	import type { VersionInfo } from '#lib/types/version.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { getEnvironmentStatusVariant, isEnvironmentOnline, resolveEnvironmentStatus } from '#lib/utils/docker.js';
	import { bytes, capitalizeFirstLetter } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import { DashboardLiveStats } from '../../dashboard/live-stats.svelte';
	import {
		getCpuMetric,
		getDiskMetric,
		getMemoryMetric,
		getTemperatureDetails,
		getTemperatureMetric
	} from '../../dashboard/overview.helpers';
	import EasyJoinDialog from '../../swarm/cluster/components/easy-join-dialog.svelte';
	import EnvironmentUpgradeMenuItem from './environment-upgrade-menu-item.svelte';
	import EnvironmentUsageCell from './environment-usage-cell.svelte';
	import EnvironmentVersionCell from './environment-version-cell.svelte';

	let {
		environments,
		selectedIds = $bindable(),
		requestOptions = $bindable(),
		onRetry,
		onDeleteSelected,
		bulkDeleteLoading = false
	}: {
		environments: Paginated<Environment>;
		selectedIds: string[];
		requestOptions: SearchPaginationSortRequest;
		onRetry: () => Promise<unknown>;
		onDeleteSelected: (ids: string[]) => void;
		bulkDeleteLoading?: boolean;
	} = $props();

	const queryClient = useQueryClient();
	const isLoading = $state({ removing: false, testing: false, upgrading: false, toggling: false });
	let showUpgradeDialog = $state(false);
	let selectedEnvironmentForUpgrade = $state.raw<Environment | null>(null);
	let selectedVersionInfoForUpgrade = $state.raw<VersionInfo | null>(null);
	let easyJoinDialogOpen = $state(false);
	let easyJoinSession = $state(0);
	let easyJoinTarget = $state.raw<Environment | null>(null);
	const easyJoinCandidates = useEasyJoinCandidates();

	// Same live stats stream and states as the dashboard environments table.
	const liveStats = new DashboardLiveStats();
	$effect(() => {
		const rows = environments.data;
		untrack(() => liveStats.sync(rows));
	});
	onDestroy(() => liveStats.destroy());

	const canInstallUpdates = $derived(hasPermission('environments:update', GLOBAL_SCOPE));

	const environmentTypeFilters: FilterOption[] = [
		{ value: 'agent', label: m.environments_agent_label(), icon: EnvironmentsIcon },
		{ value: 'websocket', label: m.environments_agent_websocket_label(), icon: EnvironmentsIcon },
		{ value: 'grpc', label: m.environments_agent_grpc_label(), icon: EnvironmentsIcon }
	];

	function resolveEnvironmentTransport(item: Environment): 'grpc' | 'websocket' | undefined {
		// Fall back to the last transport so disconnected agents still show one.
		return (item.connected ? item.agentTransport : undefined) ?? item.lastAgentTransport;
	}

	function getEnvironmentTypeLabel(item: Environment): string {
		if (item.id === '0') return m.local();
		const transport = resolveEnvironmentTransport(item);
		if (!transport) return m.environments_agent_label();
		if (transport === 'websocket') return m.environments_agent_websocket_label();
		return m.environments_agent_grpc_label();
	}

	function getEnvironmentTypeVariant(item: Environment): 'gray' | 'purple' | 'blue' {
		const transport = resolveEnvironmentTransport(item);
		if (item.id === '0' || !transport) return 'gray';
		return transport === 'websocket' ? 'purple' : 'blue';
	}

	function canEasyJoin(item: Environment): boolean {
		return item.id !== '0' && item.enabled && isEnvironmentOnline(item) && easyJoinCandidates.isCandidate(item.id);
	}

	function openEasyJoin(item: Environment) {
		easyJoinSession += 1;
		easyJoinTarget = item;
		easyJoinDialogOpen = true;
	}

	async function handleDeleteOne(id: string, hostname: string) {
		openConfirmDialog({
			title: m.common_delete_title({ resource: m.resource_environment() }),
			message: m.environments_delete_message({ name: hostname }),
			confirm: {
				label: m.common_delete(),
				destructive: true,
				action: async () => {
					isLoading.removing = true;
					const result = await tryCatch(environmentManagementService.delete(id));
					await handleApiResultWithCallbacks({
						result,
						message: m.environments_delete_failed({ name: hostname }),
						setLoadingState: () => {},
						onSuccess: async () => {
							toast.success(m.common_delete_success({ resource: `${m.resource_environment()} "${hostname}"` }));
							await environmentStore.initialize(
								environmentStore.available.filter((environment) => environment.id !== id)
							);
							await queryClient.invalidateQueries({ queryKey: queryKeys.environments.all });
						}
					});
					isLoading.removing = false;
				}
			}
		});
	}

	async function handleTest(id: string) {
		isLoading.testing = true;
		const result = await tryCatch(environmentManagementService.testConnection(id));
		await handleApiResultWithCallbacks({
			result,
			message: m.environments_test_connection_failed(),
			setLoadingState: () => {},
			onSuccess: async (resp) => {
				const status = (resp as { status: string; message?: string }).status;
				if (status === 'online') toast.success(m.environments_test_connection_success());
				else toast.error(m.environments_test_connection_error());
				await queryClient.invalidateQueries({ queryKey: queryKeys.environments.all });
			}
		});
		isLoading.testing = false;
	}

	function handleUpgradeSelected(environment: Environment, versionInfo: VersionInfo) {
		selectedEnvironmentForUpgrade = environment;
		selectedVersionInfoForUpgrade = versionInfo;
		showUpgradeDialog = true;
	}

	async function handleToggleEnabled(environment: Environment) {
		const newEnabled = !environment.enabled;
		isLoading.toggling = true;

		const result = await tryCatch(environmentManagementService.update(environment.id, { enabled: newEnabled }));

		await handleApiResultWithCallbacks({
			result,
			message: m.common_update_failed({ resource: m.resource_environment() }),
			setLoadingState: () => {},
			onSuccess: async (updated) => {
				toast.success(
					m.common_update_success({
						resource: `${m.resource_environment()} "${environment.name}"`
					})
				);
				await environmentStore.initialize(
					environmentStore.available.map((available) => (available.id === updated.id ? updated : available))
				);
				await queryClient.invalidateQueries({ queryKey: queryKeys.environments.all });
			}
		});

		isLoading.toggling = false;
	}

	const columns = [
		{ accessorKey: 'id', title: m.common_id(), hidden: true },
		{
			id: 'name',
			title: m.common_name(),
			sortable: true,
			accessorFn: (row) => row.name,
			cell: EnvironmentCell
		},
		// Usage sits next to the name so it stays visible when narrow screens scroll the table.
		{
			id: 'temperature',
			title: m.temperature(),
			accessorFn: (row) => row,
			align: 'center',
			card: 'meter',
			cell: TemperatureCell
		},
		{ id: 'cpu', title: m.cpu_usage(), accessorFn: (row) => row, align: 'center', card: 'meter', cell: CPUCell },
		{
			id: 'memory',
			title: m.memory_usage(),
			accessorFn: (row) => row,
			align: 'center',
			card: 'meter',
			cell: MemoryCell
		},
		{
			id: 'disk',
			title: m.dashboard_meter_disk(),
			accessorFn: (row) => row,
			align: 'center',
			card: 'meter',
			cell: DiskCell
		},
		{
			accessorKey: 'status',
			title: m.common_status(),
			sortable: true,
			cell: StatusCell
		},
		{
			id: 'type',
			title: m.common_type(),
			accessorFn: (row) => row,
			filterOptions: environmentTypeFilters,
			cell: TypeCell
		},
		{
			accessorKey: 'enabled',
			title: m.common_enabled(),
			sortable: true,
			cell: EnabledCell
		},
		{
			id: 'version',
			title: m.common_version(),
			accessorFn: (row) => row,
			cell: VersionCell
		},
		{ id: 'load', title: m.load_average(), accessorFn: (row) => row, cell: LoadCell, hidden: true },
		{ id: 'network', title: m.resource_network_cap(), accessorFn: (row) => row, cell: NetworkCell, hidden: true }
	] satisfies ColumnSpec<Environment>[];

	const mobileFields = [
		{ id: 'id', label: m.common_id(), defaultVisible: false },
		{ id: 'status', label: m.common_status(), defaultVisible: true },
		{ id: 'type', label: m.common_type(), defaultVisible: true },
		{ id: 'enabled', label: m.common_enabled(), defaultVisible: true },
		{ id: 'apiUrl', label: m.environments_api_url(), defaultVisible: true },
		{ id: 'hostStats', label: m.host_usage(), defaultVisible: true }
	];

	function formatPercent(value: number | null): string {
		return value === null ? '—' : `${value.toFixed(1)}%`;
	}

	function formatRate(value: number): string {
		return m.bytes_per_second({ value: bytes.format(value, { decimalPlaces: 1 }) ?? '' });
	}

	const bulkActions = $derived.by<BulkAction[]>(() => [
		{
			id: 'remove',
			label: m.common_remove_selected_count({ count: selectedIds?.length ?? 0 }),
			action: 'remove',
			onclick: onDeleteSelected,
			loading: bulkDeleteLoading,
			disabled: bulkDeleteLoading || isLoading.removing,
			icon: TrashIcon
		}
	]);

	let mobileFieldVisibility = $state.raw<Record<string, boolean>>({});

	const statusDotClass: Record<string, string> = {
		online: 'bg-success',
		pending: 'bg-warning'
	};
</script>

{#snippet EnvironmentCell({ item }: { item: Environment })}
	{const statusValue = $derived(resolveEnvironmentStatus(item))}
	<div class="flex items-center gap-3">
		<div class="relative">
			<div class="flex size-8 items-center justify-center rounded-lg bg-muted">
				<EnvironmentsIcon class="size-4 text-muted-foreground" />
			</div>
			<div
				class={[
					'absolute -top-1 -right-1 size-3 rounded-full border-2 border-background',
					statusDotClass[statusValue] ?? 'bg-destructive'
				]}
			></div>
		</div>
		<div class="flex flex-col gap-0.5 leading-tight">
			<button
				type="button"
				class="h-auto min-h-0 cursor-pointer p-0 text-left text-sm leading-tight font-medium text-foreground hover:underline"
				onclick={() => goto(resolve('/(app)/agents/[id]', { id: item.id }))}
			>
				{item.name}
			</button>
			<!-- Long manager URLs truncate so they do not widen every row. -->
			<span class="max-w-64 truncate font-mono text-xs leading-tight text-muted-foreground" title={item.apiUrl}>
				{item.apiUrl}
			</span>
		</div>
	</div>
{/snippet}

{#snippet StatusCell({ value }: { value: unknown })}
	{const statusValue = $derived(String(value))}
	{const variant = $derived(getEnvironmentStatusVariant(statusValue as Environment['status']))}
	<Badge {variant} minWidth="20">{capitalizeFirstLetter(statusValue) || m.common_unknown()}</Badge>
{/snippet}

{#snippet TypeCell({ value }: { value: unknown })}
	{const env = $derived(value as Environment)}
	<Badge variant={getEnvironmentTypeVariant(env)} minWidth="20">{getEnvironmentTypeLabel(env)}</Badge>
{/snippet}

{#snippet VersionCell({ item }: { item: Environment })}
	<EnvironmentVersionCell environment={item} isOnline={isEnvironmentOnline(item)} />
{/snippet}

{#snippet TemperatureCell({ item, view }: { item: Environment; view: TableViewMode })}
	{const stats = $derived(liveStats.get(item.id)?.stats ?? null)}
	<EnvironmentUsageCell
		percent={getTemperatureMetric(stats)}
		status={liveStats.status(item)}
		variant="temperature"
		title={m.temperature()}
		{view}
		details={getTemperatureDetails(stats)?.split('\n')}
	/>
{/snippet}

{#snippet CPUCell({ item, view }: { item: Environment; view: TableViewMode })}
	<EnvironmentUsageCell
		percent={getCpuMetric(liveStats.get(item.id)?.stats ?? null)}
		status={liveStats.status(item)}
		variant="cpu"
		title={m.cpu_usage()}
		{view}
	/>
{/snippet}

{#snippet MemoryCell({ item, view }: { item: Environment; view: TableViewMode })}
	{const stats = $derived(liveStats.get(item.id)?.stats ?? null)}
	<EnvironmentUsageCell
		percent={getMemoryMetric(stats)}
		status={liveStats.status(item)}
		variant="memory"
		title={m.memory_usage()}
		{view}
		usedBytes={stats?.memoryUsage}
		totalBytes={stats?.memoryTotal}
	/>
{/snippet}

{#snippet DiskCell({ item, view }: { item: Environment; view: TableViewMode })}
	{const stats = $derived(liveStats.get(item.id)?.stats ?? null)}
	<EnvironmentUsageCell
		percent={getDiskMetric(stats)}
		status={liveStats.status(item)}
		variant="disk"
		title={m.dashboard_meter_disk()}
		{view}
		usedBytes={stats?.diskUsage}
		totalBytes={stats?.diskTotal}
		disks={stats?.disks}
	/>
{/snippet}

{#snippet NoHostStats()}
	<span class="text-sm text-muted-foreground" title={m.host_stats_unavailable()}>—</span>
	<span class="sr-only">{m.host_stats_unavailable()}</span>
{/snippet}

{#snippet LoadCell({ item }: { item: Environment })}
	{const stats = $derived(liveStats.get(item.id)?.stats)}
	{const stale = $derived(liveStats.status(item) === 'stale')}
	{const load1 = $derived(stats?.loadAverage1)}
	{const load5 = $derived(stats?.loadAverage5)}
	{const load15 = $derived(stats?.loadAverage15)}
	{#if load1 !== undefined && load5 !== undefined && load15 !== undefined}
		<span
			class={['text-sm whitespace-nowrap tabular-nums', stale && 'opacity-60']}
			title={stale ? m.stats_stale() : undefined}
		>
			<span class="text-muted-foreground">{m.load_average_1m()}</span>
			{load1.toFixed(2)}
			<span class="ml-1.5 text-muted-foreground">{m.load_average_5m()}</span>
			{load5.toFixed(2)}
			<span class="ml-1.5 text-muted-foreground">{m.load_average_15m()}</span>
			{load15.toFixed(2)}
		</span>
	{:else}
		{@render NoHostStats()}
	{/if}
{/snippet}

{#snippet NetworkCell({ item }: { item: Environment })}
	{const rate = $derived(liveStats.get(item.id)?.networkRate)}
	{const stale = $derived(liveStats.status(item) === 'stale')}
	{#if rate}
		<span
			class={['flex flex-col text-xs whitespace-nowrap tabular-nums', stale && 'opacity-60']}
			title={stale ? m.stats_stale() : undefined}
		>
			<span><span class="text-muted-foreground">↓</span> {formatRate(rate.rx)}</span>
			<span><span class="text-muted-foreground">↑</span> {formatRate(rate.tx)}</span>
		</span>
	{:else}
		{@render NoHostStats()}
	{/if}
{/snippet}

{#snippet EnabledCell({ value }: { value: unknown })}
	<Badge variant={value ? 'green' : 'red'} minWidth="20">{value ? m.common_enabled() : m.common_disabled()}</Badge>
{/snippet}

{#snippet EnvironmentMobileCardSnippet({
	item,
	mobileFieldVisibility
}: {
	item: Environment;
	mobileFieldVisibility: MobileFieldVisibility;
})}
	<UniversalMobileCard
		{item}
		icon={{ component: StatsIcon, variant: 'emerald' }}
		title={(item: Environment) => item.name || item.id}
		subtitle={(item: Environment) => ((mobileFieldVisibility['id'] ?? true) ? item.id : null)}
		badges={[{ variant: 'green', text: m.resource_environment_cap() }]}
		fields={[
			{
				label: m.common_status(),
				getValue: (item: Environment) => capitalizeFirstLetter(resolveEnvironmentStatus(item)),
				icon: StatsIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['status'] ?? true
			},
			{
				label: m.common_type(),
				getValue: (item: Environment) => getEnvironmentTypeLabel(item),
				icon: StatsIcon,
				iconVariant: 'gray' as const,
				show: mobileFieldVisibility['type'] ?? true
			},
			{
				label: m.environments_api_url(),
				getValue: (item: Environment) => item.apiUrl,
				icon: StatsIcon,
				iconVariant: 'gray' as const,
				show: (mobileFieldVisibility['apiUrl'] ?? true) && !!item.apiUrl
			},
			{
				label: m.temperature(),
				getValue: (item: Environment) => {
					const temp = getTemperatureMetric(liveStats.get(item.id)?.stats ?? null);
					return temp !== null ? formatTemperature(temp) : '—';
				},
				icon: ThermometerIcon,
				iconVariant: 'emerald' as const,
				show:
					(mobileFieldVisibility['hostStats'] ?? true) &&
					getTemperatureMetric(liveStats.get(item.id)?.stats ?? null) !== null
			},
			{
				// A dropped stream keeps its last readings, so the label says they stopped updating.
				label: liveStats.status(item) === 'stale' ? m.stats_stale() : m.host_usage(),
				getValue: (item: Environment) => {
					const stats = liveStats.get(item.id)?.stats ?? null;
					return m.host_usage_summary({
						cpu: formatPercent(getCpuMetric(stats)),
						memory: formatPercent(getMemoryMetric(stats)),
						disk: formatPercent(getDiskMetric(stats))
					});
				},
				icon: StatsIcon,
				iconVariant: 'gray' as const,
				show: (mobileFieldVisibility['hostStats'] ?? true) && !!liveStats.get(item.id)?.stats
			}
		]}
		rowActions={RowActions}
		href={(item: Environment) => resolve('/(app)/agents/[id]', { id: item.id })}
	/>
{/snippet}

{#snippet RowActions({ item }: { item: Environment })}
	<RowActionsMenu name={item.name || item.id}>
		<DropdownMenu.Item onclick={() => goto(resolve('/(app)/agents/[id]', { id: item.id }))}>
			<InspectIcon class="size-4" />
			{m.common_view_details()}
		</DropdownMenu.Item>

		{#if canEasyJoin(item)}
			<DropdownMenu.Item onclick={() => openEasyJoin(item)}>
				<ConnectionIcon class="size-4" />
				{m.swarm_easy_join_action()}
			</DropdownMenu.Item>
		{/if}

		<DropdownMenu.Item onclick={() => handleTest(item.id)} disabled={isLoading.testing}>
			<TestIcon class="size-4" />
			{m.test_connection()}
		</DropdownMenu.Item>

		{#if item.id !== '0'}
			<DropdownMenu.Separator />

			<EnvironmentUpgradeMenuItem
				environment={item}
				isOnline={isEnvironmentOnline(item)}
				disabled={isLoading.upgrading}
				isUpgradingThis={isLoading.upgrading && selectedEnvironmentForUpgrade?.id === item.id}
				onSelect={handleUpgradeSelected}
			/>

			<DropdownMenu.Item onclick={() => handleToggleEnabled(item)} disabled={isLoading.toggling}>
				{#if item.enabled}
					<EyeOffIcon class="size-4" />
					{m.common_disable()}
				{:else}
					<EyeOnIcon class="size-4" />
					{m.common_enable()}
				{/if}
			</DropdownMenu.Item>

			<DropdownMenu.Separator />

			<DropdownMenu.Item
				variant="destructive"
				onclick={() => handleDeleteOne(item.id, item.name)}
				disabled={isLoading.removing}
			>
				<TrashIcon class="size-4" />
				{m.common_delete()}
			</DropdownMenu.Item>
		{/if}
	</RowActionsMenu>
{/snippet}

<ArcaneTable
	persistKey="arcane-environments-table"
	items={environments}
	bind:requestOptions
	bind:selectedIds
	bind:mobileFieldVisibility
	{bulkActions}
	{onRetry}
	{columns}
	{mobileFields}
	rowActions={RowActions}
	mobileCard={EnvironmentMobileCardSnippet}
/>

<UpdateCenterDialog
	bind:open={showUpgradeDialog}
	onFinished={async () => {
		await queryClient.invalidateQueries({ queryKey: queryKeys.environments.all });
	}}
	versionInformation={selectedVersionInfoForUpgrade ?? undefined}
	canInstall={canInstallUpdates}
	environmentName={selectedEnvironmentForUpgrade?.name}
	environmentId={selectedEnvironmentForUpgrade?.id}
	bind:upgrading={isLoading.upgrading}
/>

{#key `${easyJoinSession}:${easyJoinTarget ? easyJoinCandidates.managerFor(easyJoinTarget.id) : ''}`}
	<EasyJoinDialog
		bind:open={easyJoinDialogOpen}
		managerEnvironmentId={easyJoinTarget ? easyJoinCandidates.managerFor(easyJoinTarget.id) : undefined}
		targetEnvironmentId={easyJoinTarget?.id}
		onComplete={easyJoinCandidates.refresh}
	/>
{/key}
