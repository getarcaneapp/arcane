<script lang="ts">
	import {
		DetailMetaStrip,
		DetailSection,
		KeyValueCard,
		KeyValueGrid,
		type DetailMetaItem
	} from '#lib/components/resource-detail/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { ConnectionIcon, LayersIcon, VolumesIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { SwarmServiceInspect } from '#lib/types/swarm.js';
	import { SWARM_STACK_LABEL } from '#lib/utils/docker.js';
	import {
		capitalizeFirstLetter,
		formatDateTimeShort,
		formatRelativeTime,
		truncateImageDigest
	} from '#lib/utils/formatting.js';

	interface Props {
		service: SwarmServiceInspect;
		serviceName: string;
		serviceImage: string;
		labels: Record<string, string>;
	}

	let { service, serviceName, serviceImage, labels }: Props = $props();

	const stackName = $derived(labels?.[SWARM_STACK_LABEL] || '');
	const nodes = $derived((service?.nodes as string[]) || []);
	const versionIndex = $derived(service?.version?.index ?? service?.version?.Index ?? 0);
	const updateStatus = $derived(service?.updateStatus);
	const updateState = $derived(typeof updateStatus?.['State'] === 'string' ? updateStatus['State'] : '');
	const updateMessage = $derived(typeof updateStatus?.['Message'] === 'string' ? updateStatus['Message'] : '');
	const updateCompletedAt = $derived(
		typeof updateStatus?.['CompletedAt'] === 'string' ? updateStatus['CompletedAt'] : ''
	);
	const updateStatusVariant = $derived.by(() => {
		switch (updateState) {
			case 'completed':
				return 'green';
			case 'updating':
			case 'paused':
				return 'amber';
			default:
				return 'red';
		}
	});
	const metaItems = $derived<DetailMetaItem[]>([
		{ icon: VolumesIcon, value: truncateImageDigest(serviceImage) || m.common_na(), mono: true },
		{ icon: LayersIcon, label: m.swarm_stack(), value: stackName || m.common_na() }
	]);
</script>

<div class="space-y-6">
	<DetailMetaStrip items={metaItems} />

	<DetailSection title={m.runtime()}>
		<KeyValueGrid>
			<KeyValueCard label={m.common_name()} valueTitle={m.common_click_to_select()}>{serviceName}</KeyValueCard>

			<KeyValueCard label={m.common_id()} valueTitle={m.common_click_to_select()}>{service.id}</KeyValueCard>

			<KeyValueCard label={m.common_version()} valueTitle={m.common_click_to_select()}>{versionIndex}</KeyValueCard>

			<KeyValueCard label={m.common_created()} valueFormat="text">
				{formatRelativeTime(service.createdAt) || m.common_na()}
				<div class="text-xs font-normal text-muted-foreground">
					{formatDateTimeShort(service.createdAt) || m.common_na()}
				</div>
			</KeyValueCard>

			<KeyValueCard label={m.common_updated()} valueFormat="text">
				{formatRelativeTime(service.updatedAt) || m.common_na()}
				<div class="text-xs font-normal text-muted-foreground">
					{formatDateTimeShort(service.updatedAt) || m.common_na()}
				</div>
			</KeyValueCard>

			<KeyValueCard label={m.nodes()} valueFormat="text">
				{#if nodes.length > 0}
					<div class="flex flex-wrap gap-1.5">
						{#each nodes as node (node)}
							<div class="flex items-center gap-1">
								<ConnectionIcon class="size-3 text-muted-foreground" />
								<span>{node}</span>
							</div>
						{/each}
					</div>
				{:else}
					{m.common_na()}
				{/if}
			</KeyValueCard>

			{#if updateState}
				<KeyValueCard label={m.common_status()} valueFormat="custom" stacked>
					<div class="flex items-center gap-2">
						<Badge variant={updateStatusVariant} minWidth="20">{capitalizeFirstLetter(updateState)}</Badge>
						{#if updateMessage}
							<span class="text-sm text-muted-foreground">{updateMessage}</span>
						{/if}
					</div>
					{#if updateCompletedAt}
						<div class="text-xs text-muted-foreground">
							{formatRelativeTime(updateCompletedAt) || m.common_na()}
						</div>
					{/if}
				</KeyValueCard>
			{/if}
		</KeyValueGrid>
	</DetailSection>
</div>
