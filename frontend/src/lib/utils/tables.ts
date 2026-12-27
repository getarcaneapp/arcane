import { browser } from '$app/env';

import { decodeSort } from '#lib/components/arcane-table/arcane-table.types.svelte.js';
import { TABLE_PAGE_SIZE_ALL, TABLE_PAGE_SIZE_OPTIONS } from '#lib/constants/table-pagination.js';
import userStore from '#lib/stores/user-store.svelte.js';
import type { FilterMap, FilterValue, SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';

const DEFAULT_LIMIT = 20;

function normalizeTablePageSize(limit: unknown): number | undefined {
	const parsed = typeof limit === 'number' ? limit : Number.parseInt(String(limit), 10);

	if (!Number.isFinite(parsed)) return undefined;
	if (parsed === TABLE_PAGE_SIZE_ALL) return parsed;
	return TABLE_PAGE_SIZE_OPTIONS.includes(parsed as (typeof TABLE_PAGE_SIZE_OPTIONS)[number]) ? parsed : undefined;
}

function cloneRequest(options: SearchPaginationSortRequest): SearchPaginationSortRequest {
	return {
		search: options.search,
		filters: options.filters ? { ...options.filters } : undefined,
		pagination: options.pagination ? { ...options.pagination } : undefined,
		sort: options.sort ? { ...options.sort } : undefined,
		includeInternal: options.includeInternal,
		includeHidden: options.includeHidden
	};
}

function buildFilterMap(entries?: Record<string, unknown>): FilterMap {
	const filters: FilterMap = {};
	if (!entries) return filters;

	for (const [id, rawValue] of Object.entries(entries)) {
		let value: unknown = rawValue;
		if (value instanceof Set) {
			value = Array.from(value);
		}

		if (Array.isArray(value)) {
			const entries = value.filter((entry) => entry !== undefined && entry !== null && `${entry}`.trim() !== '');
			if (entries.length === 0) continue;
			filters[id] = entries as FilterValue;
			continue;
		}

		if (value === undefined || value === null) continue;
		if (typeof value === 'string') {
			const trimmed = value.trim();
			if (!trimmed) continue;
			filters[id] = trimmed;
			continue;
		}

		filters[id] = value as FilterValue;
	}

	return filters;
}

function normalizeSearch(value: unknown): string | undefined {
	if (typeof value !== 'string') return undefined;
	const trimmed = value.trim();
	return trimmed.length > 0 ? trimmed : undefined;
}

export function paginateRows<T>(rows: T[], { page, limit }: { page: number; limit: number }) {
	const totalPages = limit > 0 ? Math.ceil(rows.length / limit) : 1;
	const currentPage = Math.min(page, Math.max(1, totalPages));
	return {
		data: limit > 0 ? rows.slice((currentPage - 1) * limit, currentPage * limit) : rows,
		pagination: {
			currentPage,
			totalPages,
			totalItems: rows.length,
			itemsPerPage: limit,
			hasNextPage: currentPage < totalPages
		}
	};
}

export function resolveInitialTableRequest(
	persistKey: string,
	defaults: SearchPaginationSortRequest,
	options: { deferredSortColumns?: readonly string[]; restoreAllPageSize?: boolean } = {}
): SearchPaginationSortRequest {
	const base = cloneRequest(defaults);
	const fallbackLimit = base.pagination?.limit ?? DEFAULT_LIMIT;

	if (!base.pagination) {
		base.pagination = { page: 1, limit: fallbackLimit };
	} else {
		base.pagination = {
			page: base.pagination.page ?? 1,
			limit: base.pagination.limit ?? fallbackLimit
		};
	}

	if (!browser) return base;

	try {
		const current = userStore.current?.preferences?.tablePreferences?.[persistKey] ?? {};

		const filters = buildFilterMap(current.filters);
		if (Object.keys(filters).length > 0) {
			base.filters = filters;
			base.pagination = { ...base.pagination!, page: 1 };
		}

		const search = normalizeSearch(current.search);
		if (search !== undefined) {
			base.search = search;
			base.pagination = { ...base.pagination!, page: 1 };
		}

		let limit = normalizeTablePageSize(current.limit);
		if (limit === TABLE_PAGE_SIZE_ALL && options.restoreAllPageSize === false) {
			limit = fallbackLimit;
		}
		if (limit !== undefined && base.pagination?.limit !== limit) {
			base.pagination = { page: 1, limit };
		}

		const sort = decodeSort(current.sort);
		if (sort && !options.deferredSortColumns?.includes(sort.column)) {
			base.sort = sort;
		}
	} catch {
		return base;
	}

	return base;
}

export function resolveInitialListPageRequest(
	persistKey: string,
	sort: NonNullable<SearchPaginationSortRequest['sort']>,
	limit = 20
): SearchPaginationSortRequest {
	return resolveInitialTableRequest(persistKey, {
		pagination: {
			page: 1,
			limit
		},
		sort
	} satisfies SearchPaginationSortRequest);
}

export function transformPaginationParams(options?: SearchPaginationSortRequest): Record<string, string | number> {
	const params: Record<string, string | number> = {};

	if (!options) return params;

	if (options.search) {
		params['search'] = options.search;
	}

	if (options.pagination) {
		const { page, limit } = options.pagination;
		params['start'] = Math.max(0, (page - 1) * limit);
		params['limit'] = limit;
	}

	if (options.sort) {
		params['sort'] = options.sort.column;
		params['order'] = options.sort.direction;
	}

	if (options.filters) {
		Object.entries(options.filters).forEach(([key, value]) => {
			if (Array.isArray(value)) {
				params[key] = value.join(',');
			} else {
				params[key] = String(value);
			}
		});
	}

	if (typeof options.includeHidden === 'boolean') {
		params['includeHidden'] = String(options.includeHidden);
	}
	if (typeof options.includeInternal === 'boolean') {
		params['includeInternal'] = String(options.includeInternal);
	}

	return params;
}
