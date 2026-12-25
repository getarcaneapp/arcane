import type { CreateQueryOptions, QueryKey } from '@tanstack/svelte-query';

import { environmentStore } from '#lib/stores/environment.store.svelte.js';
import type { SearchPaginationSortRequest } from '#lib/types/ui/pagination.js';

export class ResourceListPageState<TReq extends SearchPaginationSortRequest> {
	isCreateDialogOpen = $state(false);
	scope = $derived(environmentStore.shownKey);
	// A pick must not carry over to environments the list no longer shows.
	selectedIds = $derived.by<string[]>(() => {
		void this.scope;
		return [];
	});

	#options = $state.raw() as TReq;
	#page = $derived.by(() => {
		void this.scope;
		return 1;
	});
	#requestOptions = $derived.by((): TReq => {
		const options = this.#options;
		if (!options.pagination || options.pagination.page === this.#page) return options;
		return { ...options, pagination: { ...options.pagination, page: this.#page } };
	});

	constructor(requestOptions: TReq) {
		this.requestOptions = requestOptions;
	}

	get requestOptions(): TReq {
		return this.#requestOptions;
	}

	set requestOptions(options: TReq) {
		this.#options = options;
		this.#page = options.pagination?.page ?? 1;
	}
}

export function scopedQueryOptions<TQueryFnData, TError = Error, TQueryKey extends QueryKey = QueryKey>(
	scope: string,
	options: Omit<CreateQueryOptions<TQueryFnData, TError, TQueryFnData, TQueryKey>, 'placeholderData' | 'select'>
) {
	return {
		...options,
		placeholderData: (previous: TQueryFnData | undefined, query?: { queryKey: readonly unknown[] }) =>
			query?.queryKey[1] === scope ? previous : undefined,
		select: (value: TQueryFnData) => ({ envId: scope, value })
	};
}
