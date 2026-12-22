import {
	Virtualizer,
	elementScroll,
	observeElementOffset,
	observeElementRect,
	type VirtualItem,
	type VirtualizerOptions
} from '@tanstack/virtual-core';
import { onMount, untrack } from 'svelte';

// The three platform adapters (`observeElementRect` / `observeElementOffset` / `scrollToFn`) are
// supplied for the caller, so they only provide the data-driven options (count, getScrollElement,
// estimateSize, and so on).
type SuppliedKeys = 'observeElementRect' | 'observeElementOffset' | 'scrollToFn';
type CreateVirtualizerOptions<TScroll extends Element, TItem extends Element> = Omit<
	VirtualizerOptions<TScroll, TItem>,
	SuppliedKeys
> &
	Partial<Pick<VirtualizerOptions<TScroll, TItem>, SuppliedKeys>>;

/**
 * A Svelte 5 runes wrapper around `@tanstack/virtual-core`.
 *
 * We wrap the framework-agnostic core directly (rather than `@tanstack/svelte-virtual`, whose v3
 * adapter still uses Svelte 4 stores and mis-tracks the scroll-element binding under runes), using
 * the same approach the repo took for `@tanstack/table-core`. `onChange` pushes the recomputed window
 * into `$state`, and `$effect.pre` re-applies options whenever the reactive inputs (row count,
 * scroll element, and related values) change.
 *
 * Pass `options` as a thunk so its reactive reads are tracked.
 */
export function createVirtualizer<TScroll extends Element, TItem extends Element>(
	options: () => CreateVirtualizerOptions<TScroll, TItem>
) {
	let virtualItems = $state.raw<VirtualItem[]>([]);
	let totalSize = $state(0);

	function resolveOptions(): VirtualizerOptions<TScroll, TItem> {
		const supplied = options();
		return {
			observeElementRect,
			observeElementOffset,
			scrollToFn: elementScroll,
			...supplied,
			onChange: (instance, sync) => {
				virtualItems = instance.getVirtualItems();
				totalSize = instance.getTotalSize();
				supplied.onChange?.(instance, sync);
			}
		};
	}

	const instance = new Virtualizer<TScroll, TItem>(resolveOptions());
	virtualItems = instance.getVirtualItems();
	totalSize = instance.getTotalSize();

	// Re-apply options on reactive input changes, then recompute the visible window.
	$effect.pre(() => {
		instance.setOptions(resolveOptions());
		instance._willUpdate();
		virtualItems = instance.getVirtualItems();
		totalSize = instance.getTotalSize();

		// Rolling lists retire keys continuously. Only sweep once at least half the cache is stale.
		const { itemSizeCache } = instance;
		const { count, getItemKey } = instance.options;
		if (!itemSizeCache.size || itemSizeCache.size < count * 2) return;

		// oxvelte-disable-next-line svelte/prefer-svelte-reactivity -- This lookup lives only for the current sweep.
		const liveKeys = new Set<VirtualItem['key']>();
		for (let i = 0; i < count; i++) liveKeys.add(getItemKey(i));
		for (const key of itemSizeCache.keys()) {
			if (!liveKeys.has(key)) itemSizeCache.delete(key);
		}
	});

	// Attach scroll/resize observers after the DOM (and the bound scroll element) exists.
	onMount(() => instance._didMount());

	return {
		get virtualItems() {
			return virtualItems;
		},
		get totalSize() {
			return totalSize;
		},
		measureElement: (node: TItem | null) => {
			untrack(() => instance.measureElement(node));
			if (node) return () => queueMicrotask(() => instance.measureElement(null));
		},
		measure: () => {
			instance.measure();
			for (const node of instance.elementsCache.values()) {
				if (node.isConnected) instance.measureElement(node);
			}
		}
	};
}

/** Virtualizes keyed entries, so a measured size follows its entry when the list reorders. */
export function createEntryVirtualizer<TEntry extends { key: string }>(
	entries: () => readonly TEntry[],
	options: () => Omit<CreateVirtualizerOptions<HTMLElement, HTMLDivElement>, 'count' | 'getItemKey'>
) {
	const getItemKey = $derived.by(() => {
		const displayed = entries();
		return (index: number) => displayed[index]?.key ?? index;
	});
	return createVirtualizer<HTMLElement, HTMLDivElement>(() => ({ ...options(), count: entries().length, getItemKey }));
}
