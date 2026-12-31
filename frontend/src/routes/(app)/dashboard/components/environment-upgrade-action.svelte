<script lang="ts">
	import type { Environment, VersionInfo } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { createQuery } from '@tanstack/svelte-query';

	import UpdateCenterDialog from '#lib/components/dialogs/update-center-dialog.svelte';
	import { DownloadIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { environmentUpgradeAvailableQuery } from '#lib/query/system.js';
	import { environmentStore } from '#lib/stores/environment.store.svelte.js';
	import { hasPermission } from '#lib/utils/auth.js';

	import { shouldLoadEnvironment } from '../overview.helpers';

	// open/upgrading have no $bindable fallback: they bind to per-environment
	// record entries that start out undefined, and binding undefined to a
	// $bindable with a fallback throws props_invalid_value. Undefined reads as falsy.
	let {
		environment,
		versionInfo,
		canUpgrade: canUpgradePermission,
		debug = false,
		onRefreshRequested,
		render = 'both',
		open = $bindable(undefined),
		upgrading = $bindable(undefined)
	}: {
		environment: Environment;
		versionInfo: VersionInfo;
		canUpgrade: boolean;
		debug?: boolean;
		onRefreshRequested?: () => void | Promise<void>;
		render?: 'both' | 'trigger' | 'dialog';
		open?: boolean;
		upgrading?: boolean;
	} = $props();

	const shouldCheckUpgrade = $derived(!!(versionInfo.updateAvailable && canUpgradePermission && !debug));
	const isLocalEnvironment = $derived(environment.id === '0');

	const upgradeCheckEnvironments = $derived(
		environmentStore.available.filter(
			(env) =>
				shouldLoadEnvironment(env) &&
				hasPermission('environments:update', env.id) &&
				hasPermission('system:read', env.id)
		)
	);

	const upgradeAvailabilityQuery = createQuery(() => ({
		...environmentUpgradeAvailableQuery(upgradeCheckEnvironments),
		enabled: shouldCheckUpgrade,
		staleTime: 0
	}));

	const upgradeCheck = $derived(
		upgradeAvailabilityQuery.data?.byEnvironment.find((entry) => entry.environment.id === environment.id)?.data
	);
	const checkingUpgrade = $derived(
		!!(shouldCheckUpgrade && (upgradeAvailabilityQuery.isPending || upgradeAvailabilityQuery.isFetching))
	);

	const updateType = $derived.by(() => {
		if (versionInfo.isSemverVersion) return 'semver';
		if (versionInfo.currentTag && versionInfo.newestDigest) return 'digest';
		return 'none';
	});

	const updateDisplayText = $derived.by(() => {
		if (updateType === 'semver') {
			return versionInfo.newestVersion ?? '';
		}

		if (updateType === 'digest' && versionInfo.newestDigest) {
			const digest = versionInfo.newestDigest;
			return digest.length > 12 ? digest.slice(0, 12) : digest;
		}

		return '';
	});

	// The manager updates a remote Swarm agent through its service, so the agent's own check does not apply.
	const updatesThroughSwarm = $derived(!isLocalEnvironment && !!versionInfo.swarmServiceId);
	const shouldShowUpgrade = $derived(
		canUpgradePermission &&
			(debug ||
				(versionInfo.updateAvailable && (updatesThroughSwarm || (!!upgradeCheck?.canUpgrade && !upgradeCheck.error))))
	);

	const upgradeButtonText = $derived.by(() => {
		if (upgrading) return m.upgrade_in_progress();
		if (checkingUpgrade) return m.upgrade_checking();

		if (updateType === 'digest') {
			const tag = versionInfo.currentTag ?? m.common_image();
			return m.upgrade_update_tag({ tag });
		}

		const version = versionInfo.newestVersion || updateDisplayText;
		if (version) {
			return m.upgrade_to_version({ version });
		}

		return m.upgrade_now();
	});
</script>

{#if shouldShowUpgrade && render !== 'dialog'}
	<ArcaneButton
		action="update"
		class="shrink-0"
		onclick={() => (open = true)}
		disabled={upgrading || checkingUpgrade}
		customLabel={upgradeButtonText}
		icon={DownloadIcon}
	/>
{:else if render !== 'dialog' && shouldCheckUpgrade && !checkingUpgrade && upgradeCheck?.message}
	<span class="max-w-xs text-xs">{upgradeCheck.message}</span>
{/if}

{#if render !== 'trigger'}
	<UpdateCenterDialog
		bind:open
		bind:upgrading
		versionInformation={versionInfo}
		canInstall={shouldShowUpgrade}
		environmentName={isLocalEnvironment ? undefined : environment.name}
		environmentId={environment.id}
		onFinished={onRefreshRequested}
	/>
{/if}
