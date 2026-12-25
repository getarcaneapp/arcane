<script lang="ts">
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import PruneModePicker, { defaultPruneDuration } from '#lib/components/prune/prune-mode-picker.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import SettingsSection from '#lib/components/settings/settings-section.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import type { Settings } from '#lib/types/settings.js';
	import type { PruneAllRequest } from '#lib/types/system.js';

	interface Props {
		defaults?: Partial<Settings> | null;
		isPruning?: boolean;
		onConfirm?: (request: PruneAllRequest) => void;
		onCancel?: () => void;
	}

	let { defaults = null, isPruning = false, onConfirm = () => {}, onCancel = () => {} }: Props = $props();

	const skipped = z.object({ mode: z.literal('none') }).transform(() => undefined);
	const olderThan = z.object({ mode: z.literal('olderThan'), until: z.string().trim().min(1) });
	// Unknown keys are dropped, so an age only reaches the request with the mode that uses it.
	const requestSchema = z
		.object({
			containers: z.discriminatedUnion('mode', [skipped, z.object({ mode: z.literal('stopped') }), olderThan]),
			images: z.discriminatedUnion('mode', [skipped, z.object({ mode: z.literal(['dangling', 'all']) }), olderThan]),
			networks: z.discriminatedUnion('mode', [skipped, z.object({ mode: z.literal('unused') }), olderThan]),
			volumes: z.discriminatedUnion('mode', [skipped, z.object({ mode: z.literal(['anonymous', 'all']) })]),
			buildCache: z.discriminatedUnion('mode', [skipped, z.object({ mode: z.literal(['unused', 'all']) }), olderThan])
		})
		.transform((groups) => {
			const request: PruneAllRequest = { ...groups };
			for (const key of Object.keys(groups) as (keyof typeof groups)[]) if (!groups[key]) delete request[key];
			return request;
		});

	function getInitialSelection() {
		return {
			containers: {
				mode: defaults?.pruneContainerMode ?? 'stopped',
				until: defaults?.pruneContainerUntil || defaultPruneDuration
			},
			images: {
				mode: defaults?.pruneImageMode ?? 'dangling',
				until: defaults?.pruneImageUntil || defaultPruneDuration
			},
			networks: {
				mode: defaults?.pruneNetworkMode ?? 'unused',
				until: defaults?.pruneNetworkUntil || defaultPruneDuration
			},
			volumes: { mode: defaults?.pruneVolumeMode ?? 'none' },
			buildCache: {
				mode: defaults?.pruneBuildCacheMode ?? 'none',
				until: defaults?.pruneBuildCacheUntil || defaultPruneDuration
			}
		};
	}

	let selection = $state(getInitialSelection());

	const containerModes = [
		{ value: 'none', label: m.none() },
		{ value: 'stopped', label: m.prune_stopped_containers() },
		{ value: 'olderThan', label: m.prune_mode_older_than() }
	];
	const imageModes = [
		{ value: 'none', label: m.none() },
		{ value: 'dangling', label: m.prune_images_mode_dangling() },
		{ value: 'all', label: m.all_unused() },
		{ value: 'olderThan', label: m.prune_mode_older_than() }
	];
	const networkModes = [
		{ value: 'none', label: m.none() },
		{ value: 'unused', label: m.unused_networks() },
		{ value: 'olderThan', label: m.prune_mode_older_than() }
	];
	const volumeModes = [
		{ value: 'none', label: m.none() },
		{ value: 'anonymous', label: m.prune_volumes_mode_anonymous(), destructive: true },
		{ value: 'all', label: m.all_unused(), destructive: true }
	];
	const buildCacheModes = [
		{ value: 'none', label: m.none() },
		{ value: 'unused', label: m.prune_build_cache_mode_unused() },
		{ value: 'all', label: m.prune_build_cache_mode_all() },
		{ value: 'olderThan', label: m.prune_mode_older_than() }
	];

	const request = $derived(requestSchema.safeParse(selection));
	const selectedCount = $derived(Object.keys(request.data ?? {}).length);

	function handleConfirm() {
		if (request.success && selectedCount > 0 && !isPruning) onConfirm(request.data);
	}

	function handleCancel() {
		if (!isPruning) {
			onCancel();
		}
	}
</script>

<div class="space-y-4">
	<SettingsSection>
		<SettingsRow label={m.containers()} description={m.scheduled_prune_containers_description()} layout="wide">
			{#snippet children({ describedBy })}
				<PruneModePicker
					modeOptions={containerModes}
					bind:value={selection.containers.mode}
					bind:untilValue={selection.containers.until}
					disabled={isPruning}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.images()} description={m.prune_images_dialog_description()} layout="wide">
			{#snippet children({ describedBy })}
				<PruneModePicker
					modeOptions={imageModes}
					bind:value={selection.images.mode}
					bind:untilValue={selection.images.until}
					disabled={isPruning}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.resource_networks_cap()} description={m.scheduled_prune_networks_description()} layout="wide">
			{#snippet children({ describedBy })}
				<PruneModePicker
					modeOptions={networkModes}
					bind:value={selection.networks.mode}
					bind:untilValue={selection.networks.until}
					disabled={isPruning}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.resource_volumes_cap()} description={m.prune_volumes_guidance()} layout="wide">
			{#snippet children({ describedBy })}
				<PruneModePicker
					modeOptions={volumeModes}
					bind:value={selection.volumes.mode}
					disabled={isPruning}
					warningTitle={m.prune_volumes_warning_title()}
					warningDescription={
						selection.volumes.mode === 'all'
							? m.prune_volumes_warning_description_all()
							: m.prune_volumes_warning_description()
					}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
		<SettingsRow label={m.build_cache()} description={m.scheduled_prune_build_cache_description()} layout="wide">
			{#snippet children({ describedBy })}
				<PruneModePicker
					modeOptions={buildCacheModes}
					bind:value={selection.buildCache.mode}
					bind:untilValue={selection.buildCache.until}
					disabled={isPruning}
					aria-describedby={describedBy}
				/>
			{/snippet}
		</SettingsRow>
	</SettingsSection>

	<div class="grid grid-cols-2 gap-3">
		<ArcaneButton action="cancel" onclick={handleCancel} disabled={isPruning} class="w-full" />
		<ArcaneButton
			action="remove"
			onclick={handleConfirm}
			disabled={selectedCount === 0 || isPruning}
			loading={isPruning}
			customLabel={m.prune_button({ count: selectedCount })}
			loadingLabel={m.common_action_pruning()}
			class="w-full"
		/>
	</div>
</div>
