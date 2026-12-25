import { browser } from '$app/env';
import { toast } from 'svelte-sonner';

import { m } from '#lib/paraglide/messages.js';
import { userService } from '#lib/services/user-service.js';
import userStore from '#lib/stores/user-store.svelte.js';
import type {
	ActivityCenterLayout,
	DeployOptionsPreferences,
	DeployPullPolicy,
	EnvironmentsBoardViewPref,
	LogPreferences,
	TablePreferences,
	User,
	UserPreferences
} from '#lib/types/user.js';
import { tryCatch, trySync } from '#lib/utils/try-catch.js';

let saves = Promise.resolve();
// The user as last saved, and the changes still waiting to save, in order.
let confirmed: User | undefined;
const pending: Partial<UserPreferences>[] = [];
let migratedUserId: string | null = null;
let migratingUserId: string | null = null;
let syncUserCache: ((user: User) => void) | null = null;

export function registerUserCacheSync(fn: (user: User) => void): void {
	syncUserCache = fn;
}

export interface PreferenceState<T> {
	current: T;
}

function mergePreferences(base: UserPreferences | undefined, patch: Partial<UserPreferences>): UserPreferences {
	const merged: UserPreferences = { ...base, ...patch };
	if (patch.tablePreferences) {
		merged.tablePreferences = { ...base?.tablePreferences, ...patch.tablePreferences };
	}
	if (patch.splitPaneSizes) {
		merged.splitPaneSizes = { ...base?.splitPaneSizes, ...patch.splitPaneSizes };
	}
	return merged;
}

/**
 * Applies preferences to the current user at once, then saves them in order, so a quick follow-up
 * change builds on this one. After each save the user is the saved one plus the changes still
 * waiting; a failed change is dropped and its error shown. Resolves to true if persisted.
 */
export function saveUserPreferences(patch: Partial<UserPreferences>): Promise<boolean> {
	const current = userStore.current;
	if (!current) return Promise.resolve(false);
	if (pending.length === 0) confirmed = current;
	pending.push(patch);
	const optimistic: User = { ...current, preferences: mergePreferences(current.preferences, patch) };
	void userStore.setUser(optimistic);
	syncUserCache?.(optimistic);
	// A save is dropped, store update included, once its user has signed out or another has signed in.
	const signedIn = () => userStore.current?.id === current.id;
	const save = saves.then(async (): Promise<boolean> => {
		if (!signedIn()) {
			pending.shift();
			return false;
		}
		const updated = await tryCatch(userService.updateMyProfile({ preferences: patch }));
		pending.shift();
		if (!signedIn()) return false;
		let succeeded = false;
		if (updated.error !== null) {
			const error = updated.error;

			toast.error(
				error instanceof Error ? error.message : m.common_update_failed({ resource: m.account_preferences() })
			);
		} else {
			confirmed = updated.data;
			succeeded = true;
		}
		const saved = confirmed ?? current;
		const nextUser: User = {
			...saved,
			preferences: pending.reduce<UserPreferences>((acc, item) => mergePreferences(acc, item), saved.preferences ?? {})
		};
		await userStore.setUser(nextUser);
		syncUserCache?.(nextUser);
		return succeeded;
	});
	// One failed save must not stop the ones queued after it.
	saves = save.then(
		() => undefined,
		() => undefined
	);
	return save;
}

export function userPreferenceState<K extends keyof UserPreferences>(
	key: K,
	defaultValue: NonNullable<UserPreferences[K]>
): PreferenceState<NonNullable<UserPreferences[K]>> {
	return {
		get current() {
			const value = userStore.current?.preferences?.[key];
			return (value ?? defaultValue) as NonNullable<UserPreferences[K]>;
		},
		set current(value: NonNullable<UserPreferences[K]>) {
			void saveUserPreferences({ [key]: value } as Partial<UserPreferences>);
		}
	};
}

function sanitizeTablePreferences(value: TablePreferences): TablePreferences {
	const cleaned: TablePreferences = {};
	for (const key of ['hiddenColumns', 'shownColumns'] as const) {
		const columns = value[key];
		if (!Array.isArray(columns)) continue;
		const ids = columns.filter((entry): entry is string => typeof entry === 'string');
		if (ids.length > 0) cleaned[key] = ids;
	}
	if (value.filters && typeof value.filters === 'object' && !Array.isArray(value.filters)) {
		const entries = Object.entries(value.filters).filter(([, entry]) => entry !== undefined && entry !== null);
		if (entries.length > 0) cleaned.filters = Object.fromEntries(entries);
	}
	if (typeof value.search === 'string' && value.search.length > 0) cleaned.search = value.search;
	if (
		value.sort &&
		typeof value.sort === 'object' &&
		typeof value.sort.column === 'string' &&
		value.sort.column.length > 0 &&
		(value.sort.direction === 'asc' || value.sort.direction === 'desc')
	) {
		cleaned.sort = { column: value.sort.column, direction: value.sort.direction };
	}
	if (typeof value.limit === 'number' && Number.isFinite(value.limit)) cleaned.limit = Math.trunc(value.limit);
	if (value.mobileVisibility && typeof value.mobileVisibility === 'object' && !Array.isArray(value.mobileVisibility)) {
		const entries = Object.entries(value.mobileVisibility).filter(([, visible]) => typeof visible === 'boolean');
		if (entries.length > 0) cleaned.mobileVisibility = Object.fromEntries(entries);
	}
	if (value.viewMode === 'list' || value.viewMode === 'grid') cleaned.viewMode = value.viewMode;
	if (
		value.custom &&
		typeof value.custom === 'object' &&
		!Array.isArray(value.custom) &&
		Object.keys(value.custom).length > 0
	) {
		cleaned.custom = value.custom;
	}
	return cleaned;
}

function convertLegacyTablePreferences(raw: Record<string, unknown>): TablePreferences {
	const converted: TablePreferences = {};
	if (Array.isArray(raw['v'])) {
		converted.hiddenColumns = raw['v'].filter((entry): entry is string => typeof entry === 'string');
	}
	if (Array.isArray(raw['f'])) {
		const filters: Record<string, unknown> = {};
		for (const pair of raw['f']) {
			if (Array.isArray(pair) && pair.length === 2 && typeof pair[0] === 'string') {
				filters[pair[0]] = pair[1];
			}
		}
		if (Object.keys(filters).length > 0) converted.filters = filters;
	}
	if (typeof raw['g'] === 'string' && raw['g'].length > 0) {
		converted.search = raw['g'];
	}
	if (
		Array.isArray(raw['s']) &&
		raw['s'].length === 2 &&
		typeof raw['s'][0] === 'string' &&
		(raw['s'][1] === 'asc' || raw['s'][1] === 'desc')
	) {
		converted.sort = { column: raw['s'][0], direction: raw['s'][1] };
	}
	if (typeof raw['l'] === 'number' && Number.isFinite(raw['l'])) {
		converted.limit = Math.trunc(raw['l']);
	}
	if (Array.isArray(raw['m'])) {
		const mobileVisibility: Record<string, boolean> = {};
		for (const entry of raw['m']) {
			if (typeof entry !== 'string' || entry.length === 0) continue;
			if (entry.startsWith('-')) {
				mobileVisibility[entry.slice(1)] = false;
			} else {
				mobileVisibility[entry] = true;
			}
		}
		if (Object.keys(mobileVisibility).length > 0) converted.mobileVisibility = mobileVisibility;
	}
	if (raw['d'] === 'list' || raw['d'] === 'grid') {
		converted.viewMode = raw['d'];
	}
	if (raw['c'] && typeof raw['c'] === 'object' && !Array.isArray(raw['c'])) {
		converted.custom = raw['c'] as Record<string, unknown>;
	}
	return sanitizeTablePreferences(converted);
}

export function tablePreferencesState(
	persistKey: string,
	fallback: TablePreferences
): PreferenceState<TablePreferences> {
	return {
		get current() {
			return userStore.current?.preferences?.tablePreferences?.[persistKey] ?? fallback;
		},
		set current(value: TablePreferences) {
			void saveUserPreferences({ tablePreferences: { [persistKey]: sanitizeTablePreferences(value) } });
		}
	};
}

export function splitPaneSizeState(persistKey: string, fallback: number | null): PreferenceState<number | null> {
	return {
		get current() {
			const stored = userStore.current?.preferences?.splitPaneSizes?.[persistKey];
			return typeof stored === 'number' && Number.isFinite(stored) ? stored : fallback;
		},
		set current(value: number | null) {
			if (value === null || !Number.isFinite(value)) return;
			void saveUserPreferences({ splitPaneSizes: { [persistKey]: Math.max(0, Math.round(value)) } });
		}
	};
}

const LEGACY_SPLIT_KEYS = ['arcane.compose.split:tree', 'arcane.project.services-split'] as const;
const MAX_TABLE_PREFERENCE_KEYS = 200;
const MAX_TABLE_PREFERENCE_KEY_LENGTH = 128;
const LEGACY_SWARM_STACK_TABLE_KEY = /^arcane-swarm-stack-(services|tasks)-table-/;

function isLegacyTableKey(key: string): boolean {
	return (
		key === 'arcane-template-gallery' || /^arcane-[a-z0-9-]+-table$/.test(key) || LEGACY_SWARM_STACK_TABLE_KEY.test(key)
	);
}

function readLegacyJson(key: string): unknown {
	const raw = localStorage.getItem(key);
	if (raw === null) return undefined;
	const parsed = trySync(() => JSON.parse(raw) as unknown);
	return parsed.error === null ? parsed.data : undefined;
}

function isBoolRecord(value: unknown): value is Record<string, boolean> {
	if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
	return Object.values(value).every((entry) => typeof entry === 'boolean');
}

function isDeployPullPolicy(value: unknown): value is DeployPullPolicy {
	return value === 'missing' || value === 'always' || value === 'never';
}

function isEnvironmentsBoardViewPref(value: unknown): value is EnvironmentsBoardViewPref {
	return value === 'auto' || value === 'cards' || value === 'table';
}

function isActivityCenterLayout(value: unknown): value is ActivityCenterLayout {
	return value === 'tray' || value === 'inspector';
}

/**
 * One-time migration of UI preferences that previously lived in browser localStorage
 * into the signed-in user's backend preferences record. Existing backend values win.
 */
export function migrateLegacyLocalStoragePreferences(user: User): void {
	if (!browser || typeof localStorage === 'undefined' || migratedUserId === user.id || migratingUserId === user.id)
		return;

	const existing = user.preferences ?? {};
	const patch: Partial<UserPreferences> = {};
	const keysToRemove: string[] = [];

	const wrapText = readLegacyJson('arcane-table-wrap-text');
	if (typeof wrapText === 'boolean') {
		keysToRemove.push('arcane-table-wrap-text');
		if (existing.tableWrapText === undefined) patch.tableWrapText = wrapText;
	}

	const containerGroups = readLegacyJson('container-groups-collapsed');
	if (isBoolRecord(containerGroups)) {
		keysToRemove.push('container-groups-collapsed');
		if (existing.containerGroupsCollapsed === undefined) patch.containerGroupsCollapsed = containerGroups;
	}

	const mobileGroups = readLegacyJson('collapsible-cards-expanded');
	if (isBoolRecord(mobileGroups)) {
		keysToRemove.push('collapsible-cards-expanded');
		if (existing.mobileGroupsExpanded === undefined) patch.mobileGroupsExpanded = mobileGroups;
	}

	const logTail = readLegacyJson('arcane_log_tail_lines');
	const logAutoStart = readLegacyJson('arcane_log_auto_start');
	const logParsedJson = readLegacyJson('arcane_log_json_parsing_v3');
	const logStreamLabels = readLegacyJson('arcane_log_show_stream_labels');
	const logTimestamps = readLegacyJson('arcane_log_show_timestamps');
	if (
		logTail !== undefined ||
		logAutoStart !== undefined ||
		logParsedJson !== undefined ||
		logStreamLabels !== undefined ||
		logTimestamps !== undefined
	) {
		keysToRemove.push(
			'arcane_log_tail_lines',
			'arcane_log_auto_start',
			'arcane_log_json_parsing_v3',
			'arcane_log_show_stream_labels',
			'arcane_log_show_timestamps'
		);
		if (existing.logPreferences === undefined) {
			const logPrefs: LogPreferences = {};
			if (typeof logTail === 'string' && logTail.length <= 16) logPrefs.tailLines = logTail;
			if (logAutoStart === 'true' || logAutoStart === 'false') logPrefs.autoStart = logAutoStart === 'true';
			if (logParsedJson === 'true' || logParsedJson === 'false') logPrefs.parsedJson = logParsedJson === 'true';
			if (logStreamLabels === 'true' || logStreamLabels === 'false')
				logPrefs.showStreamLabels = logStreamLabels === 'true';
			if (logTimestamps === 'true' || logTimestamps === 'false') logPrefs.showTimestamps = logTimestamps === 'true';
			if (Object.keys(logPrefs).length > 0) patch.logPreferences = logPrefs;
		}
	}

	const deployRaw = readLegacyJson('arcane-deploy-options');
	const deployOverride = readLegacyJson('arcane-deploy-options-user-overrode-pull-policy');
	if (deployRaw !== undefined || deployOverride !== undefined) {
		keysToRemove.push('arcane-deploy-options', 'arcane-deploy-options-user-overrode-pull-policy');
		if (
			existing.deployOptions === undefined &&
			deployRaw &&
			typeof deployRaw === 'object' &&
			!Array.isArray(deployRaw)
		) {
			const rawObj = deployRaw as Record<string, unknown>;
			const deployPrefs: DeployOptionsPreferences = {
				pullPolicy: isDeployPullPolicy(rawObj['pullPolicy']) ? rawObj['pullPolicy'] : 'missing',
				forceRecreate: rawObj['forceRecreate'] === true,
				removeOrphans: rawObj['removeOrphans'] === true,
				userOverrodePullPolicy: deployOverride === true
			};
			patch.deployOptions = deployPrefs;
		}
	}

	const boardView = readLegacyJson('dashboard-environments-view');
	if (isEnvironmentsBoardViewPref(boardView)) {
		keysToRemove.push('dashboard-environments-view');
		if (existing.dashboardEnvironmentsView === undefined) patch.dashboardEnvironmentsView = boardView;
	}

	const sidebarPinned = readLegacyJson('sidebar-pinned');
	if (typeof sidebarPinned === 'boolean') {
		keysToRemove.push('sidebar-pinned');
		if (existing.sidebarPinned === undefined) patch.sidebarPinned = sidebarPinned;
	}

	const mobileNav = readLegacyJson('mobile-nav-settings');
	if (mobileNav && typeof mobileNav === 'object' && !Array.isArray(mobileNav)) {
		keysToRemove.push('mobile-nav-settings');
		const pinnedItems = (mobileNav as { pinnedItems?: unknown }).pinnedItems;
		if (
			existing.mobileNavigationPinnedItems === undefined &&
			Array.isArray(pinnedItems) &&
			pinnedItems.every((entry): entry is string => typeof entry === 'string')
		) {
			patch.mobileNavigationPinnedItems = pinnedItems.slice(0, 20);
		}
	}

	const activityToasts = readLegacyJson('arcane-activity-toasts');
	if (typeof activityToasts === 'boolean') {
		keysToRemove.push('arcane-activity-toasts');
		if (existing.activityCompletionToasts === undefined) patch.activityCompletionToasts = activityToasts;
	}

	const activityLayout = readLegacyJson('arcane-activity-layout');
	if (isActivityCenterLayout(activityLayout)) {
		keysToRemove.push('arcane-activity-layout');
		if (existing.activityCenterLayout === undefined) patch.activityCenterLayout = activityLayout;
	}

	const topologyDefaults = readLegacyJson('arcane-topology-default-networks');
	if (isBoolRecord(topologyDefaults)) {
		keysToRemove.push('arcane-topology-default-networks');
		if (existing.topologyDefaultNetworks === undefined) patch.topologyDefaultNetworks = topologyDefaults;
	}

	const splitSizes: Record<string, number> = {};
	for (const key of LEGACY_SPLIT_KEYS) {
		const raw = readLegacyJson(key);
		if (typeof raw === 'number' && Number.isFinite(raw) && raw >= 0 && raw <= 10000) {
			keysToRemove.push(key);
			if (existing.splitPaneSizes?.[key] === undefined) {
				splitSizes[key] = Math.round(raw);
			}
		}
	}
	if (Object.keys(splitSizes).length > 0) patch.splitPaneSizes = splitSizes;

	const existingTableCount = Object.keys(existing.tablePreferences ?? {}).filter(
		(key) => !LEGACY_SWARM_STACK_TABLE_KEY.test(key)
	).length;
	let remainingTableSlots = Math.max(0, MAX_TABLE_PREFERENCE_KEYS - existingTableCount);
	const tablePrefs: Record<string, TablePreferences> = {};
	for (let i = 0; i < localStorage.length; i++) {
		const key = localStorage.key(i);
		if (!key || !isLegacyTableKey(key)) continue;
		keysToRemove.push(key);
		if (
			LEGACY_SWARM_STACK_TABLE_KEY.test(key) ||
			key.length > MAX_TABLE_PREFERENCE_KEY_LENGTH ||
			remainingTableSlots <= 0 ||
			existing.tablePreferences?.[key] !== undefined
		) {
			continue;
		}
		const raw = readLegacyJson(key);
		if (raw && typeof raw === 'object' && !Array.isArray(raw)) {
			const cleaned = convertLegacyTablePreferences(raw as Record<string, unknown>);
			if (Object.keys(cleaned).length > 0) {
				tablePrefs[key] = cleaned;
				remainingTableSlots--;
			}
		}
	}
	if (Object.keys(tablePrefs).length > 0) patch.tablePreferences = tablePrefs;

	const clearLegacyKeys = () => {
		for (const key of keysToRemove) {
			trySync(() => localStorage.removeItem(key));
		}
	};

	if (Object.keys(patch).length === 0) {
		migratedUserId = user.id;
		clearLegacyKeys();
		return;
	}

	migratingUserId = user.id;
	void saveUserPreferences(patch).then((ok) => {
		if (migratingUserId === user.id) migratingUserId = null;
		if (!ok) return;
		migratedUserId = user.id;
		clearLegacyKeys();
	});
}
