import type { SearchPaginationSortRequest } from './pagination';

export type ContainerListRequestOptions = SearchPaginationSortRequest & {
	groupByProject?: boolean;
};
