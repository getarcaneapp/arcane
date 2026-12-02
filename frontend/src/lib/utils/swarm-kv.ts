import type { QueryClient } from '@tanstack/svelte-query';

import { LockIcon, TemplateIcon, type IconType } from '#lib/icons/index.js';
import { m } from '#lib/paraglide/messages.js';
import { queryKeys } from '#lib/query/query-keys.js';
import { swarmEnvironmentsQuery, swarmKvListQuery } from '#lib/query/swarm.js';
import { swarmService } from '#lib/services/swarm-service.js';
import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import type { SwarmKvKind, SwarmKvSummary } from '#lib/types/ui/swarm.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import type { EnvironmentRow } from '#lib/utils/environments.js';
import { resolveInitialListPageRequest } from '#lib/utils/tables.js';
import { tryCatch } from '#lib/utils/try-catch.js';

export type KvTableResource<T extends { id: string; createdAt: string; updatedAt: string }> = {
	persistKey: string;
	permissions: Record<'read' | 'delete', string>;
	icon: IconType;
	resource: () => string;
	deleteConfirm: (name: string) => string;
	deleteSuccess: (name: string) => string;
	deleteFailed: (name: string) => string;
	name: (item: T) => string;
	labels: (item: T) => Record<string, string> | null | undefined;
	driver?: { value: (item: T) => string; sortable: boolean };
	mobileFields: ('id' | 'driver' | 'labels')[];
	remove: (item: EnvironmentRow<T>) => Promise<unknown>;
	listKey: (scope: string) => readonly unknown[];
};

export type SwarmKvResource = KvTableResource<SwarmKvSummary> & {
	kind: SwarmKvKind;
	permissions: Record<'list' | 'read' | 'create' | 'update' | 'delete', string>;
	title: () => string;
	subtitle: () => string;
	createLabel: () => string;
	editTitle: () => string;
	namePlaceholder: () => string;
	nameLocked: () => string;
	nameRequired: () => string;
	immutableNotice: () => string;
	createSuccess: (name: string) => string;
	createFailed: () => string;
};

export const swarmKvResources: Record<SwarmKvKind, SwarmKvResource> = {
	secrets: {
		kind: 'secrets',
		persistKey: 'arcane-swarm-secrets-table',
		permissions: {
			list: 'swarm-secrets:list',
			read: 'swarm-secrets:read',
			create: 'swarm-secrets:create',
			update: 'swarm-secrets:update',
			delete: 'swarm-secrets:delete'
		},
		icon: LockIcon,
		resource: m.swarm_secret,
		title: m.swarm_secrets_title,
		subtitle: m.swarm_secrets_subtitle,
		createLabel: m.create_secret,
		editTitle: m.swarm_secrets_edit_title,
		namePlaceholder: m.swarm_secrets_name_placeholder,
		nameLocked: m.swarm_secrets_name_locked,
		nameRequired: m.swarm_secrets_name_required,
		immutableNotice: m.swarm_secrets_immutable_notice,
		createSuccess: (name) => m.swarm_secrets_create_success({ name }),
		createFailed: m.swarm_secrets_create_failed,
		deleteConfirm: (name) => m.swarm_secrets_delete_confirm({ name }),
		deleteSuccess: (name) => m.swarm_secrets_delete_success({ name }),
		deleteFailed: (name) => m.swarm_secrets_delete_failed({ name }),
		name: (item) => item.spec.Name,
		labels: (item) => item.spec.Labels,
		driver: { value: (item) => item.spec.Driver?.Name ?? '', sortable: false },
		mobileFields: ['labels'],
		remove: (item) => swarmService.removeKvItem('secrets', item.id, item.environmentId),
		listKey: (scope) => queryKeys.swarm.listPrefix(scope, 'secrets')
	},
	configs: {
		kind: 'configs',
		persistKey: 'arcane-swarm-configs-table',
		permissions: {
			list: 'swarm-configs:list',
			read: 'swarm-configs:read',
			create: 'swarm-configs:create',
			update: 'swarm-configs:update',
			delete: 'swarm-configs:delete'
		},
		icon: TemplateIcon,
		resource: m.swarm_config,
		title: m.swarm_configs_title,
		subtitle: m.swarm_configs_subtitle,
		createLabel: m.create_config,
		editTitle: m.swarm_configs_edit_title,
		namePlaceholder: m.swarm_configs_name_placeholder,
		nameLocked: m.swarm_configs_name_locked,
		nameRequired: m.swarm_configs_name_required,
		immutableNotice: m.swarm_configs_immutable_notice,
		createSuccess: (name) => m.swarm_configs_create_success({ name }),
		createFailed: m.swarm_configs_create_failed,
		deleteConfirm: (name) => m.swarm_configs_delete_confirm({ name }),
		deleteSuccess: (name) => m.swarm_configs_delete_success({ name }),
		deleteFailed: (name) => m.swarm_configs_delete_failed({ name }),
		name: (item) => item.spec.Name,
		labels: (item) => item.spec.Labels,
		mobileFields: ['labels'],
		remove: (item) => swarmService.removeKvItem('configs', item.id, item.environmentId),
		listKey: (scope) => queryKeys.swarm.listPrefix(scope, 'configs')
	}
};

export function decodeBase64ToText(base64Value: string): string {
	try {
		const binary = atob(base64Value);
		const bytes = Uint8Array.from(binary, (char) => char.charCodeAt(0));
		return new TextDecoder().decode(bytes);
	} catch {
		return '';
	}
}

export function encodeTextToBase64(value: string): string {
	const bytes = new TextEncoder().encode(value);
	let binary = '';
	for (const byte of bytes) {
		binary += String.fromCharCode(byte);
	}
	return btoa(binary);
}

export async function loadSwarmKvPage(parent: () => Promise<{ queryClient: QueryClient }>, kind: SwarmKvKind) {
	const [{ queryClient }] = await Promise.all([parent(), environmentStore.ready]);
	const resource = swarmKvResources[kind];
	const requestOptions = resolveInitialListPageRequest(resource.persistKey, {
		column: 'name',
		direction: 'asc'
	});

	const swarm = await tryCatch(queryClient.query(swarmEnvironmentsQuery(resource.permissions.list)));
	if (swarm.error !== null) {
		throwPageLoadError(swarm.error, m.common_load_failed({ resource: resource.title() }));
	}
	const items = await tryCatch(queryClient.query(swarmKvListQuery(swarm.data, resource.kind, requestOptions)));
	if (items.error !== null) {
		throwPageLoadError(items.error, m.common_load_failed({ resource: resource.title() }));
	}

	return {
		swarm: swarm.data,
		items: items.data,
		requestOptions
	};
}
