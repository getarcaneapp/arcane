import { m } from '#lib/paraglide/messages.js';
import type { Activity, ActivityStatus } from '#lib/types/activity.js';
import type { ActivityGroup } from '#lib/types/ui/activity.js';
import { formatDate, plainDateFromInstant } from '#lib/utils/formatting.js';

import { activityTarget, activityTitle } from './activity-labels';

export type ActivitySection = {
	id: string;
	label: string;
	groups: ActivityGroup[];
};

export function activityGroupKey(group: ActivityGroup): string {
	return group.kind === 'batch' ? `batch:${group.batchId}` : group.activity.id;
}

// The job run summarizes a scheduled batch; otherwise the newest member leads.
export function activityGroupLead(group: ActivityGroup): Activity {
	if (group.kind === 'single') return group.activity;
	return group.items.find((item) => item.type === 'job_run') ?? group.items[0]!;
}

export function activityGroupMembers(group: ActivityGroup): Activity[] {
	if (group.kind === 'single') return [group.activity];
	return group.items.filter((item) => item.type !== 'job_run');
}

export function activityGroupStatus(group: ActivityGroup): ActivityStatus {
	return group.kind === 'batch' ? group.status : group.activity.status;
}

export function activityGroupTitle(group: ActivityGroup): string {
	return activityTitle(activityGroupLead(group));
}

export function activityGroupTarget(group: ActivityGroup): string {
	return group.kind === 'batch' ? m.activity_batch_items({ count: group.total }) : activityTarget(group.activity);
}

export function activityGroupEnvironment(group: ActivityGroup): string {
	const lead = activityGroupLead(group);
	return lead.sourceEnvironmentName || lead.sourceEnvironmentId || lead.environmentId;
}

export function isActiveActivityStatus(status: ActivityStatus): boolean {
	return status === 'running' || status === 'queued';
}

export function findActivityGroup(groups: ActivityGroup[], key: string): ActivityGroup | undefined {
	return groups.find((group) => activityGroupKey(group) === key);
}

function dayLabel(value: string, date: Temporal.PlainDate | undefined, today: Temporal.PlainDate | undefined): string {
	if (!date || !today) return m.common_na();
	const daysAgo = date.until(today, { largestUnit: 'day' }).days;
	if (daysAgo === 0) return m.activity_day_today();
	if (daysAgo === 1) return m.activity_day_yesterday();
	return formatDate(value, { dateStyle: 'medium' });
}

// Running work first, then finished work bucketed by the day it ended.
export function buildActivitySections(running: ActivityGroup[], history: ActivityGroup[]): ActivitySection[] {
	const sections: ActivitySection[] = [];
	if (running.length > 0) {
		sections.push({ id: 'running', label: m.activity_section_running(), groups: running });
	}
	const today = plainDateFromInstant(Temporal.Now.instant());
	const days = new Map<string, ActivitySection>();
	for (const group of history) {
		const lead = activityGroupLead(group);
		const value = lead.endedAt || lead.startedAt;
		const date = plainDateFromInstant(value);
		const id = date && today ? date.toString() : 'unknown';
		const existing = days.get(id);
		if (existing) {
			existing.groups.push(group);
			continue;
		}
		const section = { id, label: dayLabel(value, date, today), groups: [group] };
		days.set(id, section);
		sections.push(section);
	}
	return sections;
}
