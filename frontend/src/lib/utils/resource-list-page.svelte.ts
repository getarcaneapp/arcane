import type { CreateQueryOptions, QueryKey } from '@tanstack/svelte-query';
import { watch } from 'runed';

import { environmentStore } from '#lib/stores/environment.store.svelte.js';

export class ResourceListPageState<TReq> {
	requestOptions = $state() as TReq;
	selectedIds = $state<string[]>([]);
	isCreateDialogOpen = $state(false);
	scope = $derived(environmentStore.shownKey);

	constructor(requestOptions: TReq) {
		this.requestOptions = requestOptions;
		// A pick must not carry over to environments the list no longer shows.
		watch(
			() => this.scope,
			() => {
				this.selectedIds = [];
			},
			{ lazy: true }
		);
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
