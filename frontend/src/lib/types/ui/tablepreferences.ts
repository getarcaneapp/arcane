import type { ColumnFiltersState } from '@tanstack/table-core';

import type { FilterMap } from './pagination';

export type PersistedPreferencesSnapshot = {
	hiddenColumns: string[];
	shownColumns: string[];
	restoredFilters: ColumnFiltersState;
	filtersMap: FilterMap;
	search: string;
	sort?: { column: string; direction: 'asc' | 'desc' };
	limit: number;
	mobileVisibility?: Record<string, boolean>;
	viewMode?: 'list' | 'grid';
	customSettings?: Record<string, unknown>;
};
