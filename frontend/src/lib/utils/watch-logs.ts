import { m } from '#lib/paraglide/messages.js';
import { scopedStreamNeedsAgentUpgrade } from '#lib/utils/auth.js';
import { ReconnectingWebSocket } from '#lib/utils/ws.js';

export function attachProjectLogsToWatch(
	projectId: string,
	sinceEpochSeconds: number,
	environmentId: string,
	append: (line: string) => void
): () => void {
	if (scopedStreamNeedsAgentUpgrade(environmentId, 'projects:logs')) {
		append(m.agent_upgrade_required_scoped_stream());
		return () => {};
	}
	let active = true;
	const cursors = new Map<string, { timestamp: string; boundary: Map<string, number>; replay?: Map<string, number> }>();

	const client = new ReconnectingWebSocket({
		buildUrl: () => {
			const protocol = window.location.protocol === 'https:' ? 'wss' : 'ws';
			const url = new URL(
				`${protocol}://${window.location.host}/api/agents/${environmentId}/ws/projects/${projectId}/logs?follow=true&tail=all&since=${sinceEpochSeconds}&timestamps=true&format=json&batched=true`
			);
			if (cursors.size) {
				const resume = new Map<string, string>();
				for (const [source, cursor] of cursors) {
					resume.set(source, cursor.timestamp);
					cursor.replay = new Map(cursor.boundary);
				}
				url.searchParams.set('resume', JSON.stringify(Object.fromEntries(resume)));
			}
			return url.href;
		},
		onMessage: (payload) => {
			if (!active) return;
			const entries: unknown[] = Array.isArray(payload) ? payload : [payload];
			for (const entry of entries) {
				if (!entry || typeof entry !== 'object') continue;
				const { service, message, timestamp, level } = entry as Record<string, unknown>;
				if (typeof message !== 'string' || !message) continue;

				const source = typeof service === 'string' ? service : '';
				if (source && typeof timestamp === 'string' && timestamp && level !== 'error') {
					let cursor = cursors.get(source);
					if (!cursor) {
						cursor = { timestamp, boundary: new Map() };
						cursors.set(source, cursor);
					} else if (cursor.timestamp !== timestamp) {
						cursor.timestamp = timestamp;
						cursor.boundary.clear();
						cursor.replay = undefined;
					}
					// Compose's since is inclusive. Skip only occurrences seen before reconnecting.
					const key = level === 'stderr' ? `stderr:${message}` : `stdout:${message}`;
					const remaining = cursor.replay?.get(key);
					if (remaining) {
						cursor.replay?.set(key, remaining - 1);
						continue;
					}
					cursor.boundary.set(key, (cursor.boundary.get(key) ?? 0) + 1);
				}
				append(source ? `${source}  | ${message}` : message);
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
