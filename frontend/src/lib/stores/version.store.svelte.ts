import { browser } from '$app/env';

import { STREAM_CHANNEL_VERSION } from '#lib/services/stream-service.js';
import { toAppVersionInformation } from '#lib/services/version-service.js';
import { clientStream } from '#lib/stores/client-stream.js';
import type { VersionInfo } from '#lib/types/version.js';

type VersionStreamEvent = {
	type: string;
	info?: Partial<VersionInfo>;
};

function createVersionStore() {
	let current = $state.raw<VersionInfo | undefined>();
	let loaded: VersionInfo | undefined;
	let snapshots = 0;
	let started = false;
	let unsubscribeChannel: (() => void) | null = null;
	let onBuildChanged: (() => void) | null = null;

	function buildChanged(): boolean {
		return (
			!!loaded?.currentVersion &&
			!!current?.currentVersion &&
			(current.currentVersion !== loaded.currentVersion || current.revision !== loaded.revision)
		);
	}

	function setCurrent(info: VersionInfo) {
		const changedBefore = buildChanged();
		current = info;
		if (buildChanged() && !changedBefore) onBuildChanged?.();
	}

	return {
		get current(): VersionInfo | undefined {
			return current;
		},
		get snapshots(): number {
			return snapshots;
		},
		watchBuild(listener: () => void) {
			onBuildChanged = listener;
			if (buildChanged()) listener();
			return () => {
				if (onBuildChanged === listener) onBuildChanged = null;
			};
		},
		seed(info: VersionInfo) {
			loaded ??= info;
			if (snapshots === 0) setCurrent(info);
		},
		start() {
			if (!browser || started) {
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
					setCurrent(toAppVersionInformation(event.info));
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
