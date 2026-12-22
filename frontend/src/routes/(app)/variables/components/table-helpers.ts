import { mode } from 'mode-watcher';

import userStore from '#lib/stores/user-store.svelte.js';
import type { Paginated } from '#lib/types/base.js';
import type { Environment } from '#lib/types/environment.js';
import type { ProviderDefinition } from '#lib/types/provider.js';
import { GLOBAL_SCOPE } from '#lib/types/role.js';
import type { SortRequest } from '#lib/types/ui/pagination.js';
import { hasAnyPermission } from '#lib/utils/auth.js';
import { instantEpochMilliseconds } from '#lib/utils/formatting.js';
import { resolveIconPreviewUrl } from '#lib/utils/well-known-labels.js';

type Comparator<T> = (a: T, b: T) => number;

export function hasVariableMutatePermission(): boolean {
	return hasAnyPermission(['variables:update', 'variables:delete'], GLOBAL_SCOPE);
}

export function providerIconUrl({ icon = '', iconLight = '', iconDark = '' }: ProviderDefinition): string | null {
	const catalog = userStore.current?.preferences?.iconCatalog ?? 'selfhst';
	if (!iconLight && !iconDark) return resolveIconPreviewUrl(icon, '', catalog);
	if (mode.current === 'light') return resolveIconPreviewUrl(iconDark || icon || iconLight, 'dark', catalog);
	return resolveIconPreviewUrl(iconLight || icon || iconDark, 'light', catalog);
}

export function environmentNameMap(environments: Environment[]): Map<string, string> {
	return new Map(environments.map((environment) => [environment.id, environment.name]));
}

export function sortRows<T>(list: T[], sort: SortRequest | undefined, comparators: Record<string, Comparator<T>>): T[] {
	const compare = sort ? comparators[sort.column] : undefined;
	if (!compare) return list;
	list.sort(compare);
	if (sort?.direction === 'desc') list.reverse();
	return list;
}

export function byTimestamp<T>(getTimestamp: (item: T) => string | undefined): Comparator<T> {
	const cache = new Map<T, number>();
	function epochMs(item: T): number {
		let ms = cache.get(item);
		if (ms === undefined) {
			const timestamp = getTimestamp(item);
			ms = timestamp ? (instantEpochMilliseconds(timestamp) ?? 0) : 0;
			cache.set(item, ms);
		}
		return ms;
	}
	return (a, b) => epochMs(a) - epochMs(b);
}

export function singlePageTableData<T>(items: T[]): Paginated<T> {
	return {
		data: items,
		pagination: {
			totalPages: 1,
			totalItems: items.length,
			currentPage: 1,
			itemsPerPage: Math.max(items.length, 1)
		}
	};
}
