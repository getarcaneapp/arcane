import { SvelteMap } from 'svelte/reactivity';

import type { Environment } from '#lib/types/environment.js';
import type { SystemStats } from '#lib/types/system.js';
import type { DashboardLiveStatsStatus } from '#lib/types/ui/dashboard.js';
import { hasPermission } from '#lib/utils/auth.js';
import { instantEpochMilliseconds } from '#lib/utils/formatting.js';
import { createStatsWebSocket, type ReconnectingWebSocket } from '#lib/utils/ws.js';

import { diskPressure, shouldLoadEnvironment, type DiskPressure } from './overview.helpers';

export type EnvironmentLiveStatsState = {
	stats: SystemStats | null;
	/** Bytes per second between the last two host samples; null until two have arrived. */
	networkRate: { rx: number; tx: number } | null;
	/** Epoch milliseconds of the sample behind `stats`. */
	sampledAt: number;
	loading: boolean;
	failed: boolean;
	client: ReconnectingWebSocket<SystemStats> | null;
	deadline: ReturnType<typeof setTimeout> | null;
};

const LIVE_STATS_DEADLINE_MS = 10_000;
const pressureByStats = new WeakMap<SystemStats, DiskPressure | null>();

export function canLoadLiveStats(environment: Environment): boolean {
	return shouldLoadEnvironment(environment) && hasPermission('system:read', environment.id);
}

function isRepeatedSample(previous: SystemStats, stats: SystemStats): boolean {
	if (stats.sampledAt) return stats.sampledAt === previous.sampledAt;
	return (
		stats.networkRxBytes === previous.networkRxBytes &&
		stats.networkTxBytes === previous.networkTxBytes &&
		stats.memoryUsage === previous.memoryUsage &&
		stats.cpuUsage === previous.cpuUsage
	);
}

function clearLiveStatsDeadline(liveStatsState: EnvironmentLiveStatsState) {
	if (liveStatsState.deadline) {
		clearTimeout(liveStatsState.deadline);
		liveStatsState.deadline = null;
	}
}

function markLiveStatsFailed(liveStatsState: EnvironmentLiveStatsState) {
	clearLiveStatsDeadline(liveStatsState);
	liveStatsState.loading = false;
	liveStatsState.failed = true;
}

function startLiveStatsAttempt(liveStatsState: EnvironmentLiveStatsState) {
	clearLiveStatsDeadline(liveStatsState);
	liveStatsState.loading = liveStatsState.stats === null;
	liveStatsState.failed = liveStatsState.stats !== null && liveStatsState.failed;
	liveStatsState.deadline = setTimeout(() => markLiveStatsFailed(liveStatsState), LIVE_STATS_DEADLINE_MS);
}

export class DashboardLiveStats {
	#byEnvironmentId = $state<Record<string, EnvironmentLiveStatsState>>({});

	get(environmentId: string): EnvironmentLiveStatsState | null {
		return this.#byEnvironmentId[environmentId] ?? null;
	}

	#diskPressure: ReadonlyMap<string, DiskPressure> = new SvelteMap();

	readonly diskPressureByEnvironment = $derived.by((): ReadonlyMap<string, DiskPressure> => {
		const previous = this.#diskPressure;
		const next = new SvelteMap(
			Object.entries(this.#byEnvironmentId).flatMap(([environmentId, state]) => {
				const stats = state.stats;
				if (!stats) return [];
				let pressure = pressureByStats.get(stats);
				if (pressure === undefined) {
					pressure = diskPressure(stats);
					pressureByStats.set(stats, pressure);
				}
				return pressure ? [[environmentId, pressure] as const] : [];
			})
		);
		const unchanged =
			next.size === previous.size &&
			[...next].every(
				([environmentId, pressure]) =>
					previous.get(environmentId)?.percent === pressure.percent &&
					previous.get(environmentId)?.detail === pressure.detail
			);
		if (unchanged) return previous;
		this.#diskPressure = next;
		return next;
	});

	status(environment: Environment): DashboardLiveStatsStatus {
		if (!shouldLoadEnvironment(environment)) {
			return 'live';
		}
		if (!hasPermission('system:read', environment.id)) {
			return 'denied';
		}
		const liveStatsState = this.get(environment.id);
		if (!liveStatsState) {
			return 'loading';
		}
		if (liveStatsState.failed) {
			return liveStatsState.stats ? 'stale' : 'unavailable';
		}
		return liveStatsState.loading ? 'loading' : 'live';
	}

	sync(environments: Environment[]) {
		const activeEnvironmentIds = environments.map((environment) => environment.id);
		for (const environmentId of Object.keys(this.#byEnvironmentId)) {
			if (!activeEnvironmentIds.includes(environmentId)) {
				this.#remove(environmentId);
			}
		}
		for (const environment of environments) {
			this.#ensure(environment);
		}
	}

	retryFailed() {
		for (const liveStatsState of Object.values(this.#byEnvironmentId)) {
			if (!liveStatsState.failed || !liveStatsState.client) {
				continue;
			}
			startLiveStatsAttempt(liveStatsState);
			void liveStatsState.client.connect();
		}
	}

	destroy() {
		for (const environmentId of Object.keys(this.#byEnvironmentId)) {
			this.#remove(environmentId);
		}
	}

	#ensure(environment: Environment) {
		if (!canLoadLiveStats(environment)) {
			this.#remove(environment.id);
			return;
		}

		if (!this.#byEnvironmentId[environment.id]) {
			this.#byEnvironmentId[environment.id] = {
				stats: null,
				networkRate: null,
				sampledAt: 0,
				loading: true,
				failed: false,
				client: null,
				deadline: null
			};
		}

		const liveStatsState = this.#byEnvironmentId[environment.id];
		if (!liveStatsState || liveStatsState.client) {
			return;
		}

		startLiveStatsAttempt(liveStatsState);
		liveStatsState.client = createStatsWebSocket({
			getEnvId: () => environment.id,
			onMessage: (stats) => {
				clearLiveStatsDeadline(liveStatsState);
				// The stream carries cumulative counters and repeats a sample between collections,
				// so the rate spans host sample times and a repeated frame keeps the last rate.
				const previous = liveStatsState.stats;
				if (!previous || !isRepeatedSample(previous, stats)) {
					// Older agents send no sample time, so the arrival of a new reading stands in for it.
					const sampledAt = (stats.sampledAt ? instantEpochMilliseconds(stats.sampledAt) : null) ?? Date.now();
					const seconds = (sampledAt - liveStatsState.sampledAt) / 1000;
					const { networkRxBytes: rx, networkTxBytes: tx } = stats;
					const previousRx = previous?.networkRxBytes;
					const previousTx = previous?.networkTxBytes;
					if (
						seconds > 0 &&
						rx !== undefined &&
						tx !== undefined &&
						previousRx !== undefined &&
						previousTx !== undefined
					) {
						liveStatsState.networkRate = {
							rx: Math.max(0, (rx - previousRx) / seconds),
							tx: Math.max(0, (tx - previousTx) / seconds)
						};
					}
					liveStatsState.sampledAt = sampledAt;
				}
				liveStatsState.stats = stats;
				liveStatsState.loading = false;
				liveStatsState.failed = false;
			},
			onError: () => markLiveStatsFailed(liveStatsState),
			onClose: () => markLiveStatsFailed(liveStatsState)
		});
		void liveStatsState.client.connect();
	}

	#remove(environmentId: string) {
		const liveStatsState = this.#byEnvironmentId[environmentId];
		if (!liveStatsState) {
			return;
		}

		clearLiveStatsDeadline(liveStatsState);
		liveStatsState.client?.close();
		delete this.#byEnvironmentId[environmentId];
	}
}
