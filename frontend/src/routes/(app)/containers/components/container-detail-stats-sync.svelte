<script lang="ts">
	import { refreshAll } from '$app/navigation';
	import { untrack } from 'svelte';

	import type { ContainerStats as ContainerStatsType, ContainerStatsHistorySample } from '#lib/types/container.js';
	import { scopedStreamNeedsAgentUpgrade } from '#lib/utils/auth.js';
	import { createContainerStatsWebSocket } from '#lib/utils/ws.js';

	let {
		containerId,
		environmentId,
		enabled,
		stats = $bindable<ContainerStatsType | null>(null),
		hasInitialStatsLoaded = $bindable(false),
		statsError = $bindable(false)
	}: {
		containerId: string;
		environmentId: string;
		enabled: boolean;
		stats?: ContainerStatsType | null;
		hasInitialStatsLoaded?: boolean;
		statsError?: boolean;
	} = $props();

	stats = null;
	hasInitialStatsLoaded = false;
	statsError = false;

	let history: ContainerStatsHistorySample[] = [];
	let lastStatsRead: string | null = null;
	const streaming = $derived(enabled && !scopedStreamNeedsAgentUpgrade(environmentId, 'containers:read'));

	function openStatsStream(signal: AbortSignal) {
		const envId = environmentId;
		hasInitialStatsLoaded = false;

		const ws = createContainerStatsWebSocket({
			getEnvId: () => envId,
			containerId,
			onMessage: (statsData) => {
				if (signal.aborted) return;
				if (statsData.removed) {
					void refreshAll();
					return;
				}

				if (statsData.statsHistory?.length) {
					history = statsData.statsHistory;
				} else if (statsData.read && statsData.read !== lastStatsRead && statsData.currentHistorySample) {
					history = [...history, statsData.currentHistorySample].slice(-30);
				}
				lastStatsRead = statsData.read;
				stats = { ...statsData, statsHistory: history };
				hasInitialStatsLoaded = true;
				statsError = false;
			},
			onOpen: () => {
				statsError = false;
			},
			onError: () => {
				if (signal.aborted) return;
				stats = null;
				hasInitialStatsLoaded = false;
				statsError = true;
			},
			maxBackoff: 5000
		});

		signal.addEventListener('abort', () => ws.close(), { once: true });
		void ws.connect();
	}

	$effect(() => {
		if (!streaming) return;
		const controller = new AbortController();
		untrack(() => openStatsStream(controller.signal));
		return () => controller.abort();
	});
</script>
