import type { ResolvedPathname } from '$app/types';

import {
	filterByPermissions,
	getPodmanNavigationItems,
	getSwarmNavigationItems,
	navigationItems,
	type NavigationAccess,
	type NavigationItem
} from '#lib/config/navigation-config.js';
import { m } from '#lib/paraglide/messages.js';
import userStore from '#lib/stores/user-store.svelte.js';
import { saveUserPreferences } from '#lib/utils/user-preferences.js';

export type SidebarEntry = {
	url: ResolvedPathname;
	hidden: boolean;
	shown: NavigationItem[];
};

export type SidebarSection = {
	id: string;
	label: string;
	available: boolean;
	entries: SidebarEntry[];
};

const SECTIONS = [
	{ id: 'overview', label: m.sidebar_overview, items: navigationItems.overviewItems },
	{ id: 'deploy', label: m.deploy, items: navigationItems.deployItems },
	{ id: 'resources', label: m.resources, items: navigationItems.resourceItems },
	{ id: 'swarm', label: m.swarm, items: navigationItems.swarmItems },
	{ id: 'podman', label: m.podman, items: navigationItems.podmanItems },
	{ id: 'administration', label: m.sidebar_administration, items: navigationItems.adminItems }
];

const RUNTIME_ITEMS = new Set([...navigationItems.swarmItems, ...navigationItems.podmanItems]);

export function getSidebarSections(access: NavigationAccess): SidebarSection[] {
	const layout = userStore.current?.preferences?.sidebarLayout;
	const saved = new Map((layout?.sections ?? []).map((section) => [section.id, section.items]));
	const hidden = new Set(layout?.hidden);
	const activeRuntimeItems = new Set([
		...getSwarmNavigationItems(access.swarmEnabled),
		...getPodmanNavigationItems(access.podmanStatuses ?? {})
	]);

	const entries = new Map<string, SidebarEntry>();
	for (const item of SECTIONS.flatMap((section) => section.items)) {
		const active = !RUNTIME_ITEMS.has(item) || activeRuntimeItems.has(item);
		entries.set(item.url, {
			url: item.url,
			hidden: hidden.has(item.url),
			shown: active ? filterByPermissions([item], access.user ?? null, access.accessManifest) : []
		});
	}

	const sectionByUrl = new Map(SECTIONS.flatMap((section) => section.items.map((item) => [item.url as string, section.id])));
	for (const { id } of SECTIONS) {
		for (const url of saved.get(id) ?? []) sectionByUrl.set(url, id);
	}

	const order = new Set([...saved.keys(), ...SECTIONS.map((section) => section.id)]);
	return [...order].flatMap((id) => {
		const section = SECTIONS.find((candidate) => candidate.id === id);
		if (!section) return [];
		const urls = new Set([...(saved.get(id) ?? []), ...section.items.map((item) => item.url)]);
		return {
			id,
			label: section.label(),
			available: section.items.some((item) => entries.get(item.url)?.shown.length),
			entries: [...urls].filter((url) => sectionByUrl.get(url) === id).flatMap((url) => entries.get(url) ?? [])
		};
	});
}

export function getShownSidebarSections(access: NavigationAccess): { id: string; label: string; items: NavigationItem[] }[] {
	return getSidebarSections(access)
		.map(({ id, label, entries }) => ({
			id,
			label,
			items: entries.filter((entry) => !entry.hidden).flatMap((entry) => entry.shown)
		}))
		.filter((section) => section.items.length > 0);
}

export function moveSidebarSection(sections: SidebarSection[], id: string, beforeId?: string): SidebarSection[] {
	const moved = sections.find((section) => section.id === id);
	if (!moved || id === beforeId) return sections;
	const rest = sections.filter((section) => section.id !== id);
	const index = rest.findIndex((section) => section.id === beforeId);
	return rest.toSpliced(index === -1 ? rest.length : index, 0, moved);
}

export function moveSidebarEntry(
	sections: SidebarSection[],
	url: string,
	sectionId: string,
	beforeUrl?: string
): SidebarSection[] {
	const moved = sections.flatMap((section) => section.entries).find((entry) => entry.url === url);
	if (!moved || url === beforeUrl) return sections;
	return sections.map((section) => {
		const rest = section.entries.filter((entry) => entry.url !== url);
		if (section.id !== sectionId) return { ...section, entries: rest };
		const index = rest.findIndex((entry) => entry.url === beforeUrl);
		return { ...section, entries: rest.toSpliced(index === -1 ? rest.length : index, 0, moved) };
	});
}

export function setSidebarEntriesHidden(sections: SidebarSection[], urls: string[], hidden: boolean): SidebarSection[] {
	return sections.map((section) => ({
		...section,
		entries: section.entries.map((entry) => (urls.includes(entry.url) ? { ...entry, hidden } : entry))
	}));
}

export function saveSidebarSections(sections: SidebarSection[]): void {
	void saveUserPreferences({
		sidebarLayout: {
			sections: sections.map(({ id, entries }) => ({ id, items: entries.map((entry) => entry.url) })),
			hidden: sections.flatMap(({ entries }) => entries.filter((entry) => entry.hidden).map((entry) => entry.url))
		}
	});
}
