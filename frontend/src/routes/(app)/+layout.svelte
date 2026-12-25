<script lang="ts">
	import { browser } from '$app/env';
	import { goto, afterNavigate } from '$app/navigation';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import ActivityCenter from '#lib/components/activity/activity-center.svelte';
	import BackdropImage from '#lib/components/backdrop/backdrop-image.svelte';
	import MobileNav from '#lib/components/mobile-nav/mobile-nav.svelte';
	import OperationWatchDialog from '#lib/components/operation-watch-dialog.svelte';
	import PluginFrame from '#lib/components/plugins/plugin-frame.svelte';
	import AppSidebar from '#lib/components/sidebar/sidebar.svelte';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { getNavigationItems, filterByPermissions, type NavigationItem } from '#lib/config/navigation-config.js';
	import { IsMobile } from '#lib/hooks/is-mobile.svelte.js';
	import { IsTablet } from '#lib/hooks/is-tablet.svelte.js';
	import { usePluginHooks } from '#lib/hooks/use-plugins.svelte.js';
	import { m } from '#lib/paraglide/messages.js';
	import BaseAPIService from '#lib/services/api-service.js';
	import { environmentStatusStore } from '#lib/stores/environment-status.store.svelte.js';
	import { upgradeJobStore } from '#lib/stores/upgrade-job.store.svelte.js';
	import userStore, { userHasPermissionInAnyEnvironment } from '#lib/stores/user-store.svelte.js';
	import { versionStore } from '#lib/stores/version.store.svelte.js';
	import { getEffectiveNavigationSettings, setMobileNavigation } from '#lib/utils/navigation.js';
	import { isEditableTarget, matchesShortcutEvent } from '#lib/utils/navigation.js';

	import type { LayoutProps } from './$types';
	import QuickSearch from './quick-search.svelte';
	let { data, children }: LayoutProps = $props();

	let quickSearchOpen = $state(false);

	const versionInformation = $derived(versionStore.current ?? data.versionInformation);
	const user = $derived(data.user);
	const plugins = usePluginHooks();
	const permissionsManifest = $derived(data.permissionsManifest);
	const swarmEnabled = $derived(data.swarmEnabled);
	const podmanStatuses = $derived(data.podmanStatuses);
	const canReadActivities = $derived(userHasPermissionInAnyEnvironment(user, 'activities:list'));

	const isMobile = new IsMobile();
	const isTablet = new IsTablet();

	const navigationSettings = $derived(getEffectiveNavigationSettings());
	let hiddenNavigationSettings = $state.raw<typeof navigationSettings>();
	setMobileNavigation({
		get settings() {
			return navigationSettings;
		},
		get visible() {
			return !isMobile.current || hiddenNavigationSettings !== navigationSettings;
		},
		set visible(value: boolean) {
			hiddenNavigationSettings = value ? undefined : navigationSettings;
		}
	});
	const overviewItems = $derived(
		filterByPermissions(getNavigationItems().overviewItems, user ?? null, permissionsManifest)
	);
	const deployItems = $derived(
		filterByPermissions(getNavigationItems().deployItems, user ?? null, permissionsManifest)
	);
	const resourceItems = $derived(
		filterByPermissions(getNavigationItems().resourceItems, user ?? null, permissionsManifest)
	);
	const adminItems = $derived(filterByPermissions(getNavigationItems().adminItems, user ?? null, permissionsManifest));
	const shortcutItems = $derived.by(() => {
		const items: NavigationItem[] = [...overviewItems, ...deployItems, ...resourceItems, ...adminItems];
		return flattenNavigationItems(items).filter((item) => item.shortcut?.length);
	});

	$effect(() => {
		if (!user) {
			return;
		}
		void environmentStatusStore.start();
		versionStore.start();
		return () => {
			environmentStatusStore.stop();
			versionStore.stop();
		};
	});

	$effect(() => {
		if (!versionStore.buildChanged) return;
		untrack(() => {
			if (upgradeJobStore.reloadsOnBuildChange) {
				void BaseAPIService.reloadForNewBuild();
				return;
			}
			toast.info(m.upgrade_build_changed_title(), {
				id: 'arcane-build-changed',
				description: m.upgrade_build_changed_description(),
				duration: Number.POSITIVE_INFINITY,
				action: {
					label: m.update_center_step_reload(),
					onClick: () => void BaseAPIService.reloadForNewBuild()
				}
			});
		});
	});

	if (browser) {
		afterNavigate((event) => {
			if (!event.from) {
				return;
			}

			if (isMobile.current || isTablet.current) {
				window.scrollTo({ top: 0, left: 0, behavior: 'auto' });
			}
		});
	}

	function handleNavigationShortcut(event: KeyboardEvent) {
		if (event.defaultPrevented) return;
		if (userStore.current?.preferences?.keyboardShortcutsEnabled === false) return;
		if (isMobile.current || isTablet.current) return;
		if (isEditableTarget(event.target)) return;

		const match = shortcutItems.find(
			(item: NavigationItem) => item.shortcut && matchesShortcutEvent(item.shortcut, event)
		);
		if (!match) return;

		event.preventDefault();
		// oxvelte-disable-next-line svelte/no-navigation-without-resolve -- Navigation items contain resolved URLs.
		goto(match.url);
	}

	function flattenNavigationItems(items: NavigationItem[]): NavigationItem[] {
		return items.flatMap((item) => [item, ...(item.items ? flattenNavigationItems(item.items) : [])]);
	}
</script>

<svelte:window onkeydown={handleNavigationShortcut} />

{#snippet page()}
	{#key user?.id}
		{@render children()}
	{/key}
{/snippet}

<Sidebar.Provider class={isMobile.current ? 'h-auto min-h-dvh' : 'isolate'}>
	{#if isMobile.current}
		<main class="relative z-(--arcane-z-content) flex-1">
			<section class="px-3 pt-5 pb-(--mobile-floating-nav-offset,6rem)">
				{@render page()}
			</section>
		</main>

		<MobileNav {user} {versionInformation} {swarmEnabled} {podmanStatuses} {permissionsManifest} />
	{:else}
		<BackdropImage />
		<AppSidebar
			{versionInformation}
			{user}
			{swarmEnabled}
			{podmanStatuses}
			{permissionsManifest}
			onOpenSearch={() => (quickSearchOpen = true)}
		/>

		<div class="relative z-(--arcane-z-content) my-2 mr-2 h-screen-inset-1 min-w-0 flex-1">
			<!-- The glass lives on its own layer so it never becomes the containing block for fixed page content. -->
			<div aria-hidden="true" class="shell-glass pointer-events-none absolute inset-0 rounded-2xl"></div>
			<main data-slot="shell-main" class="relative h-full overflow-y-auto rounded-2xl">
				<section class="h-full p-3 sm:p-5">
					{@render page()}
				</section>
			</main>
		</div>
	{/if}
</Sidebar.Provider>

{#each plugins.at('app') as { plugin, environments } (plugin.id)}
	<PluginFrame {environments} {plugin} target="app" />
{/each}
{#if canReadActivities}
	<ActivityCenter />
{/if}

<OperationWatchDialog />
<QuickSearch bind:open={quickSearchOpen} {user} {permissionsManifest} {swarmEnabled} {podmanStatuses} />
