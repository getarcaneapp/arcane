<script lang="ts" module>
	import {
		navigationItems,
		pluginIcon,
		getSwarmNavigationItems,
		getPodmanNavigationItems,
		filterByPermissions
	} from '#lib/config/navigation-config.js';
</script>

<script lang="ts">
	import { resolve } from '$app/paths';
	import type { ComponentProps } from 'svelte';

	import ActivityCenterTrigger from '#lib/components/activity/activity-center-trigger.svelte';
	import VersionInfoDialog from '#lib/components/dialogs/version-info-dialog.svelte';
	import EnvironmentFilter from '#lib/components/environment-filter.svelte';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { useSidebar } from '#lib/components/ui/sidebar/index.js';
	import * as Tooltip from '#lib/components/ui/tooltip/index.js';
	import { usePluginHooks } from '#lib/hooks/use-plugins.svelte.js';
	import { SearchIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import type { PodmanStatus } from '#lib/types/podman.js';
	import type { PermissionsManifest } from '#lib/types/role.js';
	import type { User } from '#lib/types/user.js';
	import type { VersionInfo } from '#lib/types/version.js';

	import SidebarItemGroup from './sidebar-itemgroup.svelte';
	import SidebarLogo from './sidebar-logo.svelte';
	import SidebarPinButton from './sidebar-pin-button.svelte';
	import SidebarUpdatebanner from './sidebar-updatebanner.svelte';
	import SidebarUser from './sidebar-user.svelte';

	let {
		ref = $bindable(null),
		collapsible = 'icon',
		variant = 'floating',
		user,
		versionInformation,
		swarmEnabled,
		podmanStatuses = {},
		permissionsManifest = null,
		onOpenSearch,
		...restProps
	}: ComponentProps<typeof Sidebar.Root> & {
		versionInformation: VersionInfo;
		user?: User | null;
		swarmEnabled?: boolean;
		podmanStatuses?: Record<string, PodmanStatus>;
		permissionsManifest?: PermissionsManifest | null;
		onOpenSearch: () => void;
	} = $props();

	const autoLogin = settingsStore.autoLoginEnabled;
	const autoLoginEnabled = $derived(autoLogin.current);

	const sidebar = useSidebar();

	const storeUser = userStore;
	let showVersionDialog = $state(false);
	const effectiveUser = $derived(storeUser.current ?? user);

	const isCollapsed = $derived(sidebar.state === 'collapsed');
	const overviewItems = $derived(filterByPermissions(navigationItems.overviewItems, effectiveUser ?? null, permissionsManifest));
	const deployItems = $derived(filterByPermissions(navigationItems.deployItems, effectiveUser ?? null, permissionsManifest));
	const resourceItems = $derived(filterByPermissions(navigationItems.resourceItems, effectiveUser ?? null, permissionsManifest));
	const swarmItems = $derived(
		filterByPermissions(getSwarmNavigationItems(swarmEnabled), effectiveUser ?? null, permissionsManifest)
	);
	const podmanItems = $derived(
		filterByPermissions(getPodmanNavigationItems(podmanStatuses), effectiveUser ?? null, permissionsManifest)
	);
	const permittedAdminItems = $derived(
		filterByPermissions(navigationItems.adminItems, effectiveUser ?? null, permissionsManifest)
	);
	const adminItems = $derived(permittedAdminItems.filter((item) => item.accessSurfaceId !== 'route.plugins'));
	const hooks = usePluginHooks();
	const pluginItems = $derived.by(() => {
		const manage = permittedAdminItems.find((item) => item.accessSurfaceId === 'route.plugins');
		const entries = hooks.at('sidebar');
		const multipleEnvironments = entries.some((entry) => entry.environment.id !== entries[0]?.environment.id);
		const pages = entries.map(({ environment, plugin, title }) => ({
			title: multipleEnvironments ? `${title} · ${environment.name}` : title,
			url: resolve(`/(app)/plugins/[id]?env=${encodeURIComponent(environment.id)}`, { id: plugin.id }),
			icon: pluginIcon(plugin)
		}));
		return manage ? [{ ...manage, title: m.manage() }, ...pages] : pages;
	});
</script>

<VersionInfoDialog
	bind:open={showVersionDialog}
	onOpenChange={(open) => (showVersionDialog = open)}
	versionInfo={versionInformation}
	debugMode={false}
/>

<Sidebar.Root {collapsible} {variant} {...restProps}>
	<Sidebar.Header collapsed={isCollapsed}>
		<div class={isCollapsed ? 'flex flex-col items-center gap-2' : 'flex items-center justify-between gap-2'}>
			<SidebarLogo {isCollapsed} />
			<div class={isCollapsed ? 'flex flex-col items-center gap-2' : 'flex items-center gap-1'}>
				<Tooltip.Root>
					<Tooltip.Trigger>
						{#snippet child({ props })}
							<button
								{...props}
								type="button"
								aria-label={m.quick_search()}
								data-testid="quick-search-trigger"
								class="flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-md bg-sidebar-accent text-sidebar-foreground/60 transition-colors hover:text-sidebar-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-hidden"
								onclick={onOpenSearch}
							>
								<SearchIcon class="size-4" aria-hidden="true" />
							</button>
						{/snippet}
					</Tooltip.Trigger>
					<Tooltip.Content side={isCollapsed ? 'right' : 'bottom'}>{m.quick_search()}</Tooltip.Content>
				</Tooltip.Root>
				<EnvironmentFilter {isCollapsed} />
			</div>
		</div>
		{#if isCollapsed}
			<Sidebar.Separator class="mx-auto data-[orientation=horizontal]:w-6" />
		{/if}
	</Sidebar.Header>
	<Sidebar.Content>
		{#if overviewItems.length > 0}
			<SidebarItemGroup label={m.sidebar_overview()} items={overviewItems} />
		{/if}
		{#if deployItems.length > 0}
			<SidebarItemGroup label={m.deploy()} items={deployItems} />
		{/if}
		{#if resourceItems.length > 0}
			<SidebarItemGroup label={m.resources()} items={resourceItems} />
		{/if}
		{#if swarmItems.length > 0}
			<SidebarItemGroup label={m.swarm()} items={swarmItems} />
		{/if}
		{#if podmanItems.length > 0}
			<SidebarItemGroup label={m.podman()} items={podmanItems} />
		{/if}
		{#if pluginItems.length > 0}
			<SidebarItemGroup label={m.plugins_preview()} items={pluginItems} exact />
		{/if}
		{#if adminItems.length > 0}
			<SidebarItemGroup label={m.sidebar_administration()} items={adminItems} />
		{/if}
	</Sidebar.Content>
	<Sidebar.Footer collapsed={isCollapsed}>
		<SidebarUpdatebanner {isCollapsed} {versionInformation} debug={false} />
		{#if isCollapsed}
			<div class="flex flex-col items-center gap-1">
				<ActivityCenterTrigger collapsed compact />
				{#if effectiveUser}
					<SidebarUser {isCollapsed} user={effectiveUser} {autoLoginEnabled} />
				{/if}
				<SidebarPinButton class="size-9.5" />
			</div>
		{:else}
			<div class="flex items-center gap-1">
				<button
					type="button"
					onclick={() => (showVersionDialog = true)}
					class="min-w-0 flex-1 cursor-pointer truncate pl-2.5 text-left text-xs font-medium text-muted-foreground tabular-nums transition-colors hover:text-foreground"
				>
					{m.sidebar_version({
						version: versionInformation?.displayVersion ?? versionInformation?.currentVersion ?? m.common_unknown()
					})}
				</button>
				<ActivityCenterTrigger collapsed compact class="mx-0" />
			</div>
			<div class="flex items-center gap-1">
				{#if effectiveUser}
					<div class="min-w-0 flex-1">
						<SidebarUser {isCollapsed} user={effectiveUser} {autoLoginEnabled} />
					</div>
				{/if}
				<SidebarPinButton class="ml-auto size-9.5 shrink-0" />
			</div>
		{/if}
	</Sidebar.Footer>
</Sidebar.Root>
