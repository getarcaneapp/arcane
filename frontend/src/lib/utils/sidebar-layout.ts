import { resolve } from '$app/paths';
import type { ResolvedPathname } from '$app/types';

import {
	filterByPermissions,
	getNavigationItems,
	getPodmanNavigationItems,
	getSwarmNavigationItems,
	type NavigationAccess,
	type NavigationItem,
	type NavigationSections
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

const PLUGINS_URL = resolve('/(app)/plugins');

const createSections = (navigationItems: NavigationSections) => [
	{ id: 'overview', label: m.sidebar_overview, items: navigationItems.overviewItems },
	{ id: 'deploy', label: m.deploy, items: navigationItems.deployItems },
	{ id: 'resources', label: m.resources, items: navigationItems.resourceItems },
	{ id: 'swarm', label: m.swarm, items: navigationItems.swarmItems },
	{ id: 'podman', label: m.podman, items: navigationItems.podmanItems },
	{
		id: 'plugins',
		label: m.plugins_preview,
		items: navigationItems.adminItems
			.filter((item) => item.url === PLUGINS_URL)
			.map((item) => ({ ...item, title: m.manage() }))
	},
	{
		id: 'administration',
		label: m.sidebar_administration,
		items: navigationItems.adminItems.filter((item) => item.url !== PLUGINS_URL)
	}
];

function withoutPluginEnvironment(url: string): string {
	return url.startsWith(`${PLUGINS_URL}/`) ? url.split('?', 1)[0]! : url;
}

export function getSidebarSections(access: NavigationAccess): SidebarSection[] {
	const navigationItems = getNavigationItems();
	const sections = createSections(navigationItems);
	const runtimeItems = new Set([...navigationItems.swarmItems, ...navigationItems.podmanItems]);
	const layout = userStore.current?.preferences?.sidebarLayout;
	const savedHidden = new Set(layout?.hidden);
	const saved = new Map(
		(layout?.sections ?? []).map((section) => [section.id, section.items.map(withoutPluginEnvironment)])
	);
	const visible = new Set(
		(layout?.sections ?? [])
			.flatMap((section) => section.items)
			.filter((url) => !savedHidden.has(url))
			.map(withoutPluginEnvironment)
	);
	const hidden = new Set([...savedHidden].map(withoutPluginEnvironment).filter((url) => !visible.has(url)));
	const activeRuntimeItems = new Set([
		...getSwarmNavigationItems(access.swarmEnabled),
		...getPodmanNavigationItems(access.podmanStatuses ?? {})
	]);

	const available = sections.map((section) =>
		section.id === 'plugins' ? { ...section, items: [...section.items, ...(access.pluginItems ?? [])] } : section
	);

	const entries = new Map<string, SidebarEntry>();
	// Keep the saved place of plugin pages that are loading, filtered out or unavailable.
	for (const url of [...saved.values()].flat()) {
		if (url.startsWith(`${PLUGINS_URL}/`)) {
			entries.set(url, { url: url as ResolvedPathname, hidden: hidden.has(url), shown: [] });
		}
	}
	for (const item of available.flatMap((section) => section.items)) {
		const active = !runtimeItems.has(item) || activeRuntimeItems.has(item);
		entries.set(item.url, {
			url: item.url,
			hidden: hidden.has(item.url),
			shown: active ? filterByPermissions([item], access.user ?? null, access.accessManifest) : []
		});
	}

	const sectionByUrl = new Map(
		available.flatMap((section) => section.items.map((item) => [item.url as string, section.id]))
	);
	for (const { id } of sections) {
		for (const url of saved.get(id) ?? []) sectionByUrl.set(url, id);
	}

	const order = new Set([...saved.keys(), ...sections.map((section) => section.id)]);
	return [...order].flatMap((id) => {
		const section = available.find((candidate) => candidate.id === id);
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

export function getShownSidebarSections(
	access: NavigationAccess
): { id: string; label: string; items: NavigationItem[] }[] {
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
