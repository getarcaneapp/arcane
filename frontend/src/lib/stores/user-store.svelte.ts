import type { User } from '@getarcaneapp/types';
import { setMode } from 'mode-watcher';
import { untrack } from 'svelte';
import { SvelteSet } from 'svelte/reactivity';

import { isLocale } from '#lib/paraglide/runtime.js';
import { queryClient } from '#lib/query/client.js';
import { queryKeys } from '#lib/query/query-keys.js';
import { timeFormatStore } from '#lib/stores/time-format.store.svelte.js';
import type { Session } from '#lib/types/ui/auth.js';
import { GLOBAL_SCOPE, SUDO_PERMISSION } from '#lib/types/ui/role.js';
import { hasPermissionForScope, permissionsForEnv } from '#lib/utils/access-policy.js';
import { setLocale } from '#lib/utils/formatting.js';
import {
	applyAccentColor,
	applyApplicationTheme,
	applyFonts,
	applyFontSize,
	applyGlassEffects,
	applyInterfaceAnimations,
	applyOledMode,
	FONT_SIZE_DEFAULT,
	setCustomThemes
} from '#lib/utils/theme.svelte.js';

let current = $state.raw<User | null>(null);
const listeners = new SvelteSet<() => void>();

const setCurrent = (user: User | null) => {
	current = user;
	untrack(() => {
		for (const listener of listeners) listener();
	});
};

const subscribe = (listener: () => void): (() => void) => {
	listeners.add(listener);
	return () => {
		listeners.delete(listener);
	};
};

export const userHasPermissionInAnyEnvironment = (user: User | null | undefined, perm: string): boolean => {
	return !!user?.permissionsByEnv && hasPermissionForScope(user, perm, 'any-effective-scope');
};

const setUser = async (user: User) => {
	applyFontSize(user.fontSize ?? FONT_SIZE_DEFAULT);
	timeFormatStore.set(user.timeFormat ?? 'auto');

	const preferences = user.preferences ?? {};
	setCustomThemes(preferences.customThemes ?? []);
	applyApplicationTheme(preferences.applicationTheme);
	applyAccentColor(preferences.accentColor ?? 'default');
	applyFonts({
		interface: preferences.interfaceFont,
		monospace: preferences.monospaceFont,
		code: preferences.codeFont
	});
	applyOledMode(preferences.oledMode ?? false);
	applyGlassEffects(preferences.glassEffectsEnabled ?? true);
	applyInterfaceAnimations(preferences.animationsEnabled ?? true);
	if (preferences.themeMode) {
		setMode(preferences.themeMode);
	}

	setCurrent(user);
	queryClient.setQueryData<Session>(queryKeys.auth.sessionBootstrap(), (session) =>
		session?.user?.id === user.id ? { ...session, user } : undefined
	);
	if (isLocale(user.locale)) {
		await setLocale(user.locale, false);
	}
};

const clearUser = () => {
	applyFontSize(FONT_SIZE_DEFAULT);
	timeFormatStore.reset();
	setCustomThemes([]);
	applyApplicationTheme('default');
	applyAccentColor('default');
	applyFonts({});
	applyOledMode(false);
	applyGlassEffects(true);
	applyInterfaceAnimations(true);
	setCurrent(null);
};

const noPermissions: ReadonlySet<string> = new Set();

const permissions = (envId?: string): ReadonlySet<string> => {
	return current?.permissionsByEnv ? permissionsForEnv(current, envId) : noPermissions;
};

const hasPermission = (perm: string, envId?: string): boolean => {
	const set = permissions(envId);
	if (set.has(SUDO_PERMISSION)) return true;
	return set.has(perm);
};

const hasAnyPermission = (perms: string[], envId?: string): boolean => {
	if (perms.length === 0) return true;
	const set = permissions(envId);
	if (set.has(SUDO_PERMISSION)) return true;
	return perms.some((p) => set.has(p));
};

const hasPermissionInAnyEnvironment = (perm: string): boolean => {
	return userHasPermissionInAnyEnvironment(current, perm);
};

const isGlobalAdmin = (): boolean => {
	const user = current;
	if (!user) return false;
	if (typeof user.isGlobalAdmin === 'boolean') return user.isGlobalAdmin;
	const global = user.permissionsByEnv?.[GLOBAL_SCOPE];
	if (global?.includes(SUDO_PERMISSION)) return true;
	return false;
};

export default {
	get current() {
		return current;
	},
	subscribe,
	setUser,
	clearUser,
	permissions,
	hasPermission,
	hasAnyPermission,
	hasPermissionInAnyEnvironment,
	isGlobalAdmin
};
