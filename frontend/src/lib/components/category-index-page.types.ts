import type { SettingMetadata } from '@getarcaneapp/types';
import type { Component } from 'svelte';

export interface NormalizedCategory {
	id: string;
	title: string;
	description: string;
	icon: Component;
	href: string;
	matchingItems?: SettingMetadata[];
}

export interface CategoryGroup {
	id: string;
	title?: string;
	categories: NormalizedCategory[];
}
