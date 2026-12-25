<script lang="ts">
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { ArrowRightIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { imageService } from '#lib/services/image-service.js';
	import type { ImageAttestation, ImageAttestationList, ImageDetailSummary } from '#lib/types/image.js';
	import { bytes } from '#lib/utils/formatting.js';

	const ALL_FILTER = '__all__';

	let { image, environmentId }: { image: ImageDetailSummary; environmentId: string } = $props();

	const envId = $derived(environmentId);
	let selectedPlatform = $state(ALL_FILTER);
	let selectedPredicateType = $state(ALL_FILTER);
	let detailsOpen = $state(false);
	let selectedAttestation = $state.raw<ImageAttestation | null>(null);

	function openDetails(attestation: ImageAttestation) {
		selectedAttestation = attestation;
		detailsOpen = true;
	}

	const requestOptions = $derived.by(() => ({
		platform: selectedPlatform === ALL_FILTER ? undefined : selectedPlatform,
		predicateType: selectedPredicateType === ALL_FILTER ? undefined : selectedPredicateType
	}));

	const attestationsPromise = $derived.by(() => {
		if (!image.id || !envId) {
			return Promise.resolve(emptyAttestationList());
		}
		return imageService.getImageAttestationsForEnvironment(envId, image.id, requestOptions);
	});
	const hasActiveFilter = $derived(selectedPlatform !== ALL_FILTER || selectedPredicateType !== ALL_FILTER);
	const selectedPlatformLabel = $derived(
		selectedPlatform === ALL_FILTER ? m.images_attestations_all_platforms() : selectedPlatform
	);
	const selectedPredicateLabel = $derived(
		selectedPredicateType === ALL_FILTER ? m.images_attestations_all_predicates() : selectedPredicateType
	);

	function filterOptions(values: Array<string | undefined>, selected: string): string[] {
		const options = values.filter((value): value is string => Boolean(value));
		if (selected !== ALL_FILTER) {
			options.push(selected);
		}
		return options.filter((value, index) => options.indexOf(value) === index).sort();
	}

	function subjectLabel(attestation: ImageAttestation): string {
		if (!attestation.subject.length) return m.common_na();
		return attestation.subject.map((subject) => subject.name || Object.values(subject.digest).join(', ')).join(', ');
	}

	function emptyAttestationList(): ImageAttestationList {
		return {
			imageRef: image.id,
			subjectDigest: '',
			attestations: []
		};
	}
</script>

<div class="space-y-4">
	{#await attestationsPromise}
		<div class="flex items-center justify-center py-8">
			<Spinner class="size-7" />
			<span class="ml-3 text-sm text-muted-foreground">{m.images_attestations_loading()}</span>
		</div>
	{:then data}
		{const attestations = $derived(data.attestations)}
		{const knownPlatforms = $derived(
			filterOptions(
				attestations.map((attestation) => attestation.platform),
				selectedPlatform
			)
		)}
		{const knownPredicateTypes = $derived(
			filterOptions(
				attestations.map((attestation) => attestation.predicateType),
				selectedPredicateType
			)
		)}
		<div class="flex flex-wrap items-center gap-3">
			<Select.Root type="single" bind:value={selectedPlatform}>
				<Select.Trigger size="sm" class="w-full sm:w-45">
					<span class="truncate">{selectedPlatformLabel}</span>
				</Select.Trigger>
				<Select.Content>
					<Select.Item value={ALL_FILTER}>{m.images_attestations_all_platforms()}</Select.Item>
					{#each knownPlatforms as platform (platform)}
						<Select.Item value={platform}>{platform}</Select.Item>
					{/each}
				</Select.Content>
			</Select.Root>

			<Select.Root type="single" bind:value={selectedPredicateType}>
				<Select.Trigger size="sm" class="w-full sm:w-70">
					<span class="truncate">{selectedPredicateLabel}</span>
				</Select.Trigger>
				<Select.Content>
					<Select.Item value={ALL_FILTER}>{m.images_attestations_all_predicates()}</Select.Item>
					{#each knownPredicateTypes as predicateType (predicateType)}
						<Select.Item value={predicateType}>
							<span class="font-mono text-xs">{predicateType}</span>
						</Select.Item>
					{/each}
				</Select.Content>
			</Select.Root>

			{#if data.source}
				<div class="flex items-center gap-2 text-xs text-muted-foreground sm:ml-auto">
					<span>{m.source()}</span>
					<Badge variant="outline">{data.source === 'daemon' ? m.local() : m.common_registry()}</Badge>
				</div>
			{/if}
		</div>

		{#if attestations.length === 0}
			<div class="rounded-lg bg-muted/40 p-4 text-sm text-muted-foreground">
				{#if hasActiveFilter}
					{m.images_attestations_no_matches()}
				{:else}
					{m.images_attestations_none_found()}
				{/if}
			</div>
		{:else}
			<div class="divide-y divide-border/60 overflow-hidden rounded-lg border border-border/60">
				{#each
					attestations as attestation (attestation.digest + attestation.predicateType + (attestation.platform ?? ''))
				}
					<button
						type="button"
						onclick={() => openDetails(attestation)}
						class="flex w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-muted/40"
					>
						<span class="min-w-0 flex-1 truncate font-mono text-xs font-semibold">{attestation.predicateType}</span>
						{#if attestation.platform}
							<Badge variant="outline" class="shrink-0">{attestation.platform}</Badge>
						{/if}
						<ArrowRightIcon class="size-4 shrink-0 text-muted-foreground" />
					</button>
				{/each}
			</div>
		{/if}
	{:catch}
		<div class="rounded-lg bg-muted/40 p-4">
			<p class="text-sm font-medium">{m.images_attestations_lookup_failed()}</p>
			<p class="mt-1 text-xs text-muted-foreground">{m.images_attestations_lookup_failed_description()}</p>
		</div>
	{/await}

	<ResponsiveDialog bind:open={detailsOpen} title={m.images_attestations_details_title()} contentClass="sm:max-w-2xl">
		{#if selectedAttestation}
			{const attestation = $derived(selectedAttestation)}
			<div class="space-y-4 pb-6">
				<div class="grid gap-3 sm:grid-cols-2">
					<div>
						<div class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
							{m.images_attestations_predicate_type()}
						</div>
						<p class="mt-1 font-mono text-xs break-all">{attestation.predicateType}</p>
					</div>
					<div>
						<div class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
							{m.platform()}
						</div>
						<p class="mt-1 text-xs">{attestation.platform || m.common_na()}</p>
					</div>
					<div>
						<div class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
							{m.images_attestations_statement_type()}
						</div>
						<p class="mt-1 font-mono text-xs break-all">{attestation.statementType || m.common_na()}</p>
					</div>
					<div>
						<div class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
							{m.images_attestations_media_type()}
						</div>
						<p class="mt-1 font-mono text-xs break-all">{attestation.mediaType}</p>
					</div>
					<div>
						<div class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">{m.common_size()}</div>
						<p class="mt-1 text-xs font-medium">{bytes.format(attestation.size)}</p>
					</div>
					<div class="sm:col-span-2">
						<div class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
							{m.images_attestations_digest()}
						</div>
						<p class="mt-1 font-mono text-xs break-all select-all">{attestation.digest}</p>
					</div>
					<div class="sm:col-span-2">
						<div class="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
							{m.images_attestations_subject()}
						</div>
						<p class="mt-1 font-mono text-xs break-all">{subjectLabel(attestation)}</p>
					</div>
				</div>
			</div>
		{/if}
	</ResponsiveDialog>
</div>
