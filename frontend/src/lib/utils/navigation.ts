import type { ResolvedPathname } from '$app/types';
import { createContext } from 'svelte';
import type { Attachment } from 'svelte/attachments';
import { on } from 'svelte/events';

import {
	DEFAULT_LANDING_PAGE,
	defaultMobileNavigationSettings,
	getLandingPageNavItems,
	type MobileNavigationSettings
} from '#lib/config/navigation-config.js';
import userStore from '#lib/stores/user-store.svelte.js';

export const [getMobileNavigation, setMobileNavigation] = createContext<{
	readonly settings: MobileNavigationSettings;
	visible: boolean;
}>();

export function getEffectiveNavigationSettings(): MobileNavigationSettings {
	return {
		pinnedItems:
			userStore.current?.preferences?.mobileNavigationPinnedItems ?? defaultMobileNavigationSettings.pinnedItems,
		showLabels: userStore.current?.preferences?.mobileNavigationShowLabels ?? defaultMobileNavigationSettings.showLabels
	};
}

export function getEffectiveLandingPage(): ResolvedPathname {
	const candidate = userStore.current?.preferences?.defaultLandingPage ?? DEFAULT_LANDING_PAGE;

	return getLandingPageNavItems().find((item) => item.url === candidate)?.url ?? DEFAULT_LANDING_PAGE;
}

export type ShortcutKey = 'mod' | 'shift' | 'alt' | 'ctrl' | 'meta' | (string & {});

const MODIFIER_KEYS = new Set(['mod', 'shift', 'alt', 'ctrl', 'meta']);

function isMacOS(): boolean {
	const platform = navigator?.platform?.toLowerCase() ?? '';
	const userAgent = navigator?.userAgent?.toLowerCase() ?? '';
	return platform.includes('mac') || userAgent.includes('mac');
}

export function formatShortcutKeys(keys: ShortcutKey[], isMac = isMacOS()): string[] {
	return keys.map((key) => formatShortcutKey(key, isMac));
}

export function matchesShortcutEvent(keys: ShortcutKey[], event: KeyboardEvent, isMac = isMacOS()): boolean {
	const normalizedKeys = keys.map((key) => key.toLowerCase());
	const requiredModifiers = {
		shift: normalizedKeys.includes('shift'),
		alt: normalizedKeys.includes('alt'),
		ctrl: normalizedKeys.includes('ctrl'),
		meta: normalizedKeys.includes('meta'),
		mod: normalizedKeys.includes('mod')
	};

	const requiredCtrl = requiredModifiers.ctrl || (!isMac && requiredModifiers.mod);
	const requiredMeta = requiredModifiers.meta || (isMac && requiredModifiers.mod);
	const requiredShift = requiredModifiers.shift;
	const requiredAlt = requiredModifiers.alt;

	if (event.shiftKey !== requiredShift) return false;
	if (event.altKey !== requiredAlt) return false;
	if (event.ctrlKey !== requiredCtrl) return false;
	if (event.metaKey !== requiredMeta) return false;

	const nonModifierKeys = normalizedKeys.filter((key) => !MODIFIER_KEYS.has(key));
	if (nonModifierKeys.length !== 1) return false;

	const key = event.key.toLowerCase();
	if (MODIFIER_KEYS.has(key)) return false;

	const primaryKey = nonModifierKeys[0];
	if (!primaryKey) return false;

	const expectedCode = getExpectedCode(primaryKey);
	if (expectedCode) {
		return event.code.toLowerCase() === expectedCode;
	}

	return key === primaryKey;
}

export function isEditableTarget(target: EventTarget | null): boolean {
	if (!(target instanceof HTMLElement)) return false;
	const tagName = target.tagName.toLowerCase();
	if (['input', 'textarea', 'select'].includes(tagName)) return true;
	if (target.isContentEditable) return true;
	return !!target.closest('[contenteditable="true"]');
}

const shortcutLabels = new Map<string, readonly [string, string]>([
	['mod', ['Ctrl', '⌘']],
	['shift', ['Shift', '⇧']],
	['alt', ['Alt', '⌥']],
	['ctrl', ['Ctrl', '⌃']],
	['meta', ['Win', '⌘']]
]);

function formatShortcutKey(key: ShortcutKey, isMac: boolean): string {
	const labels = shortcutLabels.get(key);
	if (labels) return labels[isMac ? 1 : 0];
	return key.length === 1 ? key.toUpperCase() : key;
}

function getExpectedCode(key: string): string | null {
	if (key.length === 1 && key >= '0' && key <= '9') {
		return `digit${key}`;
	}
	if (key.length === 1 && key >= 'a' && key <= 'z') {
		return `key${key}`;
	}
	return null;
}

export function toPortHref(hostPort: string, baseServerUrl?: string): string {
	try {
		const base = baseServerUrl || window.location.origin;
		const scheme = hostPort.endsWith('443') ? 'https' : 'http';
		const host = afterSubstring(base, '://');

		const url = new URL(`${scheme}://${host}`);
		url.port = hostPort;
		return url.toString();
	} catch {
		return '#';
	}
}

function afterSubstring(text: string, search: string): string {
	const index = text.indexOf(search);
	return index === -1 ? text : text.slice(index + search.length);
}

export function toSafeHref(raw: string, scheme: string = 'https'): string {
	const trimmed = raw.trim();
	if (!trimmed) return '#';
	if (/^(javascript|data|vbscript):/i.test(trimmed)) return '#';
	if (/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(trimmed)) return trimmed;
	return `${scheme}://${trimmed}`;
}

type GitRoute = 'commit' | 'tree' | 'blob' | 'edit';

function stripGitSuffix(path: string): string {
	return path.replace(/\.git\/?$/, '').replace(/\/+$/, '');
}

function encodePathSegments(value: string): string {
	return value
		.split('/')
		.filter(Boolean)
		.map((segment) => encodeURIComponent(segment))
		.join('/');
}

export function toGitWebUrl(raw: string): string | null {
	const trimmed = raw.trim();
	if (!trimmed) return null;

	if (trimmed.includes('://')) {
		try {
			const parsed = new URL(trimmed);
			if (!parsed.hostname) return null;
			const path = stripGitSuffix(parsed.pathname);
			if (!path || path === '/') return null;
			const isWebProtocol = parsed.protocol === 'http:' || parsed.protocol === 'https:';
			const protocol = isWebProtocol ? parsed.protocol : 'https:';
			// An ssh:// port is the SSH port, not the forge's web port.
			const host = isWebProtocol ? parsed.host : parsed.hostname;
			return `${protocol}//${host}${path}`;
		} catch {
			return null;
		}
	}

	const match = /^(?:.+@)?([^:/]+):\/*([^/].*)$/.exec(trimmed) ?? /^([^/]+)\/+([^/].*)$/.exec(trimmed);
	if (!match) return null;
	const host = match[1];
	const matchedPath = match[2];
	if (!host || !matchedPath) return null;
	const path = stripGitSuffix(matchedPath);
	return path ? `https://${host}/${path}` : null;
}

// Only hostnames that name their product are recognized; a self-hosted forge on a neutral domain needs the repository's provider set.
function detectGitProvider(hostname: string): string {
	const host = hostname.toLowerCase();
	if (host.includes('gitlab')) return 'gitlab';
	if (host.includes('bitbucket')) return 'bitbucket';
	if (host.includes('gitea') || host.includes('forgejo') || host.includes('codeberg')) return 'gitea';
	if (host.includes('github')) return 'github';
	return '';
}

function gitRouteSegment(provider: string, route: GitRoute): string | null {
	switch (provider) {
		case 'gitlab':
			return `/-/${route}/`;
		case 'bitbucket':
			// Bitbucket has no dedicated edit route; /src/ opens the file with its own edit action.
			return route === 'commit' ? '/commits/' : '/src/';
		case 'gitea':
			if (route === 'edit') return '/_edit/';
			return route === 'commit' ? '/commit/' : '/src/branch/';
		case 'github':
			return `/${route}/`;
		default:
			return route === 'commit' ? '/commit/' : null;
	}
}

export function toGitRouteUrl(
	repositoryUrl: string,
	route: GitRoute,
	ref: string,
	path = '',
	provider = ''
): string | null {
	const base = toGitWebUrl(repositoryUrl);
	const encodedRef = encodePathSegments(ref.trim());
	if (!base || !encodedRef) return null;

	try {
		const segment = gitRouteSegment(provider || detectGitProvider(new URL(base).hostname), route);
		if (!segment) return null;
		const encodedPath = encodePathSegments(path);
		return `${base}${segment}${encodedRef}${encodedPath ? `/${encodedPath}` : ''}`;
	} catch {
		return null;
	}
}

// The shortcut clicks the button, so disabled and loading block it and hidden buttons (inactive tabs) ignore it.
export function clickOnShortcut(keys: ShortcutKey[]): Attachment<HTMLElement> {
	return (node) =>
		on(window, 'keydown', (event) => {
			if (event.defaultPrevented || userStore.current?.preferences?.keyboardShortcutsEnabled === false) return;
			if (!matchesShortcutEvent(keys, event) || !node.checkVisibility()) return;
			event.preventDefault();
			node.click();
		});
}
