import type { ColumnFiltersState, ColumnVisibilityState, RowData } from '@tanstack/table-core';
import { createContext, type Snippet } from 'svelte';
import type { Component } from 'svelte';

import type { IconType } from '#lib/icons/index.js';

import type { ArcaneColumn, ArcaneFilterFn, ArcaneRow } from './table-features';

export interface FilterOption {
	value: string | boolean;
	label: string;
	icon?: Component;
	dotClass?: string;
}

export type FieldSpec = {
	id: string;
	label: string;
	defaultVisible?: boolean;
};

export type MobileFieldVisibility = Record<string, boolean>;
export type SortDirection = 'asc' | 'desc';
export type SortPreference = [string, SortDirection];
export type SortState = { column: string; direction: SortDirection };
export type TableViewMode = 'list' | 'grid';

export type ColumnWidth = 'auto' | 'min' | 'max' | number;
export type ColumnAlign = 'left' | 'center' | 'right';
export type CardSlot = 'title' | 'context' | 'badge' | 'meter' | 'field' | 'footer' | 'footerEnd' | 'hidden';

export type ColumnSpec<T extends RowData> = {
	accessorKey?: keyof T & string;
	accessorFn?: (row: T) => unknown;
	id?: string;
	title: string;
	hidden?: boolean;
	sortable?: boolean;
	clientSort?: boolean;
	cell?: Snippet<[{ row: ArcaneRow<T>; item: T; value: unknown; view: TableViewMode }]>;
	cellComponent?: Component<{ value: unknown }>;
	header?: Snippet<[{ column: ArcaneColumn<T>; title: string; class?: string }]>;
	class?: string;
	filterFn?: ArcaneFilterFn<T>;
	filterOptions?: FilterOption[];
	width?: ColumnWidth;
	align?: ColumnAlign;
	truncate?: boolean;
	card?: CardSlot;
	cardIcon?: IconType;
	cardLabel?: boolean;
};

/** Column IDs whose saved visibility is `visible`; shown IDs matter for columns hidden by default. */
export function encodeVisibility(visibility: ColumnVisibilityState, visible: boolean): string[] {
	return Object.entries(visibility).flatMap(([id, value]) => (value === visible ? [id] : []));
}

export function applyVisibilityPatch(target: ColumnVisibilityState, ids: string[], visible: boolean) {
	for (const id of ids) {
		target[id] = visible;
	}
}

export function encodeFilters(filters: ColumnFiltersState): Record<string, unknown> {
	const out: Record<string, unknown> = {};
	for (const f of filters ?? []) {
		out[f.id] = f.value;
	}
	return out;
}

export function decodeFilters(filters?: Record<string, unknown>): ColumnFiltersState {
	if (!filters) return [];
	return Object.entries(filters).map(([id, value]) => ({ id, value }));
}

export function encodeSort(sort?: SortState): SortState | undefined {
	if (!sort?.column) return undefined;
	return { column: sort.column, direction: sort.direction };
}

export function decodeSort(value: unknown): SortState | undefined {
	if (!value || typeof value !== 'object') return undefined;
	const candidate = value as { column?: unknown; direction?: unknown };
	if (typeof candidate.column !== 'string' || !candidate.column) return undefined;
	if (candidate.direction !== 'asc' && candidate.direction !== 'desc') return undefined;
	return { column: candidate.column, direction: candidate.direction };
}

export function buildMobileVisibility(fields: FieldSpec[], persisted?: Record<string, boolean>): Record<string, boolean> {
	const visibility: Record<string, boolean> = {};
	for (const field of fields) {
		visibility[field.id] = field.defaultVisible ?? true;
	}
	if (persisted) {
		for (const [id, visible] of Object.entries(persisted)) {
			if (typeof visible === 'boolean') {
				visibility[id] = visible;
			}
		}
	}
	return visibility;
}

export type BulkAction = {
	id: string;
	label: string;
	action:
		| 'base'
		| 'start'
		| 'stop'
		| 'restart'
		| 'remove'
		| 'deploy'
		| 'redeploy'
		| 'up'
		| 'down'
		| 'prune'
		| 'archive'
		| 'update'
		| 'pull';
	onclick: (ids: string[]) => void;
	disabled?: boolean;
	disabledReason?: string;
	loading?: boolean;
	icon?: Component;
};

export type GroupedData<T> = {
	groupName: string;
	/** Display text when groupName is an opaque key. */
	label?: string;
	items: T[];
};

export type GroupSelectionState = 'none' | 'some' | 'all';

export type SelectionModifiers = { shiftKey: boolean };

export interface MobileRowSelection {
	readonly enabled: boolean;
	isSelected: (id: string) => boolean;
	toggle: (id: string, selected: boolean, modifiers?: SelectionModifiers) => void;
}

export const [getMobileRowSelection, setMobileRowSelection, hasMobileRowSelection] = createContext<MobileRowSelection>();

export function shouldIgnoreTableRowClick(event: MouseEvent): boolean {
	const target = event.target as HTMLElement | null;
	return !!target?.closest('a, button, input, [role="checkbox"], [data-slot="checkbox"], [data-row-select-ignore]');
}
