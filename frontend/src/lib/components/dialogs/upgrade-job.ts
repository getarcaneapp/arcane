import type { UpgradeJobResult } from '@getarcaneapp/types';
import type { CodeBlockLineToken } from '@getarcaneapp/ui/code-block';
import type { Attachment } from 'svelte/attachments';
import { on } from 'svelte/events';

import { m } from '#lib/paraglide/messages.js';
import { MANAGER_ENVIRONMENT_ID } from '#lib/stores/upgrade-job.store.svelte.js';

const completedColors = {
	badge: 'border-success/40 bg-success/10 text-success',
	text: 'text-muted-foreground',
	bar: 'bg-success'
};

const warningColors = {
	badge: 'border-warning/40 bg-warning/10 text-warning',
	text: 'text-warning',
	bar: 'bg-warning'
};

export const upgradeStatusDisplay: Record<
	UpgradeJobResult['status'],
	{ label: () => string; badge: string; text: string; bar: string }
> = {
	pending: {
		label: m.common_pending,
		badge: 'border-border bg-muted/40 text-muted-foreground/60',
		text: 'text-muted-foreground',
		bar: 'bg-muted'
	},
	updating: {
		label: m.common_action_updating,
		badge: 'border-primary/40 bg-primary/10 text-primary',
		text: 'text-primary',
		bar: 'bg-primary'
	},
	updated: { label: m.common_updated, ...completedColors },
	up_to_date: { label: m.image_update_up_to_date_title, ...completedColors },
	triggered: { label: m.environments_update_all_status_triggered, ...warningColors },
	skipped_offline: { label: m.environments_update_all_status_skipped_offline, ...warningColors },
	failed: {
		label: m.common_failed,
		badge: 'border-destructive/40 bg-destructive/10 text-destructive',
		text: 'text-destructive',
		bar: 'bg-destructive'
	}
};

export const upgradeStages: Array<{ stage: NonNullable<UpgradeJobResult['stage']>; label: () => string }> = [
	{ stage: 'checking', label: m.environments_update_all_stage_checking },
	{ stage: 'starting', label: m.environments_update_all_stage_starting },
	{ stage: 'pulling', label: m.environments_update_all_stage_pulling },
	{ stage: 'upgrading', label: m.environments_update_all_stage_upgrading },
	{ stage: 'reconnecting', label: m.environments_update_all_stage_reconnecting },
	{ stage: 'verifying', label: m.environments_update_all_stage_verifying }
];

export const upgradeStageLabels: Record<NonNullable<UpgradeJobResult['stage']>, () => string> = {
	checking: m.environments_update_all_stage_checking,
	starting: m.environments_update_all_stage_starting,
	pulling: m.environments_update_all_stage_pulling,
	upgrading: m.environments_update_all_stage_upgrading,
	reconnecting: m.environments_update_all_stage_reconnecting,
	verifying: m.environments_update_all_stage_verifying
};

export function upgradeResultLabel(result: UpgradeJobResult): string {
	const display = upgradeStatusDisplay[result.status] ?? upgradeStatusDisplay.pending;
	if (result.status !== 'updating' || !result.stage) return display.label();
	if (result.stage === 'reconnecting' && result.environmentId === MANAGER_ENVIRONMENT_ID) {
		return m.environments_update_all_stage_manager_restart();
	}
	return (upgradeStageLabels[result.stage] ?? display.label)();
}

export function formatUpgradeVersions(result: Pick<UpgradeJobResult, 'fromVersion' | 'toVersion'>): string {
	const from = result.fromVersion?.trim() ?? '';
	const to = result.toVersion?.trim() ?? '';
	if (!from || !to || from === to) return to || from;
	return `${from} → ${to}`;
}

export function createLogTailAttachment(getLength: () => number): Attachment<HTMLDivElement> {
	let following = true;
	let scroller: HTMLDivElement | undefined;
	let top = 0;
	return (node) => {
		void getLength();
		if (node === scroller && node.scrollTop < top) following = false;
		if (following) node.scrollTop = node.scrollHeight;
		scroller = node;
		top = node.scrollTop;
		return on(node, 'scroll', () => {
			following = node.scrollHeight - node.scrollTop - node.clientHeight < 48;
			top = node.scrollTop;
		});
	};
}

type UpgradeLogLevel = 'info' | 'pull' | 'ok' | 'warn' | 'error';

export type ParsedUpgradeLogLine = {
	level: UpgradeLogLevel;
	summary?: { time?: string; message: string; context?: string; class: string };
	tokens: CodeBlockLineToken[];
};

const logfmtAttrPattern = /(^|\s)([A-Za-z_][A-Za-z0-9_.-]*)(=)("(?:\\.|[^"\\])*"|\S+)/g;
const dockerLayerPattern = /^([0-9a-f]{6,})(:\s+)(.+)$/;
const dockerStatusPattern = /^(Digest|Status)(:\s+)(.+)$/;
const numericOrBoolPattern = /^(?:\d+(?:\.\d+)?|true|false)$/;
const oldContainerPattern = /-old-\d+$/;
const numberKeys = new Set(['id', 'selfId', 'upgraderId', 'to', 'age', 'totalContainers']);
const pathKeys = new Set(['path', 'destination']);
const errorKeys = new Set(['error', 'err', 'reason']);
const commentKeys = new Set(['time', 'source']);

function unquoteLogfmtValue(rawValue: string): string {
	return rawValue.startsWith('"') && rawValue.endsWith('"') && rawValue.length >= 2
		? rawValue.slice(1, -1).replace(/\\(["\\])/g, '$1')
		: rawValue;
}

function classifyUpgradeLogLevel(line: string, subject: string): UpgradeLogLevel {
	if (/\blevel=(?:ERROR|ERR|FATAL)\b/i.test(line)) return 'error';
	if (/\blevel=(?:WARN|WARNING)\b/i.test(line)) return 'warn';
	if (/\b(?:failed to (?:create|start|pull|tag|connect|find|inspect)|refusing to upgrade|error:\s)/i.test(subject))
		return 'error';
	if (/\b(?:could not|unavailable|warning|failed to (?:setup|remove)|rolling back)\b/i.test(subject)) return 'warn';
	if (/\berror=/.test(line)) return 'error';
	if (
		/^(?:Starting new container|Upgrade completed|Upgrade complete)\b/i.test(subject) ||
		/^[0-9a-f]{6,}:\s+(?:Pull complete|Download complete)\b/i.test(subject) ||
		/^Status:\s+(?:Downloaded newer image|Image is up to date)\b/i.test(subject) ||
		/\balready up to date\b/i.test(subject)
	) {
		return 'ok';
	}
	if (
		/^(?:Pulling\b|Determined image to pull\b|Digest:\s)/i.test(subject) ||
		/^[0-9a-f]{6,}:\s+(?:Pulling|Waiting|Downloading|Extracting|Verifying|Already exists)\b/i.test(subject)
	) {
		return 'pull';
	}
	return 'info';
}

function messageClassForLevel(level: UpgradeLogLevel): string {
	switch (level) {
		case 'error':
			return 'text-destructive';
		case 'warn':
			return 'text-warning';
		case 'ok':
			return 'text-success font-medium';
		default:
			return 'text-foreground';
	}
}

function classifyValueClass(key: string, rawValue: string, msgClass: string): string {
	const unquoted = unquoteLogfmtValue(rawValue);

	if (errorKeys.has(key)) return 'text-destructive';
	if (key === 'level') {
		if (/^(?:error|err|fatal)$/i.test(unquoted)) return 'text-destructive font-medium';
		if (/^(?:warn|warning)$/i.test(unquoted)) return 'text-warning font-medium';
		if (/^(?:info|notice)$/i.test(unquoted)) return 'text-(--syntax-operator)';
		return 'text-muted-foreground';
	}
	if (commentKeys.has(key)) return 'text-(--syntax-comment)';
	if (key === 'msg') return msgClass;
	if (pathKeys.has(key) || unquoted.startsWith('/')) return 'text-(--syntax-operator)';
	if (numberKeys.has(key) || numericOrBoolPattern.test(unquoted) || oldContainerPattern.test(unquoted)) {
		return 'text-(--syntax-number)';
	}
	return 'text-(--syntax-string)';
}

export function parseUpgradeLogLine(line: string): ParsedUpgradeLogLine {
	if (!line) {
		return { level: 'info', tokens: [{ content: '\n' }] };
	}

	const attrMatches = [...line.matchAll(logfmtAttrPattern)];
	const msgAttr = attrMatches.find((match) => match[2] === 'msg')?.[4];
	const subject = msgAttr ? unquoteLogfmtValue(msgAttr) : line;
	const level = classifyUpgradeLogLevel(line, subject);
	const msgClass = messageClassForLevel(level);

	const tokens: CodeBlockLineToken[] = [];
	let lastIndex = 0;

	for (const match of attrMatches) {
		const index = match.index ?? 0;
		const [, leadingSpace, key, eq, rawValue] = match;
		if (!key || !eq || !rawValue) continue;

		if (index > lastIndex) {
			tokens.push({ content: line.slice(lastIndex, index), class: msgClass });
		}
		if (leadingSpace) {
			tokens.push({ content: leadingSpace });
		}
		tokens.push(
			{ content: key, class: 'text-(--syntax-property)' },
			{ content: eq, class: 'text-muted-foreground/70' },
			{ content: rawValue, class: classifyValueClass(key, rawValue, msgClass) }
		);
		lastIndex = index + match[0].length;
	}

	if (tokens.length > 0) {
		if (lastIndex < line.length) {
			tokens.push({ content: line.slice(lastIndex), class: msgClass });
		}
		if (msgAttr && subject) {
			const fields = new Map(attrMatches.map((match) => [match[2], unquoteLogfmtValue(match[4] ?? '')]));
			const time = fields.get('time')?.match(/T(\d{2}:\d{2}:\d{2})/)?.[1];
			const volume = fields.get('volume');
			const destination = fields.get('destination');
			const mount = volume && destination ? `${volume} → ${destination}` : volume || destination;
			const context =
				fields.get('error') ||
				fields.get('err') ||
				fields.get('reason') ||
				fields.get('image') ||
				mount ||
				fields.get('network') ||
				fields.get('version');
			return {
				level,
				tokens,
				summary: { time, message: subject, context, class: msgClass }
			};
		}
		return { level, tokens };
	}

	const layerMatch = dockerLayerPattern.exec(line);
	if (layerMatch) {
		const [, layerId, sep, status] = layerMatch;
		if (layerId && sep && status) {
			let statusClass = msgClass;
			if (level === 'pull') {
				statusClass = /^Waiting\b/i.test(status) ? 'text-muted-foreground' : 'text-(--syntax-operator)';
			}
			return {
				level,
				tokens: [
					{ content: layerId, class: 'text-(--syntax-number)' },
					{ content: sep, class: 'text-muted-foreground/70' },
					{ content: status, class: statusClass }
				]
			};
		}
	}

	const statusMatch = dockerStatusPattern.exec(line);
	if (statusMatch) {
		const [, label, sep, value] = statusMatch;
		if (label && sep && value) {
			return {
				level,
				tokens: [
					{ content: label, class: 'text-(--syntax-property)' },
					{ content: sep, class: 'text-muted-foreground/70' },
					{ content: value, class: level === 'ok' ? 'text-success' : 'text-(--syntax-operator)' }
				]
			};
		}
	}

	return { level, tokens: [{ content: line, class: msgClass }] };
}
