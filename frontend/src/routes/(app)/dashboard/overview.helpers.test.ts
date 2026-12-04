import 'temporal-polyfill/global';
import { describe, expect, test } from 'vite-plus/test';

import type { ContainerStatusCounts } from '#lib/types/container.js';
import type { Environment } from '#lib/types/environment.js';
import type { Event } from '#lib/types/event.js';

import { buildAttentionItems, type AttentionItem, type EnvironmentEvent } from './overview.helpers';

const now = Temporal.Instant.from('2026-12-04T12:00:00Z');

const countsOnly: ContainerStatusCounts = {
	runningContainers: 1,
	stoppedContainers: 1,
	totalContainers: 2,
	unhealthyContainers: 0,
	updatesAvailable: 0
};

const localEnvironment: Environment = {
	id: '0',
	name: 'local',
	apiUrl: '',
	status: 'online',
	enabled: true
};

function atMinutesAgo(minutes: number): string {
	return now.subtract({ minutes }).toString();
}

function containerEvent(input: {
	type: string;
	resourceId: string;
	name: string;
	minutesAgo: number;
	exitCode?: string;
}): EnvironmentEvent {
	const timestamp = atMinutesAgo(input.minutesAgo);
	const metadata: Event['metadata'] = { name: input.name };
	if (input.exitCode !== undefined) {
		metadata['exitCode'] = input.exitCode;
	}
	return {
		environmentId: '0',
		event: {
			id: `${input.type}-${input.resourceId}-${timestamp}`,
			type: input.type,
			severity: 'warning',
			title: input.type,
			resourceType: 'container',
			resourceId: input.resourceId,
			resourceName: input.name,
			environmentId: '0',
			metadata,
			timestamp,
			createdAt: timestamp
		}
	};
}

function eventItems(events: EnvironmentEvent[]): AttentionItem[] {
	return buildAttentionItems({
		environments: [localEnvironment],
		containers: new Map([['0', countsOnly]]),
		images: new Map(),
		events,
		findings: [],
		disk: new Map(),
		jobs: [],
		activityGroups: [],
		expiringApiKeys: [],
		versions: new Map(),
		upgradable: new Set(),
		now
	}).filter((item) => item.key.startsWith('event:'));
}

describe('containerEventItems', () => {
	test('keeps a non-zero exit die', () => {
		const items = eventItems([
			containerEvent({
				type: 'container.die',
				resourceId: 'crashed',
				name: 'api',
				minutesAgo: 5,
				exitCode: '1'
			})
		]);

		expect(items.map((item) => item.key)).toEqual(['event:0:crashed']);
		expect(items[0]?.title).toContain('api');
		expect(items[0]?.title).toContain('1');
	});

	test('drops a die once a later start recovers the container', () => {
		const items = eventItems([
			containerEvent({
				type: 'container.die',
				resourceId: 'web',
				name: 'web',
				minutesAgo: 6,
				exitCode: '1'
			}),
			containerEvent({ type: 'container.start', resourceId: 'web', name: 'web', minutesAgo: 4 })
		]);

		expect(items).toEqual([]);
	});

	test('drops a die once a later delete removes the container', () => {
		const items = eventItems([
			containerEvent({
				type: 'container.die',
				resourceId: 'job',
				name: 'FORGEJO-ACTIONS-TASK-1',
				minutesAgo: 3,
				exitCode: '137'
			}),
			containerEvent({
				type: 'container.delete',
				resourceId: 'job',
				name: 'FORGEJO-ACTIONS-TASK-1',
				minutesAgo: 2
			})
		]);

		expect(items).toEqual([]);
	});

	test('keeps a crashed container that was not deleted', () => {
		const items = eventItems([
			containerEvent({
				type: 'container.die',
				resourceId: 'crashed',
				name: 'api',
				minutesAgo: 20,
				exitCode: '1'
			}),
			containerEvent({
				type: 'container.die',
				resourceId: 'job',
				name: 'FORGEJO-ACTIONS-TASK-1',
				minutesAgo: 5,
				exitCode: '137'
			}),
			containerEvent({
				type: 'container.delete',
				resourceId: 'job',
				name: 'FORGEJO-ACTIONS-TASK-1',
				minutesAgo: 4
			})
		]);

		expect(items.map((item) => item.key)).toEqual(['event:0:crashed']);
		expect(items[0]?.title).toContain('api');
		expect(items[0]?.title).toContain('1');
	});
});
