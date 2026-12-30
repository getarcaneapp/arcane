import type { LogPreferences } from '@getarcaneapp/types';

import userStore from '#lib/stores/user-store.svelte.js';
import { saveUserPreferences } from '#lib/utils/user-preferences.js';

const MIN_LOG_MAX_LINES = 500;
const ALL_LOG_MAX_LINES = 10_000;

function currentLogPreferences(): LogPreferences {
	return userStore.current?.preferences?.logPreferences ?? {};
}

function updateLogPreferences(patch: Partial<LogPreferences>) {
	void saveUserPreferences({
		logPreferences: {
			...currentLogPreferences(),
			...patch
		}
	});
}

export class UseLogPreferences {
	selectedTail = {
		get current() {
			return currentLogPreferences().tailLines || '100';
		},
		set current(value: string) {
			updateLogPreferences({ tailLines: value });
		}
	};

	get tailLines() {
		const selectedTail = this.selectedTail.current || '100';
		if (selectedTail === 'all') return 999999;
		return parseInt(selectedTail, 10);
	}

	get maxLines() {
		const selectedTail = this.selectedTail.current || '100';
		if (selectedTail === 'all') return ALL_LOG_MAX_LINES;
		const parsed = parseInt(selectedTail, 10);
		if (Number.isNaN(parsed)) return MIN_LOG_MAX_LINES;
		return Math.max(MIN_LOG_MAX_LINES, parsed);
	}

	get autoStartLogs() {
		return currentLogPreferences().autoStart ?? false;
	}

	set autoStartLogs(enabled: boolean) {
		updateLogPreferences({ autoStart: enabled });
	}

	get showStreamLabels() {
		return currentLogPreferences().showStreamLabels ?? true;
	}

	set showStreamLabels(enabled: boolean) {
		updateLogPreferences({ showStreamLabels: enabled });
	}

	get showTimestamps() {
		return currentLogPreferences().showTimestamps ?? true;
	}

	set showTimestamps(enabled: boolean) {
		updateLogPreferences({ showTimestamps: enabled });
	}

	// The viewer may enable parsed mode for this session without persisting it.
	showParsedJson = $derived(currentLogPreferences().parsedJson ?? false);

	setParsedMode(enabled: boolean) {
		updateLogPreferences({ parsedJson: enabled });
		this.showParsedJson = enabled;
	}
}
