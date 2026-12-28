<script lang="ts">
	import { dev } from '$app/env';
	import { afterNavigate, beforeNavigate, refreshAll } from '$app/navigation';
	import { navigating, page } from '$app/state';
	import { ButtonTooltip } from '@getarcaneapp/ui/arcane-button';
	import { IsMobile } from '@getarcaneapp/ui/hooks/is-mobile';
	import { setUiLabels } from '@getarcaneapp/ui/labels';
	import * as Tooltip from '@getarcaneapp/ui/tooltip';
	import { QueryClientProvider } from '@tanstack/svelte-query';
	import { SvelteQueryDevtools } from '@tanstack/svelte-query-devtools';
	import { ModeWatcher } from 'mode-watcher';

	import ConfirmDialog from '#lib/components/confirm-dialog/confirm-dialog.svelte';
	import Error from '#lib/components/error.svelte';
	import LoadingIndicator from '#lib/components/loading-indicator.svelte';
	import { Toaster } from '#lib/components/ui/sonner/index.js';
	import { getNavigationTitleForPath } from '#lib/config/navigation-config.js';
	import { uiLabels } from '#lib/config/ui-labels.js';
	import { IsTablet } from '#lib/hooks/is-tablet.svelte.js';
	import {
		clearNavigationBypass,
		guardUnsavedNavigation,
		hasUnsavedChanges,
		shouldBlockUnload
	} from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
	import { m } from '#lib/paraglide/messages.js';
	import { isAuthPagePath } from '#lib/services/api-service.js';
	import settingsStore from '#lib/stores/config-store.svelte.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import { versionStore } from '#lib/stores/version.store.svelte.js';
	import { environmentName } from '#lib/utils/environments.js';
	import { finishNavigation, setTelemetry, startPageView } from '#lib/utils/telemetry.js';

	import type { LayoutProps } from './$types';

	import './layout.css';

	let { data, children }: LayoutProps = $props();

	setUiLabels(uiLabels);

	$effect(() => {
		void setTelemetry(
			{
				traces: settingsStore.runtime.frontendTracingEnabled,
				metrics: settingsStore.runtime.frontendMetricsEnabled,
				logs: settingsStore.runtime.frontendLogsEnabled
			},
			data.versionInformation.currentVersion
		);
	});

	function handleBeforeUnload(event: BeforeUnloadEvent) {
		if (!shouldBlockUnload()) return;
		event.preventDefault();
		event.returnValue = '';
	}

	beforeNavigate((navigation) => {
		if (guardUnsavedNavigation(navigation)) return;
		if (!navigation.willUnload) startPageView(navigation.to?.route.id);
	});

	afterNavigate((navigation) => {
		clearNavigationBypass();
		versionStore.trackLoadedBuild(data.versionInformation);
		finishNavigation(navigation.to?.route.id, navigation.type);
	});

	const isMobile = new IsMobile();
	const isTablet = new IsTablet();

	const toastPosition = $derived.by(() => {
		const preferred = userStore.current?.preferences?.toastPosition;
		if (!preferred || preferred === 'auto') {
			return isMobile.current || isTablet.current ? 'top-center' : 'bottom-right';
		}
		return preferred;
	});

	// Mirror the per-device layout onto <html> for CSS; `$effect.pre` sets it before first paint.
	$effect.pre(() => {
		document.documentElement.setAttribute('data-layout', isMobile.current ? 'mobile' : 'desktop');
	});

	const isAuthPage = $derived(isAuthPagePath(page.url.pathname));

	const showPasswordChangeDialog = $derived(data.passwordChangePending && !isAuthPage);

	const resourceName = $derived.by((): string | undefined => {
		switch (page.route.id) {
			case '/(app)/projects/[projectId]':
				return page.data['project']?.name;
			case '/(app)/containers/[containerId]':
				return page.data['container']?.name;
			case '/(app)/volumes/[volumeName]':
				return page.params['volumeName'];
			case '/(app)/networks/[networkId]':
				return page.data['network']?.name;
			case '/(app)/images/[imageId]':
				return page.data['image']?.repo;
			case '/(app)/podman/pods/[id]':
				return page.data['pod']?.name;
			case '/(app)/podman/quadlets/[name]':
				return page.data['quadlet']?.name;
			case '/(app)/swarm/services/[serviceId]':
				return page.data['service']?.spec?.Name;
			case '/(app)/swarm/stacks/[name]':
				return page.data['stackName'];
			case '/(app)/agents/[id]':
				return page.data['environment']?.name;
			case '/(app)/images/registries/[id]':
				return page.data['registry'] && (page.data['registry'].url || 'docker.io');
			case '/(app)/projects/templates/[id]':
				return page.data['templateData']?.template.name;
			case '/(auth)/mobile/passkey':
				return m.mobile_passkey_page_title();
			default:
				return undefined;
		}
	});

	const titleEnvironmentName = $derived(
		typeof page.data['envId'] === 'string' ? environmentName(page.data['envId']) : undefined
	);

	// Root layout owns the document title; nested <title> tags are never restored on unmount.
	const pageTitle = $derived(
		[
			m.layout_title(),
			settingsStore.current?.instanceName,
			getNavigationTitleForPath(page.url.pathname),
			resourceName,
			titleEnvironmentName
		]
			.filter(Boolean)
			.join(' | ')
	);

	const faviconHash = $derived(settingsStore.current?.customFaviconHash ?? '');
	const pwaIconHash = $derived(settingsStore.current?.customPwaIconHash ?? '');
</script>

<svelte:window onbeforeunload={hasUnsavedChanges() ? handleBeforeUnload : undefined} />

<svelte:head>
	<link rel="icon" href={`/api/app/images/favicon?v=${faviconHash}`} />
	<link rel="apple-touch-icon" sizes="152x152" href={`/api/app/images/pwa/icon-152x152.png?v=${pwaIconHash}`} />
	<link rel="apple-touch-icon" href={`/api/app/images/pwa/icon-192x192.png?v=${pwaIconHash}`} />
	<title>{pageTitle}</title>
</svelte:head>

<QueryClientProvider client={data.queryClient}>
	<Tooltip.Provider>
		<div class="flex min-h-dvh flex-col bg-transparent">
			{#if !data.settings && data.user && page.route.id !== '/(app)/agents/[id]'}
				<Error message={m.error_occurred()} showButton={true} />
			{:else}
				{#if showPasswordChangeDialog}
					{#await
						import('#lib/components/dialogs/first-login-password-dialog.svelte') then {
							default: FirstLoginPasswordDialog
						}
					}
						<FirstLoginPasswordDialog open={showPasswordChangeDialog} onSuccess={() => refreshAll()} />
					{/await}
				{:else}
					{@render children()}
				{/if}
				{#if dev}
					<SvelteQueryDevtools />
				{/if}
			{/if}
		</div>

		<ModeWatcher disableTransitions={false} />
		<Toaster
			position={toastPosition}
			toastOptions={{
				classes: {
					toast: 'border border-primary/30!',
					title: 'text-foreground',
					description: 'text-muted-foreground',
					actionButton: 'bg-primary text-primary-foreground hover:bg-primary/90',
					cancelButton: 'bg-muted text-muted-foreground hover:bg-muted/80',
					closeButton: 'text-muted-foreground hover:text-foreground',
					icon: 'size-6! items-center! justify-center! rounded-full [&_svg]:m-0! [&>svg]:size-3.5',
					success: '[&_[data-icon]]:bg-success/15 [&_[data-icon]]:text-success',
					error: '[&_[data-icon]]:bg-destructive/15 [&_[data-icon]]:text-destructive',
					warning: '[&_[data-icon]]:bg-warning/15 [&_[data-icon]]:text-warning',
					info: '[&_[data-icon]]:bg-info/15 [&_[data-icon]]:text-info'
				}
			}}
		/>
		<ConfirmDialog />
		<ButtonTooltip />
		<LoadingIndicator active={navigating.type !== null} thickness="h-1.5" />
	</Tooltip.Provider>
</QueryClientProvider>
