<script lang="ts">
	import { resolve } from '$app/paths';

	import * as StatStrip from '#lib/components/stat-strip/index.js';
	import * as Card from '#lib/components/ui/card/index.js';
	import {
		AlertIcon,
		ArrowDownIcon,
		ArrowUpIcon,
		EnvironmentsIcon,
		ShieldAlertIcon,
		TrashIcon,
		UpdateIcon
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { BuiltinDashboardWidgetType } from '#lib/types/ui/user.js';
	import type { EnvironmentFailure } from '#lib/utils/environments.js';
	import { bytes } from '#lib/utils/formatting.js';

	let {
		id,
		healthy,
		attention,
		updates,
		risk,
		reclaimable
	}: {
		id: Extract<BuiltinDashboardWidgetType, 'healthy' | 'attentionCount' | 'updates' | 'risk' | 'reclaimableTotal'>;
		healthy: { online: number; total: number; offlineNames: string[] };
		attention: { count: number; critical: number; loading: boolean };
		updates: { pending: number; upToDate: number; checking: boolean };
		risk: { score: number | null; delta?: number; knownExploited: number; loading: boolean };
		reclaimable: {
			bytes: number | null;
			environments: number;
			loading: boolean;
			failedEnvironments?: EnvironmentFailure[];
		};
	} = $props();

	const updatesContext = $derived.by(() => {
		if (updates.checking) return m.dashboard_updates_checking();
		return updates.pending === 0 ? m.dashboard_updates_up_to_date() : m.dashboard_updates_available_label();
	});
</script>

<Card.Root class="h-full min-w-0">
	<dl class="flex h-full w-full items-start justify-center px-1 py-3 sm:px-3 lg:px-5">
		{#if id === 'healthy'}
			<StatStrip.Item
				label={m.online_environments()}
				value={`${healthy.online}/${healthy.total}`}
				icon={EnvironmentsIcon}
				segments={[
					{ value: healthy.online, tone: 'success' },
					{ value: healthy.total - healthy.online, tone: 'muted' }
				]}
			>
				<span class="line-clamp-1">
					{healthy.offlineNames.length > 0 ? healthy.offlineNames.join(', ') : m.all_online()}
				</span>
			</StatStrip.Item>
		{:else if id === 'attentionCount'}
			<StatStrip.Item
				label={m.needs_attention()}
				value={attention.count}
				icon={AlertIcon}
				loading={attention.loading}
				segments={[
					{ value: attention.critical, tone: 'destructive' },
					{ value: attention.count - attention.critical, tone: 'warning' }
				]}
			>
				{m.count_critical({ count: attention.critical })}
			</StatStrip.Item>
		{:else if id === 'updates'}
			<StatStrip.Item
				label={m.updates()}
				value={updates.pending}
				icon={UpdateIcon}
				href={resolve('/(app)/updates')}
				loading={updates.checking && updates.pending === 0}
				segments={[
					{ value: updates.pending, tone: 'update' },
					{ value: updates.upToDate, tone: 'muted' }
				]}
			>
				{updatesContext}
			</StatStrip.Item>
		{:else if id === 'risk'}
			<StatStrip.Item
				label={m.risk_score()}
				value={risk.score}
				icon={ShieldAlertIcon}
				href={resolve('/(app)/security')}
				loading={risk.loading}
			>
				<span class="inline-flex items-center gap-1.5">
					{#if risk.delta !== undefined && risk.delta !== 0}
						<span class="inline-flex items-center gap-0.5">
							{#if risk.delta > 0}
								<ArrowUpIcon class="size-3.5 text-destructive" aria-hidden="true" />
							{:else}
								<ArrowDownIcon class="size-3.5 text-success" aria-hidden="true" />
							{/if}
							{Math.abs(risk.delta)}
						</span>
						<span>·</span>
					{/if}
					{risk.score === null ? m.vuln_no_scan() : m.vuln_known_exploited_count({ count: risk.knownExploited })}
				</span>
			</StatStrip.Item>
		{:else}
			<StatStrip.Item
				label={m.reclaimable()}
				value={reclaimable.bytes === null ? null : (bytes.format(reclaimable.bytes) ?? '-')}
				icon={TrashIcon}
				loading={reclaimable.loading}
			>
				{#if reclaimable.bytes === null && !reclaimable.loading}
					{m.common_unavailable()}
				{:else if reclaimable.failedEnvironments && reclaimable.failedEnvironments.length > 0}
					{const note = $derived(
						m.all_environments_unavailable({
							environments: reclaimable.failedEnvironments
								.map(({ environment, message }) => `${environment.name} (${message})`)
								.join(', ')
						})
					)}
					<span class="line-clamp-1" title={note}>{note}</span>
				{:else if reclaimable.environments > 1}
					{m.across_count_environments({ count: reclaimable.environments })}
				{/if}
			</StatStrip.Item>
		{/if}
	</dl>
</Card.Root>
