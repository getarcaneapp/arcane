<script lang="ts">
	import { onMount, type Snippet } from 'svelte';

	import * as Alert from '#lib/components/ui/alert/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { DatabaseDiagnostics, DatabaseInfo, DatabasePool } from '#lib/types/system.js';
	import { bytes } from '#lib/utils/formatting.js';
	import { createDatabaseDiagnosticsWebSocket } from '#lib/utils/ws.js';

	type StatusRow = { label: string; value: string | number };

	let { statusList }: { statusList: Snippet<[StatusRow[]]> } = $props();

	let diagnostics = $state.raw<DatabaseDiagnostics | null>(null);
	let disconnected = $state(false);
	const error = $derived(diagnostics?.error ?? (!diagnostics && disconnected ? m.disconnected() : undefined));
	const isPostgres = $derived(diagnostics?.provider === 'postgres');

	const poolLabels: Record<DatabasePool['name'], string> = {
		read: m.containers_block_io_read(),
		write: m.containers_block_io_write(),
		shared: m.diagnostics_database_pool_shared()
	};

	const summaryRows = $derived.by((): StatusRow[] => {
		if (!diagnostics) return [];
		const totalBytes = diagnostics.databases.reduce((sum, db) => sum + db.sizeBytes + db.walBytes, 0);
		const rows: StatusRow[] = [
			{ label: m.engine(), value: `${isPostgres ? 'PostgreSQL' : 'SQLite'} ${diagnostics.version}` },
			{ label: m.diagnostics_database_schema_version(), value: diagnostics.schemaVersion },
			{ label: m.diagnostics_database_total_size(), value: bytes.format(totalBytes) ?? '' }
		];
		if (isPostgres) {
			rows.push(
				{
					label: m.diagnostics_database_cache_hit_ratio(),
					value: `${(diagnostics.cacheHitRatio * 100).toFixed(1)}%`
				},
				{
					label: m.diagnostics_database_server_connections(),
					value: `${diagnostics.serverConnections} / ${diagnostics.maxServerConnections}`
				}
			);
		}
		return rows;
	});

	function databaseRows(db: DatabaseInfo): StatusRow[] {
		const rows: StatusRow[] = [
			{ label: m.common_size(), value: bytes.format(db.sizeBytes) ?? '' },
			{ label: m.diagnostics_database_tables(), value: db.tables.length }
		];
		if (!isPostgres) {
			rows.push(
				{ label: m.diagnostics_database_wal(), value: bytes.format(db.walBytes) ?? '' },
				{ label: m.diagnostics_database_journal_mode(), value: db.journalMode?.toUpperCase() ?? '' }
			);
		}
		return rows;
	}

	function sizeSegments(db: DatabaseInfo) {
		const data = db.tables.reduce((sum, table) => sum + table.dataBytes, 0);
		const indexes = db.tables.reduce((sum, table) => sum + table.indexBytes, 0);
		const system = Math.max(0, db.sizeBytes - data - indexes - db.freeBytes);
		const segments = [
			{ label: m.diagnostics_database_tables(), size: data, color: 'bg-primary' },
			{ label: m.diagnostics_database_indexes(), size: indexes, color: 'bg-primary/40' },
			{ label: m.system(), size: system, color: 'bg-muted-foreground/40' }
		];
		if (!isPostgres) {
			segments.push({ label: m.reclaimable(), size: db.freeBytes, color: 'bg-warning/70' });
		}
		return segments;
	}

	onMount(() => {
		const ws = createDatabaseDiagnosticsWebSocket({
			onMessage: (data) => (diagnostics = data),
			onOpen: () => (disconnected = false),
			onClose: () => (disconnected = true)
		});
		ws.connect();
		return () => ws.close();
	});
</script>

<div class="space-y-8">
	{#if error}
		<Alert.Root variant="destructive">
			<Alert.Title>{m.common_unavailable()}</Alert.Title>
			<Alert.Description>{error}</Alert.Description>
		</Alert.Root>
	{:else if diagnostics}
		<section class="space-y-4">
			<div class="flex flex-wrap items-center gap-2">
				<h3 class="text-sm font-semibold">{m.common_overview()}</h3>
				{#if disconnected}
					<span class="text-xs text-warning">{m.disconnected()}</span>
				{/if}
			</div>
			<div class="grid grid-cols-1 items-start gap-10 lg:grid-cols-2">
				{@render statusList(summaryRows)}
				<div class="overflow-x-auto">
					<Table.Root>
						<Table.Header>
							<Table.Row variant="static">
								<Table.Head>{m.diagnostics_database_pool()}</Table.Head>
								<Table.Head>{m.diagnostics_database_open_connections()}</Table.Head>
								<Table.Head>{m.common_in_use()}</Table.Head>
								<Table.Head>{m.idle()}</Table.Head>
								<Table.Head>{m.diagnostics_database_waits()}</Table.Head>
								<Table.Head>{m.diagnostics_database_wait_time()}</Table.Head>
							</Table.Row>
						</Table.Header>
						<Table.Body>
							{#each diagnostics.pools as pool (pool.name)}
								<Table.Row variant="static">
									<Table.Cell>{poolLabels[pool.name]}</Table.Cell>
									<Table.Cell><span class="tabular-nums">{pool.open} / {pool.maxOpen}</span></Table.Cell>
									<Table.Cell><span class="tabular-nums">{pool.inUse}</span></Table.Cell>
									<Table.Cell><span class="tabular-nums">{pool.idle}</span></Table.Cell>
									<Table.Cell><span class="tabular-nums">{pool.waitCount.toLocaleString()}</span></Table.Cell>
									<Table.Cell>
										<span class="tabular-nums">{(pool.waitDurationNs / 1e6).toFixed(1)} ms</span>
									</Table.Cell>
								</Table.Row>
							{/each}
						</Table.Body>
					</Table.Root>
				</div>
			</div>
		</section>

		{#each diagnostics.databases as db (db.name)}
			{const segments = $derived(sizeSegments(db))}
			<section class="space-y-4 border-t border-border/50 pt-8">
				<h3 class="font-mono text-sm font-semibold break-all">{db.name}</h3>
				<div class="grid grid-cols-1 items-start gap-10 lg:grid-cols-2">
					{@render statusList(databaseRows(db))}
					<div class="space-y-3">
						<div class="flex h-2 overflow-hidden rounded-full bg-muted/40">
							{#each segments as segment (segment.label)}
								<div
									class="w-(--seg) {segment.color}"
									style:--seg="{db.sizeBytes ? (segment.size / db.sizeBytes) * 100 : 0}%"
									title={segment.label}
								></div>
							{/each}
						</div>
						<div class="flex flex-wrap gap-x-4 gap-y-1 text-2xs text-muted-foreground">
							{#each segments as segment (segment.label)}
								<span>
									<span class="mr-1 inline-block size-2 rounded-full {segment.color}"></span>
									{segment.label}
									{bytes.format(segment.size)}
								</span>
							{/each}
						</div>
					</div>
				</div>
				<div class="overflow-x-auto">
					<Table.Root>
						<Table.Header>
							<Table.Row variant="static">
								<Table.Head>{m.common_name()}</Table.Head>
								<Table.Head>{m.diagnostics_database_rows()}</Table.Head>
								{#if isPostgres}
									<Table.Head>{m.diagnostics_database_dead_rows()}</Table.Head>
								{/if}
								<Table.Head>{m.diagnostics_database_indexes()}</Table.Head>
								<Table.Head>{m.diagnostics_database_table_size()}</Table.Head>
								<Table.Head>{m.diagnostics_database_index_size()}</Table.Head>
								<Table.Head>{m.diagnostics_database_total_size()}</Table.Head>
							</Table.Row>
						</Table.Header>
						<Table.Body>
							{#each db.tables as table (table.name)}
								<Table.Row variant="static">
									<Table.Cell><span class="font-mono text-xs">{table.name}</span></Table.Cell>
									<Table.Cell><span class="tabular-nums">{table.rows.toLocaleString()}</span></Table.Cell>
									{#if isPostgres}
										<Table.Cell><span class="tabular-nums">{table.deadRows.toLocaleString()}</span></Table.Cell>
									{/if}
									<Table.Cell><span class="tabular-nums">{table.indexes}</span></Table.Cell>
									<Table.Cell><span class="tabular-nums">{bytes.format(table.dataBytes)}</span></Table.Cell>
									<Table.Cell><span class="tabular-nums">{bytes.format(table.indexBytes)}</span></Table.Cell>
									<Table.Cell>
										<span class="font-semibold tabular-nums">{bytes.format(table.dataBytes + table.indexBytes)}</span>
									</Table.Cell>
								</Table.Row>
							{/each}
						</Table.Body>
					</Table.Root>
				</div>
			</section>
		{/each}
	{:else}
		<p class="py-8 text-sm text-muted-foreground">{m.diagnostics_status_connecting()}</p>
	{/if}
</div>
