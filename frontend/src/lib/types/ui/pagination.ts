import type { PaginationResponse } from '@getarcaneapp/types';

export type PaginationRequest = {
	page: number;
	limit: number;
};

export type SortRequest = {
	column: string;
	direction: 'asc' | 'desc';
};

export type FilterValue = string | number | boolean | (string | number | boolean)[];
export type FilterMap = Record<string, FilterValue>;

export type SearchPaginationSortRequest = {
	search?: string;
	pagination?: PaginationRequest;
	sort?: SortRequest;
	filters?: FilterMap;
	includeInternal?: boolean;
	includeHidden?: boolean;
};

export type Paginated<T> = {
	data: T[];
	pagination: PaginationResponse;
};

export type PaginatedWithCounts<T, C> = Paginated<T> & {
	counts: C;
};
