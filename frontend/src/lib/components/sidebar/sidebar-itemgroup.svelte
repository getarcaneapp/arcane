<script lang="ts">
	import { page } from '$app/state';
	import type { ResolvedPathname } from '$app/types';
	import type { Snippet } from 'svelte';
	import { SvelteURL } from 'svelte/reactivity';

	import * as Collapsible from '#lib/components/ui/collapsible/index.js';
	import { useSidebar } from '#lib/components/ui/sidebar/context.svelte.js';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { ArrowRightIcon } from '#lib/icons/index.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import type { ShortcutKey } from '#lib/utils/navigation.js';

	import SidebarCollapsibleItem from './sidebar-collapsible-item.svelte';
	import SidebarItemTooltipContent from './sidebar-item-tooltip-content.svelte';

	let {
		items,
		label
	}: {
		label: string;
		items: {
			exact?: boolean;
			title: string;
			url: ResolvedPathname;
			icon?: typeof ArrowRightIcon;
			shortcut?: ShortcutKey[];
			items?: {
				title: string;
				url: ResolvedPathname;
				icon?: typeof ArrowRightIcon;
				shortcut?: ShortcutKey[];
			}[];
		}[];
	} = $props();

	const sidebar = useSidebar();

	function isCurrentPage(url: string): boolean {
		if (!url.includes('?')) return page.url.pathname === url;
		const link = new SvelteURL(url, page.url.href);
		return (
			page.url.pathname === link.pathname &&
			[...link.searchParams].every(([key, value]) => page.url.searchParams.get(key) === value)
		);
	}

	function isActiveItem({ url, exact }: { url: string; exact?: boolean }): boolean {
		return isCurrentPage(url) || (!exact && page.url.pathname.startsWith(url) && url !== '/');
	}

	function hasActiveChild(items?: { url: string; exact?: boolean }[]): boolean {
		return items?.some((child) => isActiveItem(child)) ?? false;
	}

	const openStates = $state<Record<string, boolean>>({});
	let hoveredGroup = $state<string | null>(null);

	const enhancedItems = $derived(
		items.map((item) => {
			const isItemActive = isActiveItem(item);
			const hasActiveSubItem = hasActiveChild(item.items);
			const isActive = isItemActive || hasActiveSubItem;

			return {
				...item,
				isActive,
				items: item.items?.map((subItem) => ({
					...subItem,
					isActive: isActiveItem(subItem)
				}))
			};
		})
	);

	function getIsOpen(itemUrl: string, isActive: boolean): boolean {
		if (openStates[itemUrl] === undefined) {
			return isActive;
		}
		return openStates[itemUrl];
	}

	const collapsed = $derived(sidebar.state === 'collapsed');
	const shortcutsEnabled = $derived(userStore.current?.preferences?.keyboardShortcutsEnabled ?? true);
</script>

{#snippet itemAnchor(
	entry: { title: string; url: ResolvedPathname; icon?: typeof ArrowRightIcon },
	props: Record<string, unknown>
)}
	{const Icon = $derived(entry.icon)}
	<a href={entry.url} {...props} aria-current={isCurrentPage(entry.url) ? 'page' : undefined}>
		{#if entry.icon}
			<Icon />
		{/if}
		<span>{entry.title}</span>
	</a>
{/snippet}

{#snippet menuEntry(
	entry: { title: string; url: ResolvedPathname; icon?: typeof ArrowRightIcon; isActive: boolean },
	tooltip: Snippet | undefined
)}
	<Sidebar.MenuItem>
		<Sidebar.MenuButton isActive={entry.isActive} tooltipContent={tooltip}>
			{#snippet child({ props })}
				{@render itemAnchor(entry, props)}
			{/snippet}
		</Sidebar.MenuButton>
	</Sidebar.MenuItem>
{/snippet}

<Sidebar.Group>
	<Sidebar.GroupLabel>{label}</Sidebar.GroupLabel>
	<Sidebar.Menu>
		{#each enhancedItems as item (item.url)}
			{#if (item.items?.length ?? 0) > 0}
				{#if collapsed}
					{#snippet tooltipContent()}
						<SidebarItemTooltipContent title={item.title} shortcut={item.shortcut} includeTitle={true} />
					{/snippet}
					{const groupExpanded = $derived(hoveredGroup === item.url)}
					<Sidebar.MenuItem onmouseenter={() => (hoveredGroup = item.url)} onmouseleave={() => (hoveredGroup = null)}>
						<div class={['rounded-lg transition-colors duration-150', groupExpanded && 'bg-sidebar-accent/40 py-0.5']}>
							<Sidebar.Menu>
								{@render menuEntry(item, tooltipContent)}
								{#if groupExpanded}
									{#each item.items ?? [] as subItem (subItem.url)}
										{#snippet subItemTooltipContent()}
											<SidebarItemTooltipContent title={subItem.title} shortcut={subItem.shortcut} includeTitle={true} />
										{/snippet}
										{@render menuEntry(subItem, subItemTooltipContent)}
									{/each}
								{/if}
							</Sidebar.Menu>
						</div>
					</Sidebar.MenuItem>
				{:else}
					{#snippet collapsibleSubMenu()}
						<Collapsible.Content>
							<Sidebar.MenuSub>
								{#each item.items ?? [] as subItem (subItem.url)}
									<Sidebar.MenuSubItem>
										<Sidebar.MenuSubButton isActive={subItem.isActive} size="md">
											{#snippet child({ props })}
												{@render itemAnchor(subItem, props)}
											{/snippet}
										</Sidebar.MenuSubButton>
									</Sidebar.MenuSubItem>
								{/each}
							</Sidebar.MenuSub>
						</Collapsible.Content>
					{/snippet}
					<SidebarCollapsibleItem
						{item}
						showTooltip={shortcutsEnabled && !!item.shortcut?.length}
						includeTitleInTooltip={false}
						getIsOpen={(itemUrl: string, isActive: boolean) => getIsOpen(itemUrl, isActive)}
						onOpenChange={(open) => {
							openStates[item.url] = open;
						}}
						content={collapsibleSubMenu}
					/>
				{/if}
			{:else}
				{#snippet simpleItemTooltipContent()}
					<SidebarItemTooltipContent title={item.title} shortcut={item.shortcut} includeTitle={collapsed} />
				{/snippet}
				{@render menuEntry(
					item,
					collapsed || (shortcutsEnabled && !!item.shortcut?.length) ? simpleItemTooltipContent : undefined
				)}
			{/if}
		{/each}
	</Sidebar.Menu>
</Sidebar.Group>
