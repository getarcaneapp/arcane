<script lang="ts">
	import { resolve } from '$app/paths';
	import { createQuery, keepPreviousData } from '@tanstack/svelte-query';

	import * as Command from '#lib/components/ui/command/index.js';
	import { getAvailableMobileNavItems, getNavigationTitleForPath, type NavigationItem } from '#lib/config/navigation-config.js';
	import { ContainersIcon, SettingsIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { containerListQuery } from '#lib/query/containers.js';
	import { settingsCategoriesQuery } from '#lib/query/settings.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import type { PodmanStatus } from '#lib/types/podman.js';
	import type { PermissionsManifest } from '#lib/types/role.js';
	import type { User } from '#lib/types/user.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { canReachAccessSurfaceUrl } from '#lib/utils/auth.js';
	import { readableEnvironments } from '#lib/utils/environments.js';
	import { formatShortcutKeys, matchesShortcutEvent } from '#lib/utils/navigation.js';
	import { debounced } from '#lib/utils/ws.js';

	let {
		user,
		permissionsManifest,
		swarmEnabled,
		podmanStatuses
	}: {
		user: User | null | undefined;
		permissionsManifest: PermissionsManifest | null | undefined;
		swarmEnabled: boolean | undefined;
		podmanStatuses: Record<string, PodmanStatus>;
	} = $props();

	let open = $state(false);
	let query = $state('');
	let containerSearch = $state('');
	const setContainerSearch = debounced((value: string) => (containerSearch = value), 300);

	$effect(() => {
		if (!open) query = '';
	});
	$effect(() => setContainerSearch(query.trim()));

	const pages = $derived(
		getAvailableMobileNavItems({ swarmEnabled, podmanStatuses, user: user ?? null, accessManifest: permissionsManifest })
	);

	const categoriesQuery = createQuery(() => ({ ...settingsCategoriesQuery(), enabled: open }));
	const settings = $derived(
		(categoriesQuery.data ?? [])
			.filter(
				(category) =>
					!permissionsManifest?.accessSurfaces?.length || canReachAccessSurfaceUrl(permissionsManifest, category.url, user)
			)
			.flatMap((category) => category.settings.map((setting) => ({ category, setting })))
	);

	const containersQuery = createQuery(() => ({
		...containerListQuery(environmentStore.shownKey, readableEnvironments('containers:list'), {
			search: containerSearch,
			pagination: { page: 1, limit: 8 }
		}),
		enabled: open && containerSearch.length > 0,
		placeholderData: keepPreviousData
	}));
	const containers = $derived(containerSearch ? (containersQuery.data?.data ?? []) : []);
	const searchError = $derived(containersQuery.error ?? categoriesQuery.error);

	function handleKeydown(event: KeyboardEvent) {
		if (event.defaultPrevented) return;
		if (userStore.current?.preferences?.keyboardShortcutsEnabled === false) return;
		if (!matchesShortcutEvent(['mod', 'k'], event)) return;
		event.preventDefault();
		open = !open;
	}
</script>

<svelte:window onkeydown={handleKeydown} />

{#snippet pageItem(item: NavigationItem, parent?: NavigationItem)}
	<Command.LinkItem
		href={item.url}
		value={parent ? `${parent.title} ${item.title}` : item.title}
		keywords={[item.url]}
		onSelect={() => (open = false)}
	>
		<item.icon />
		{#if parent}
			<span class="text-muted-foreground">{parent.title} /</span>
		{/if}
		<span class="flex-1 truncate">{item.title}</span>
		{#if item.shortcut && userStore.current?.preferences?.keyboardShortcutsEnabled !== false}
			<Command.Shortcut>{formatShortcutKeys(item.shortcut).join('+')}</Command.Shortcut>
		{/if}
	</Command.LinkItem>
{/snippet}

<Command.Dialog bind:open title={m.quick_search()} description={m.quick_search_placeholder()}>
	<Command.Input bind:value={query} placeholder={m.quick_search_placeholder()} />
	<Command.List>
		<Command.Empty>{containersQuery.isFetching ? m.searching() : m.common_no_results_found()}</Command.Empty>
		{#if searchError}
			<p class="px-4 py-2 text-sm text-destructive" role="alert">{extractApiErrorMessage(searchError)}</p>
		{/if}
		<Command.Group heading={m.pages()}>
			{#each pages as item (item.url)}
				{@render pageItem(item)}
				{#each item.items ?? [] as child (child.url)}
					{@render pageItem(child, item)}
				{/each}
			{/each}
		</Command.Group>
		{#if containers.length > 0}
			<Command.Group heading={m.containers()}>
				{#each containers as container (`${container.environmentId}:${container.id}`)}
					{@const name = container.names?.[0] || container.id.substring(0, 12)}
					<!-- The server already matched these rows, so the search term is a keyword to keep the client filter from hiding them. -->
					<Command.LinkItem
						href={resolve(`/(app)/containers/[containerId]?env=${encodeURIComponent(container.environmentId)}`, {
							containerId: container.id
						})}
						value={`${name} ${container.environmentName} ${container.id}`}
						keywords={[containerSearch]}
						onSelect={() => (open = false)}
					>
						<ContainersIcon />
						<span class="flex-1 truncate">{name}</span>
						<span class="truncate text-xs text-muted-foreground">{container.environmentName} · {container.state}</span>
					</Command.LinkItem>
				{/each}
			</Command.Group>
		{/if}
		{#if query.trim()}
			<Command.Group heading={m.settings()}>
				{#each settings as { category, setting } (`${category.id}:${setting.key}`)}
					<Command.LinkItem
						href={category.url}
						value={`${setting.label} ${category.id} ${setting.key}`}
						keywords={setting.keywords}
						onSelect={() => (open = false)}
					>
						<SettingsIcon />
						<span class="flex-1 truncate">{setting.label}</span>
						<span class="truncate text-xs text-muted-foreground">
							{getNavigationTitleForPath(category.url) ?? category.title}
						</span>
					</Command.LinkItem>
				{/each}
			</Command.Group>
		{/if}
	</Command.List>
</Command.Dialog>
