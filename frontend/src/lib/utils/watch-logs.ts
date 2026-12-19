import { operationWatchStore } from '#lib/stores/operation-watch.store.svelte.js';
import { ReconnectingWebSocket } from '#lib/utils/ws.js';

export function attachProjectLogsToWatch(projectId: string, sinceEpochSeconds: number, environmentId: string): () => void {
	let active = true;
	let lastTimestamp = '';
	let resumeTimestamp = '';
	const boundary = new Map<string, number>();
	let replay = new Map<string, number>();

	const client = new ReconnectingWebSocket({
		buildUrl: () => {
			const protocol = window.location.protocol === 'https:' ? 'wss' : 'ws';
			resumeTimestamp = lastTimestamp;
			replay = new Map(boundary);
			const since = encodeURIComponent(lastTimestamp || sinceEpochSeconds);
			return `${protocol}://${window.location.host}/api/agents/${environmentId}/ws/projects/${projectId}/logs?follow=true&tail=all&since=${since}&timestamps=true&format=json&batched=true`;
		},
		onMessage: (payload) => {
			if (!active) return;
			const entries: unknown[] = Array.isArray(payload) ? payload : [payload];
			for (const entry of entries) {
				if (!entry || typeof entry !== 'object') continue;
				const { service, message, timestamp, level } = entry as Record<string, unknown>;
				if (typeof message !== 'string' || !message) continue;

				const prefix = typeof service === 'string' && service ? `${service}  | ` : '';
				const line = `${prefix}${message}`;
				if (typeof timestamp === 'string' && timestamp && level !== 'error') {
					// Compose's since is inclusive. Skip only occurrences seen before reconnecting.
					const key = level === 'stderr' ? `stderr:${line}` : `stdout:${line}`;
					const remaining = timestamp === resumeTimestamp && replay.get(key);
					if (remaining) {
						if (remaining === 1) replay.delete(key);
						else replay.set(key, remaining - 1);
						continue;
					}
					if (timestamp !== lastTimestamp) {
						lastTimestamp = timestamp;
						boundary.clear();
					}
					boundary.set(key, (boundary.get(key) ?? 0) + 1);
				}
				operationWatchStore.append(line);
			}
		},
		shouldReconnect: () => active,
		maxBackoff: 10000
	});

	void client.connect();

	return () => {
		active = false;
		client.close();
	};
}
