import type { UpgradeJobResult } from '@getarcaneapp/types';

import { parseInstant } from '#lib/utils/formatting.js';

import { parseUpgradeLogLine, type ParsedUpgradeLogLine } from './upgrade-job';

export type CombinedLogEntry = ParsedUpgradeLogLine & {
	key: string;
	line: string;
	environmentId: string;
	environmentName: string;
};

export type CombinedLogRow = { key: string; entry: CombinedLogEntry; layers?: CombinedLogEntry[] };

const timePattern = /^time=(\S+)/;
const existingLayerPattern = /^[0-9a-f]{6,}:\s+Already exists$/;

function logTime(line: string): number | undefined {
	return parseInstant(timePattern.exec(line)?.[1])?.epochMilliseconds;
}

function newLogLines(previous: string[], next: string[]): string[] {
	if (next.length < previous.length) return [];
	const dropped = previous.findIndex((_, start) => previous.slice(start).every((line, index) => next[index] === line));
	return dropped === -1 ? next : next.slice(previous.length - dropped);
}

export function createCombinedUpgradeLog(): (results: UpgradeJobResult[]) => CombinedLogEntry[] {
	const seen = new Map<string, string[]>();
	let entries: CombinedLogEntry[] = [];

	return (results) => {
		const added = results.flatMap((result) => {
			const logs = result.logs ?? [];
			const previous = seen.get(result.environmentId) ?? [];
			const lines = newLogLines(previous, logs);
			if (lines.length === 0) return [];
			seen.set(result.environmentId, logs);
			let time = lines.map(logTime).find((value) => value !== undefined) ?? 0;
			return lines.map((line) => {
				time = logTime(line) ?? time;
				return { line, time, environmentId: result.environmentId, environmentName: result.environmentName };
			});
		});
		if (added.length === 0) return entries;
		const offset = entries.length;
		entries = [
			...entries,
			...added
				.sort((a, b) => a.time - b.time)
				.map(({ line, environmentId, environmentName }, index) => ({
					...parseUpgradeLogLine(line),
					key: String(offset + index),
					line,
					environmentId,
					environmentName
				}))
		];
		return entries;
	};
}

export function foldExistingLayers(entries: CombinedLogEntry[]): CombinedLogRow[] {
	const folds = new Map<string, CombinedLogEntry[]>();
	return entries.flatMap((entry) => {
		if (!existingLayerPattern.test(entry.line)) return [{ key: entry.key, entry }];
		const layers = folds.get(entry.environmentId);
		if (layers) {
			layers.push(entry);
			return [];
		}
		const fold = [entry];
		folds.set(entry.environmentId, fold);
		return [{ key: `layers-${entry.environmentId}`, entry, layers: fold }];
	});
}
