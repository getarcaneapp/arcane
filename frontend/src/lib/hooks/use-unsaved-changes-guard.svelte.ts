import { goto, type BeforeNavigate } from '$app/navigation';
import { SvelteSet } from 'svelte/reactivity';

import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
import { m } from '#lib/paraglide/messages.js';

export type UnsavedChangesGuard = {
	allowLeave: () => boolean;
};

const activeGuards = new SvelteSet<() => boolean>();
const releasedGuards = new SvelteSet<() => boolean>();
let bypassNextNavigation = false;
let unloadingAllowed = false;

export function hasUnsavedChanges(): boolean {
	for (const guard of activeGuards) {
		if (!releasedGuards.has(guard) && guard()) return true;
	}
	return false;
}

export function shouldBlockUnload(): boolean {
	return !unloadingAllowed && hasUnsavedChanges();
}

export function clearNavigationBypass(): void {
	bypassNextNavigation = false;
	releasedGuards.clear();
}

export function useUnsavedChangesGuard(hasChanges: () => boolean): UnsavedChangesGuard {
	let mounted = false;

	$effect(() => {
		mounted = true;
		activeGuards.add(hasChanges);
		return () => {
			mounted = false;
			activeGuards.delete(hasChanges);
			releasedGuards.delete(hasChanges);
		};
	});

	return {
		allowLeave: () => {
			if (!mounted) return false;
			releasedGuards.add(hasChanges);
			return true;
		}
	};
}

function isSameDocumentQuery(navigation: BeforeNavigate): boolean {
	return Boolean(
		navigation.from &&
		navigation.to &&
		navigation.from.url.pathname === navigation.to.url.pathname &&
		navigation.from.url.search === navigation.to.url.search
	);
}

function proceedToTarget(targetUrl: URL, willUnload: boolean, popDelta: number | undefined) {
	if (willUnload) {
		unloadingAllowed = true;
		window.location.href = targetUrl.href;
		window.setTimeout(() => {
			unloadingAllowed = false;
		}, 1000);
		return;
	}
	bypassNextNavigation = true;
	if (popDelta) {
		window.history.go(popDelta);
		return;
	}
	// oxvelte-disable-next-line svelte/no-navigation-without-resolve -- Resume SvelteKit's original URL.
	return goto(targetUrl);
}

export function guardUnsavedNavigation(navigation: BeforeNavigate): boolean {
	if (navigation.type === 'leave') {
		if (!shouldBlockUnload()) return false;
		navigation.cancel();
		return true;
	}

	if (bypassNextNavigation) {
		bypassNextNavigation = false;
		return false;
	}

	if (!hasUnsavedChanges() || navigation.shallow || isSameDocumentQuery(navigation)) {
		return false;
	}

	navigation.cancel();
	releasedGuards.clear();
	if (!navigation.to) return true;

	const targetUrl = navigation.to.url;
	const popDelta = navigation.type === 'popstate' ? navigation.delta : undefined;
	const willUnload = navigation.willUnload;

	openConfirmDialog({
		title: m.common_unsaved_changes(),
		message: m.unsaved_changes_leave_description(),
		confirm: {
			label: m.leave_without_saving(),
			destructive: true,
			button: 'confirm',
			action: () => proceedToTarget(targetUrl, willUnload, popDelta)
		}
	});

	return true;
}
