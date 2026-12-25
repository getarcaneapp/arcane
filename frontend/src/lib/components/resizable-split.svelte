<script lang="ts">
	import { PersistedState } from 'runed';
	import type { Snippet } from 'svelte';
	import { untrack } from 'svelte';

	import { DoubleArrowLeftIcon, DoubleArrowRightIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { splitPaneSizeState, type PreferenceState } from '#lib/utils/user-preferences.js';

	interface Props {
		first: Snippet;
		second: Snippet;
		size?: number | null;
		minSize?: number;
		maxSize?: number;
		minSecondSize?: number;
		defaultRatio?: number;
		allowCollapse?: boolean;
		collapseThreshold?: number;
		handleSize?: number;
		variant?: 'default' | 'flush' | 'gap';
		stackBelow?: number | 'auto';
		class?: string;
		firstClass?: string;
		secondClass?: string;
		handleClass?: string;
		ariaLabel?: string;
		persistKey?: string;
		persistStorage?: 'local' | 'session';
		fitFirst?: boolean;
		onResizeEnd?: () => void;
	}

	let {
		first,
		second,
		size = $bindable<number | null>(null),
		minSize = 240,
		maxSize,
		minSecondSize = 240,
		defaultRatio = 0.5,
		allowCollapse = true,
		collapseThreshold = 28,
		handleSize = 8,
		variant = 'default',
		stackBelow,
		class: className = '',
		firstClass = '',
		secondClass = '',
		handleClass = '',
		ariaLabel,
		persistKey,
		persistStorage = 'session',
		fitFirst = false,
		onResizeEnd = () => {}
	}: Props = $props();

	let containerRef: HTMLDivElement | null = null;
	let containerWidth = $state(0);
	let isResizing = false;
	let lastSize = 0;
	const initialPreferences = untrack(() => ({
		key: persistKey,
		size,
		storage: persistStorage,
		allowCollapse,
		collapseThreshold
	}));
	let persistedState: PreferenceState<number | null> | null = null;
	let persistedCollapsedState: PreferenceState<'first' | 'second' | null> | null = null;
	if (initialPreferences.key) {
		persistedState =
			initialPreferences.storage === 'local'
				? splitPaneSizeState(initialPreferences.key, initialPreferences.size)
				: new PersistedState<number | null>(initialPreferences.key, initialPreferences.size, {
						storage: initialPreferences.storage,
						syncTabs: false
					});
		if (initialPreferences.storage === 'session') {
			persistedCollapsedState = new PersistedState<'first' | 'second' | null>(
				`${initialPreferences.key}:collapsed`,
				null,
				{
					storage: 'session',
					syncTabs: false
				}
			);
		}
	}
	const storedSize = persistedState?.current;
	if (storedSize !== null && storedSize !== undefined) size = storedSize;
	const storedCollapsed = persistedCollapsedState?.current;
	let collapsedByUser: 'first' | 'second' | null = null;
	if (storedCollapsed === 'first' || storedCollapsed === 'second') {
		collapsedByUser = storedCollapsed;
	} else if (initialPreferences.allowCollapse && size !== null && size <= initialPreferences.collapseThreshold) {
		collapsedByUser = 'first';
	}
	let userSized = $state(storedSize !== null && storedSize !== undefined);
	let resizeStartX = 0;
	let resizeStartWidth = 0;

	const clampSize = (value: number, minValue: number, maxValue: number) =>
		Math.min(Math.max(value, minValue), maxValue);

	const layoutHandleSize = $derived.by(() => {
		if (variant === 'flush') return 1;
		return handleSize;
	});

	const stackThreshold = $derived(stackBelow === 'auto' ? minSize + layoutHandleSize + minSecondSize : stackBelow);
	const isStacked = $derived(stackThreshold !== undefined && containerWidth < stackThreshold);

	const getAvailableWidth = () => Math.max(0, containerWidth - layoutHandleSize);

	const getMaxNormalSize = () => {
		const base = Math.max(0, getAvailableWidth() - minSecondSize);
		if (maxSize !== undefined) return Math.min(base, maxSize);
		return base;
	};

	const layout = $derived.by((): { size: number; collapsedSide: 'first' | 'second' | null } => {
		const available = getAvailableWidth();
		const requested = size ?? Math.round(available * defaultRatio);
		if (isStacked || available <= 0) return { size: 0, collapsedSide: null };
		if (allowCollapse && requested <= collapseThreshold) return { size: 0, collapsedSide: 'first' };
		if (allowCollapse && maxSize === undefined && requested >= available - collapseThreshold) {
			return { size: available, collapsedSide: 'second' };
		}
		const maxNormal = getMaxNormalSize();
		return { size: clampSize(requested, Math.min(minSize, maxNormal), maxNormal), collapsedSide: null };
	});
	const collapsedSide = $derived(layout.collapsedSide);

	const ensureInitialSize = () => {
		if (!containerRef || size !== null || fitFirst) return;
		const available = getAvailableWidth();
		if (available <= 0) return;
		const maxNormal = getMaxNormalSize();
		const safeMin = Math.min(minSize, maxNormal);
		const initialSize = clampSize(Math.round(available * defaultRatio), safeMin, maxNormal);
		size = initialSize;
		lastSize = initialSize;
	};

	const commitSize = () => {
		if (persistedCollapsedState) {
			persistedCollapsedState.current = collapsedByUser;
		}
		if (!persistedState || size === null) return;
		persistedState.current = size;
	};

	const applySize = (nextSize: number, persist = false, allowAutoCollapse = true) => {
		const available = getAvailableWidth();
		if (available <= 0) return;
		const maxNormal = getMaxNormalSize();
		const safeMin = Math.min(minSize, maxNormal);

		if (allowAutoCollapse && allowCollapse && nextSize <= collapseThreshold) {
			collapsedByUser = 'first';
			size = 0;
			if (persist) commitSize();
			return;
		}
		if (allowAutoCollapse && allowCollapse && maxSize === undefined && nextSize >= available - collapseThreshold) {
			collapsedByUser = 'second';
			size = available;
			if (persist) commitSize();
			return;
		}

		collapsedByUser = null;
		const clamped = clampSize(nextSize, safeMin, maxNormal);
		size = clamped;
		lastSize = clamped;
		if (persist) commitSize();
	};

	const syncSizeToContainer = () => {
		if (isResizing || isStacked) return;
		ensureInitialSize();
		if (size === null) return;
		if (allowCollapse && collapsedByUser === 'first') {
			size = 0;
			return;
		}
		if (allowCollapse && maxSize === undefined && collapsedByUser === 'second') {
			const available = getAvailableWidth();
			if (available > 0) size = available;
			return;
		}
		applySize(size, false, false);
	};

	const handleMove = (event: PointerEvent) => {
		if (!isResizing) return;
		applySize(resizeStartWidth + (event.clientX - resizeStartX));
	};

	const stopResize = () => {
		if (!isResizing) return;
		isResizing = false;
		document.body.style.cursor = '';
		document.body.style.userSelect = '';
		commitSize();
		onResizeEnd();
	};

	function measureContainer(node: HTMLDivElement) {
		containerRef = node;
		untrack(() => {
			containerWidth = node.getBoundingClientRect().width;
			syncSizeToContainer();
		});
		const observer = new ResizeObserver(() => {
			containerWidth = node.getBoundingClientRect().width;
			syncSizeToContainer();
		});
		observer.observe(node);
		return () => {
			observer.disconnect();
			containerRef = null;
			if (!isResizing) return;
			isResizing = false;
			document.body.style.cursor = '';
			document.body.style.userSelect = '';
		};
	}

	function fitFirstPane(node: HTMLDivElement) {
		if (!fitFirst || userSized) return;
		const fit = () => {
			if (userSized || isStacked || getAvailableWidth() <= 0) return;
			const previousWidth = node.style.width;
			node.style.width = 'max-content';
			const contentWidth = Math.ceil(node.getBoundingClientRect().width);
			node.style.width = previousWidth;
			applySize(contentWidth, false, false);
		};
		let frame = 0;
		const scheduleFit = () => {
			if (frame) return;
			frame = requestAnimationFrame(() => {
				frame = 0;
				fit();
			});
		};
		untrack(fit);
		const resizeObserver = new ResizeObserver(scheduleFit);
		resizeObserver.observe(node.parentElement ?? node);
		const mutationObserver = new MutationObserver(scheduleFit);
		mutationObserver.observe(node, { childList: true, subtree: true, characterData: true });
		return () => {
			cancelAnimationFrame(frame);
			resizeObserver.disconnect();
			mutationObserver.disconnect();
		};
	}

	function startResize(event: PointerEvent) {
		if (!containerRef) return;
		userSized = true;
		ensureInitialSize();
		resizeStartX = event.clientX;
		resizeStartWidth = size ?? 0;
		isResizing = true;
		document.body.style.cursor = 'col-resize';
		document.body.style.userSelect = 'none';
		event.preventDefault();
	}

	function restoreCollapsed() {
		userSized = true;
		collapsedByUser = null;
		const maxNormal = getMaxNormalSize();
		const safeMin = Math.min(minSize, maxNormal);
		const restored = clampSize(lastSize || safeMin, safeMin, maxNormal);
		size = restored;
		lastSize = restored;
		commitSize();
		onResizeEnd();
	}
</script>

<svelte:window onpointermove={handleMove} onpointerup={stopResize} />

<div
	{@attach measureContainer}
	data-stacked={isStacked || undefined}
	class={[
		'flex min-h-0 min-w-0',
		isStacked && variant === 'flush' && 'flex-col',
		isStacked && variant === 'gap' && 'flex-col gap-3',
		isStacked && variant === 'default' && 'flex-col gap-4',
		className
	]}
>
	<div
		{@attach fitFirstPane}
		data-stacked={isStacked || undefined}
		class={['min-h-0 min-w-0 overflow-hidden', isStacked ? 'flex-1' : 'w-(--first-size) flex-none', firstClass]}
		style={isStacked ? undefined : `--first-size: ${layout.size}px`}
		aria-hidden={!isStacked && collapsedSide === 'first'}
	>
		{#if isStacked || collapsedSide !== 'first'}
			{@render first()}
		{/if}
	</div>

	{#if !isStacked}
		<div
			role="separator"
			aria-orientation="vertical"
			aria-label={ariaLabel ?? m.common_resize_panels()}
			class={[
				'group relative z-(--arcane-z-sticky) flex shrink-0 cursor-col-resize items-stretch justify-center overflow-visible',
				'w-(--handle-size)',
				handleClass
			]}
			style={`--handle-size: ${layoutHandleSize}px`}
			onpointerdown={startResize}
		>
			{#if variant === 'flush'}
				<div class="w-px bg-border transition-colors group-hover:bg-primary/50"></div>
				<div class="absolute inset-y-0 -right-1 -left-1"></div>
			{:else if variant === 'gap'}
				<div class="my-2 w-0.5 rounded-full transition-colors group-hover:bg-primary/50"></div>
			{:else}
				<div class="my-2 w-0.5 rounded-full bg-border transition-colors group-hover:bg-primary/50"></div>
			{/if}
			{#if collapsedSide}
				<button
					class="absolute inset-0 z-(--arcane-z-raised) m-auto flex size-6 items-center justify-center rounded-full border border-border bg-background text-muted-foreground shadow-sm hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
					onclick={(event) => {
						event.stopPropagation();
						restoreCollapsed();
					}}
					onpointerdown={(event) => event.stopPropagation()}
					aria-label={collapsedSide === 'first' ? m.common_show_left_panel() : m.common_show_right_panel()}
					title={collapsedSide === 'first' ? m.common_show_left_panel() : m.common_show_right_panel()}
					type="button"
				>
					{#if collapsedSide === 'first'}
						<DoubleArrowRightIcon class="size-4" />
					{:else}
						<DoubleArrowLeftIcon class="size-4" />
					{/if}
				</button>
			{/if}
		</div>
	{/if}

	<div
		data-stacked={isStacked || undefined}
		class={[
			'min-h-0 min-w-0 overflow-hidden',
			!isStacked && collapsedSide === 'second' ? 'w-0 shrink-0 grow-0 basis-0' : 'flex-1',
			secondClass
		]}
		aria-hidden={!isStacked && collapsedSide === 'second'}
	>
		{#if isStacked || collapsedSide !== 'second'}
			{@render second()}
		{/if}
	</div>
</div>
