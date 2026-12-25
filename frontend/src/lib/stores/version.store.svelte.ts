import { page } from '$app/state';

import { STREAM_CHANNEL_VERSION } from '#lib/services/stream-service.js';
import { toAppVersionInformation } from '#lib/services/version-service.js';
import { clientStream } from '#lib/stores/client-stream.js';
import type { VersionInfo } from '#lib/types/version.js';

type VersionStreamEvent = {
	type: string;
	info?: Partial<VersionInfo>;
};

function createVersionStore() {
	let streamed = $state.raw<VersionInfo>();
	let loaded: VersionInfo | undefined;
	let snapshots = 0;
	let started = false;
	let buildReported = false;
	let unsubscribeChannel: (() => void) | null = null;
	let onBuildChanged: (() => void) | null = null;

	function getCurrent(): VersionInfo | undefined {
		return streamed ?? page.data['versionInformation'];
	}

	function buildChanged(): boolean {
		const current = getCurrent();
		return (
			!!loaded?.currentVersion &&
			!!current?.currentVersion &&
			(current.currentVersion !== loaded.currentVersion || current.revision !== loaded.revision)
		);
	}

	return {
		get current(): VersionInfo | undefined {
			return getCurrent();
		},
		get snapshots(): number {
			return snapshots;
		},
		watchBuild(listener: () => void) {
			onBuildChanged = listener;
			buildReported = buildChanged();
			if (buildReported) listener();
			return () => {
				if (onBuildChanged === listener) onBuildChanged = null;
			};
		},
		trackLoadedBuild(info: VersionInfo) {
			loaded ??= info;
		},
		start() {
			if (started) {
				return;
			}
			started = true;
			unsubscribeChannel = clientStream.subscribe(STREAM_CHANNEL_VERSION, {
				onEvent: (payload) => {
					const event = payload as VersionStreamEvent;
					if (event.type !== 'snapshot' || !event.info) {
						return;
					}
					snapshots++;
					streamed = toAppVersionInformation(event.info);
					const changed = buildChanged();
					if (changed && !buildReported) onBuildChanged?.();
					buildReported = changed;
				}
			});
		},
		stop() {
			const wasStarted = started;
			started = false;
			unsubscribeChannel?.();
			unsubscribeChannel = null;
			return wasStarted;
		}
	};
}

export const versionStore = createVersionStore();
