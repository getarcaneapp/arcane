<script lang="ts">
	import { page } from '$app/state';
	import type { ResolvedPathname } from '$app/types';
	import type { Snippet } from 'svelte';

	import * as Collapsible from '#lib/components/ui/collapsible/index.js';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { ArrowRightIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { ShortcutKey } from '#lib/utils/navigation.js';

	import SidebarItemTooltipContent from './sidebar-item-tooltip-content.svelte';

	let {
		item,
		showTooltip,
		includeTitleInTooltip,
		getIsOpen,
		onOpenChange,
		content
	}: {
		item: {
			title: string;
			url: ResolvedPathname;
			icon?: typeof ArrowRightIcon;
			shortcut?: ShortcutKey[];
			isActive: boolean;
		};
		showTooltip: boolean;
		includeTitleInTooltip: boolean;
		getIsOpen: (url: string, isActive: boolean) => boolean;
		onOpenChange: (open: boolean) => void;
		content?: Snippet;
	} = $props();
</script>

{#snippet tooltipContent()}
	<SidebarItemTooltipContent title={item.title} shortcut={item.shortcut} includeTitle={includeTitleInTooltip} />
{/snippet}

<Sidebar.MenuItem class="flex-col *:flex-auto">
	<Collapsible.Root open={getIsOpen(item.url, item.isActive)} {onOpenChange} class="group/collapsible">
		{const Icon = $derived(item.icon)}
		<Sidebar.MenuButton
			tooltipContent={showTooltip ? tooltipContent : undefined}
			isActive={item.isActive}
			class="group-data-[collapsible=icon]:mx-auto"
		>
			{#snippet child({ props })}
				<a href={item.url} {...props} aria-current={page.url.pathname === item.url ? 'page' : undefined}>
					{#if item.icon}
						<Icon />
					{/if}
					<span>{item.title}</span>
				</a>
			{/snippet}
		</Sidebar.MenuButton>
		<Collapsible.Trigger>
			{#snippet child({ props })}
				<Sidebar.MenuAction {...props} aria-label={m.sidebar_toggle_submenu()}>
					<ArrowRightIcon class="transition-transform duration-200 group-data-[state=open]/collapsible:rotate-90" />
				</Sidebar.MenuAction>
			{/snippet}
		</Collapsible.Trigger>
		{#if content}
			{@render content()}
		{/if}
	</Collapsible.Root>
</Sidebar.MenuItem>
