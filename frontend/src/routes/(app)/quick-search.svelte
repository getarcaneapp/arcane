<script lang="ts">
	import { resolve } from '$app/paths';
	import { createQuery } from '@tanstack/svelte-query';

	import * as Command from '#lib/components/ui/command/index.js';
	import {
		getAvailableMobileNavItems,
		getNavigationTitleForPath,
		navigationItems,
		type NavigationItem
	} from '#lib/config/navigation-config.js';
	import {
		BackupIcon,
		ContainersIcon,
		ImagesIcon,
		NetworksIcon,
		ProjectsIcon,
		SettingsIcon,
		VolumesIcon
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { systemBackupHistoryQuery } from '#lib/query/backups.js';
	import { containerListQuery } from '#lib/query/containers.js';
	import { imageListQuery } from '#lib/query/images.js';
	import { networkListQuery } from '#lib/query/networks.js';
	import { projectListQuery } from '#lib/query/projects.js';
	import { settingsCategoriesQuery } from '#lib/query/settings.js';
	import { volumeListQuery } from '#lib/query/volumes.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import type { SystemVolumeBackupHistoryEntry } from '#lib/types/backup.js';
	import type { PodmanStatus } from '#lib/types/podman.js';
	import type { PermissionsManifest } from '#lib/types/role.js';
	import type { User } from '#lib/types/user.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { canReachAccessSurfaceUrl } from '#lib/utils/auth.js';
	import { backupStatusLabel } from '#lib/utils/backups.js';
	import {
		readableEnvironments,
		withFailedEnvironments,
		type EnvironmentFailure,
		type EnvironmentRow
	} from '#lib/utils/environments.js';
	import { capitalizeFirstLetter, formatDateTimeShort } from '#lib/utils/formatting.js';
	import { formatShortcutKeys, matchesShortcutEvent } from '#lib/utils/navigation.js';
	import { debounced } from '#lib/utils/ws.js';

	import { getContainerDisplayName, getContainerStatusLabel } from './containers/container-table.helpers';

	let {
		open = $bindable(false),
		user,
		permissionsManifest,
		swarmEnabled,
		podmanStatuses
	}: {
		open?: boolean;
		user: User | null | undefined;
		permissionsManifest: PermissionsManifest | null | undefined;
		swarmEnabled: boolean | undefined;
		podmanStatuses: Record<string, PodmanStatus>;
	} = $props();

	const backupsUrl = resolve('/(app)/system/backups');

	let query = $state('');
	let resourceSearch = $state('');
	const setResourceSearch = debounced((value: string) => (resourceSearch = value), 300);

	function setOpen(value: boolean) {
		open = value;
		if (value) return;
		query = '';
		resourceSearch = '';
		setResourceSearch('');
	}

	function setQuery(value: string) {
		query = value;
		setResourceSearch(value.trim());
	}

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

	const searching = $derived(open && resourceSearch.length > 0);
	const canSearchBackups = $derived(
		!permissionsManifest?.accessSurfaces?.length || canReachAccessSurfaceUrl(permissionsManifest, backupsUrl, user)
	);

	// The backend only limits each agent's response when a sort is given.
	function searchRequest(column: string, direction: 'asc' | 'desc' = 'asc') {
		return { search: resourceSearch, pagination: { page: 1, limit: 8 }, sort: { column, direction } };
	}

	const containersQuery = createQuery(() => ({
		...containerListQuery(environmentStore.shownKey, readableEnvironments('containers:list'), searchRequest('name')),
		enabled: searching
	}));
	const projectsQuery = createQuery(() => ({
		...projectListQuery(environmentStore.shownKey, readableEnvironments('projects:list'), searchRequest('name')),
		enabled: searching
	}));
	const imagesQuery = createQuery(() => ({
		...imageListQuery(environmentStore.shownKey, readableEnvironments('images:list'), searchRequest('repo')),
		enabled: searching
	}));
	const volumesQuery = createQuery(() => ({
		...volumeListQuery(environmentStore.shownKey, readableEnvironments('volumes:list'), searchRequest('name')),
		enabled: searching
	}));
	const networksQuery = createQuery(() => ({
		...networkListQuery(environmentStore.shownKey, readableEnvironments('networks:list'), searchRequest('name')),
		enabled: searching
	}));
	const backupsQuery = createQuery(() => ({
		...systemBackupHistoryQuery(environmentStore.shownKey, searchRequest('createdAt', 'desc')),
		enabled: searching && canSearchBackups
	}));
	const resourceQueries = [containersQuery, projectsQuery, imagesQuery, volumesQuery, networksQuery, backupsQuery];

	function backupHref(backup: EnvironmentRow<SystemVolumeBackupHistoryEntry>): string {
		const env = encodeURIComponent(backup.environmentId);
		if (backup.resourceMissing || backup.resourceType === 'system') return backupsUrl;
		if (backup.resourceType === 'project') {
			if (!backup.resourceId) return backupsUrl;
			return resolve(`/(app)/projects/[projectId]?tab=backups&env=${env}`, { projectId: encodeURIComponent(backup.resourceId) });
		}
		return resolve(`/(app)/volumes/[volumeName]?tab=backups&env=${env}`, {
			volumeName: encodeURIComponent(backup.resourceName)
		});
	}

	const resourceGroups = $derived.by(() => {
		if (!resourceSearch) return [];
		return [
			{
				heading: m.containers(),
				icon: ContainersIcon,
				items: (containersQuery.data?.data ?? []).map((container) => ({
					key: `${container.environmentId}:${container.id}`,
					name: getContainerDisplayName(container),
					detail: `${container.environmentName} · ${getContainerStatusLabel(container.state)}`,
					href: resolve(`/(app)/containers/[containerId]?env=${encodeURIComponent(container.environmentId)}`, {
						containerId: container.id
					})
				}))
			},
			{
				heading: m.projects_title(),
				icon: ProjectsIcon,
				items: (projectsQuery.data?.data ?? []).map((project) => ({
					key: `${project.environmentId}:${project.id}`,
					name: project.name,
					detail: `${project.environmentName} · ${capitalizeFirstLetter(project.status)}`,
					href: resolve(`/(app)/projects/[projectId]?env=${encodeURIComponent(project.environmentId)}`, {
						projectId: project.id
					})
				}))
			},
			{
				heading: m.images(),
				icon: ImagesIcon,
				items: (imagesQuery.data?.data ?? []).map((image) => ({
					key: `${image.environmentId}:${image.id}`,
					name: image.repo && image.repo !== '<none>' ? `${image.repo}:${image.tag}` : m.images_untagged(),
					detail: image.environmentName,
					href: resolve(`/(app)/images/[imageId]?env=${encodeURIComponent(image.environmentId)}`, { imageId: image.id })
				}))
			},
			{
				heading: m.resource_volumes_cap(),
				icon: VolumesIcon,
				items: (volumesQuery.data?.data ?? []).map((volume) => ({
					key: `${volume.environmentId}:${volume.id}`,
					name: volume.name,
					detail: volume.environmentName,
					href: resolve(`/(app)/volumes/[volumeName]?env=${encodeURIComponent(volume.environmentId)}`, {
						volumeName: volume.id
					})
				}))
			},
			{
				heading: m.resource_networks_cap(),
				icon: NetworksIcon,
				items: (networksQuery.data?.data ?? []).map((network) => ({
					key: `${network.environmentId}:${network.id}`,
					name: network.name,
					detail: `${network.environmentName} · ${network.driver}`,
					href: resolve(`/(app)/networks/[networkId]?env=${encodeURIComponent(network.environmentId)}`, {
						networkId: network.id
					})
				}))
			},
			{
				heading: m.backups(),
				icon: BackupIcon,
				items: (backupsQuery.data?.data ?? []).map((backup) => ({
					key: `${backup.environmentId}:${backup.id}`,
					name: backup.resourceName,
					detail: `${backup.environmentName} · ${backupStatusLabel(backup.status)} · ${formatDateTimeShort(backup.createdAt)}`,
					href: backupHref(backup)
				}))
			}
		].filter((group) => group.items.length > 0);
	});
	const failedEnvironments = $derived.by(() => {
		if (!resourceSearch) return [];
		const none: { failedEnvironments?: EnvironmentFailure[] } = {};
		return (
			withFailedEnvironments(none, ...resourceQueries.map((search) => search.data?.failedEnvironments)).failedEnvironments ?? []
		);
	});
	const excludedCount = $derived(
		resourceSearch
			? new Set(resourceQueries.flatMap((search) => search.data?.excludedEnvironments ?? []).map((env) => env.id)).size
			: 0
	);
	const searchError = $derived(resourceQueries.find((search) => search.error)?.error ?? categoriesQuery.error);

	function sectionLabel(item: NavigationItem): string | undefined {
		if (navigationItems.swarmItems.includes(item)) return m.swarm();
		if (navigationItems.podmanItems.includes(item)) return m.podman();
		return undefined;
	}

	function handleKeydown(event: KeyboardEvent) {
		if (event.defaultPrevented) return;
		if (userStore.current?.preferences?.keyboardShortcutsEnabled === false) return;
		if (!matchesShortcutEvent(['mod', 'k'], event)) return;
		event.preventDefault();
		setOpen(!open);
	}
</script>

<svelte:window onkeydown={handleKeydown} />

{#snippet pageItem(item: NavigationItem, parentTitle?: string)}
	<Command.LinkItem
		href={item.url}
		value={parentTitle ? `${parentTitle} ${item.title}` : item.title}
		keywords={[item.url]}
		onSelect={() => setOpen(false)}
	>
		<item.icon />
		{#if parentTitle}
			<span class="text-muted-foreground">{parentTitle} /</span>
		{/if}
		<span class="flex-1 truncate">{item.title}</span>
		{#if item.shortcut && userStore.current?.preferences?.keyboardShortcutsEnabled !== false}
			<Command.Shortcut>{formatShortcutKeys(item.shortcut).join('+')}</Command.Shortcut>
		{/if}
	</Command.LinkItem>
{/snippet}

<Command.Dialog bind:open={() => open, setOpen} title={m.quick_search()} description={m.quick_search_placeholder()}>
	<Command.Input bind:value={() => query, setQuery} placeholder={m.quick_search_placeholder()} />
	<Command.List>
		<Command.Empty>
			{resourceQueries.some((search) => search.isFetching) ? m.searching() : m.common_no_results_found()}
		</Command.Empty>
		{#if searchError}
			<p class="px-4 py-2 text-sm text-destructive" role="alert">{extractApiErrorMessage(searchError)}</p>
		{/if}
		{#if failedEnvironments.length > 0}
			<p class="px-4 py-2 text-xs text-muted-foreground" role="status">
				{m.unavailable_agents()}: {failedEnvironments.map((failure) => failure.environment.name).join(', ')}
			</p>
		{/if}
		{#if excludedCount > 0}
			<p class="px-4 py-2 text-xs text-muted-foreground" role="status">
				{m.all_environments_excluded({
					count: excludedCount,
					limit: settingsStore.current?.allEnvironmentsLimit ?? 0
				})}
			</p>
		{/if}
		<Command.Group heading={m.pages()}>
			{#each pages as item (item.url)}
				{@render pageItem(item, sectionLabel(item))}
				{#each item.items ?? [] as child (child.url)}
					{@render pageItem(child, item.title)}
				{/each}
			{/each}
		</Command.Group>
		{#each resourceGroups as group (group.heading)}
			<Command.Group heading={group.heading}>
				{#each group.items as item (item.key)}
					<!-- The server already matched these rows, so the search term is a keyword to keep the client filter from hiding them. -->
					<Command.LinkItem
						href={item.href}
						value={`${group.heading} ${item.name} ${item.key}`}
						keywords={[resourceSearch]}
						onSelect={() => setOpen(false)}
					>
						<group.icon />
						<span class="flex-1 truncate">{item.name}</span>
						<span class="truncate text-xs text-muted-foreground">{item.detail}</span>
					</Command.LinkItem>
				{/each}
			</Command.Group>
		{/each}
		{#if query.trim()}
			<Command.Group heading={m.settings()}>
				{#each settings as { category, setting } (`${category.id}:${setting.key}`)}
					<Command.LinkItem
						href={category.url}
						value={`${setting.label} ${category.id} ${setting.key}`}
						keywords={setting.keywords}
						onSelect={() => setOpen(false)}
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
