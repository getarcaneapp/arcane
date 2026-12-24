<script lang="ts">
	import { refreshAll } from '$app/navigation';
	import { onDestroy } from 'svelte';

	import type { ContainerStats as ContainerStatsType, ContainerStatsHistorySample } from '#lib/types/container.js';
	import { scopedStreamNeedsAgentUpgrade } from '#lib/utils/auth.js';
	import { tryCatch } from '#lib/utils/try-catch.js';
	import { createContainerStatsWebSocket, type ReconnectingWebSocket } from '#lib/utils/ws.js';

	let {
		containerId,
		environmentId,
		enabled,
		stats = $bindable<ContainerStatsType | null>(null),
		hasInitialStatsLoaded = $bindable(false),
		statsError = $bindable(false)
	}: {
		containerId?: string;
		environmentId: string;
		enabled: boolean;
		stats?: ContainerStatsType | null;
		hasInitialStatsLoaded?: boolean;
		statsError?: boolean;
	} = $props();

	stats = null;
	hasInitialStatsLoaded = false;
	statsError = false;

	let statsWebSocket: ReconnectingWebSocket<ContainerStatsType> | null = null;
	let isConnecting = false;
	let generation = 0;
	let history: ContainerStatsHistorySample[] = [];
	let lastStatsRead: string | null = null;

	async function connectStatsStream(requestGeneration: number, requestedContainerId: string) {
		const envId = environmentId;
		if (requestGeneration !== generation || !enabled || requestedContainerId !== containerId) return;

		const ws = createContainerStatsWebSocket({
			getEnvId: () => envId,
			containerId: requestedContainerId,
			onMessage: (statsData) => {
				if (requestGeneration !== generation) return;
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
				isConnecting = false;
				statsError = false;
			},
			onError: () => {
				isConnecting = false;
				stats = null;
				hasInitialStatsLoaded = false;
				statsError = true;
			},
			onClose: () => {
				isConnecting = false;
			},
			maxBackoff: 5000,
			shouldReconnect: () => enabled
		});

		ws.connect();
		statsWebSocket = ws;
	}

	async function startStatsStream() {
		if (!enabled || isConnecting || statsWebSocket || !containerId) {
			return;
		}
		if (scopedStreamNeedsAgentUpgrade(environmentId, 'containers:read')) {
			statsError = true;
			return;
		}

		hasInitialStatsLoaded = false;
		isConnecting = true;
		const requestGeneration = generation;
		const requestedContainerId = containerId;
		const connected = await tryCatch(connectStatsStream(requestGeneration, requestedContainerId));
		if (requestGeneration !== generation) return;
		if (connected.error !== null) {
			isConnecting = false;
			statsError = true;
		}
	}

	function closeStatsStream() {
		generation += 1;
		if (statsWebSocket) {
			statsWebSocket.close();
			statsWebSocket = null;
		}

		isConnecting = false;
	}

	$effect(() => {
		if (enabled) {
			void startStatsStream();
			return;
		}

		closeStatsStream();
	});

	onDestroy(() => {
		closeStatsStream();
	});
</script>
