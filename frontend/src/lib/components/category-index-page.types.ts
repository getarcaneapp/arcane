import type { Component } from 'svelte';

import type { SettingMetadata } from '#lib/types/api.js';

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
