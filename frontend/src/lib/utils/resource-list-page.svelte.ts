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

	#request = $state.raw() as { scope: string; options: TReq };
	#requestOptions = $derived.by((): TReq => {
		const { scope, options } = this.#request;
		if (scope === this.scope || !options.pagination) return options;
		return { ...options, pagination: { ...options.pagination, page: 1 } };
	});

	constructor(requestOptions: TReq) {
		this.requestOptions = requestOptions;
	}

	get requestOptions(): TReq {
		return this.#requestOptions;
	}

	set requestOptions(options: TReq) {
		this.#request = { scope: this.scope, options };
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
