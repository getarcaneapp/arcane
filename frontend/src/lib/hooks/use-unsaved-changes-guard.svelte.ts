import { goto, type BeforeNavigate } from '$app/navigation';
import { SvelteSet } from 'svelte/reactivity';

import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
import { m } from '#lib/paraglide/messages.js';

const activeGuards = new SvelteSet<() => boolean>();
let bypassNextNavigation = false;
let unloadingAllowed = false;

export function hasUnsavedChanges(): boolean {
	for (const guard of activeGuards) {
		if (guard()) return true;
	}
	return false;
}

export function shouldBlockUnload(): boolean {
	return !unloadingAllowed && hasUnsavedChanges();
}

export function allowNextNavigation(): void {
	if (hasUnsavedChanges()) {
		bypassNextNavigation = true;
	}
}

export function clearNavigationBypass(): void {
	bypassNextNavigation = false;
}

export function useUnsavedChangesGuard(hasChanges: () => boolean): void {
	$effect(() => {
		activeGuards.add(hasChanges);
		return () => {
			activeGuards.delete(hasChanges);
		};
	});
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
	if (!navigation.to) return true;

	const targetUrl = new URL(navigation.to.url.href);
	const popDelta = navigation.type === 'popstate' ? navigation.delta : undefined;
	const willUnload = navigation.willUnload;

	openConfirmDialog({
		title: m.common_unsaved_changes(),
		message: m.unsaved_changes_leave_description(),
		confirm: {
			label: m.leave_without_saving(),
			destructive: true,
			action: () => proceedToTarget(targetUrl, willUnload, popDelta)
		}
	});

	return true;
}
