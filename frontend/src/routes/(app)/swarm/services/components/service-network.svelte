<script lang="ts">
	import { DetailCard, KeyValueCard, KeyValueGrid } from '#lib/components/resource-detail/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { NetworksIcon, GlobeIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { SwarmServiceNetworkDetail, SwarmServicePort } from '#lib/types/api.js';
	import type { EndpointVirtualIP, NetworkAttachmentConfig } from '#lib/types/api.js';

	interface Props {
		ports: SwarmServicePort[];
		networks: NetworkAttachmentConfig[];
		virtualIPs: EndpointVirtualIP[];
		networkDetails: Record<string, SwarmServiceNetworkDetail>;
	}

	let { ports, networks, virtualIPs, networkDetails }: Props = $props();

	function formatPort(port: SwarmServicePort): string {
		const protocol = port.protocol || 'tcp';
		const target = port.targetPort || 0;
		const published = port.publishedPort || 0;
		const mode = port.publishMode || '';
		if (published) {
			return `${published}:${target}/${protocol}${mode ? ` (${mode})` : ''}`;
		}
		return `${target}/${protocol}`;
	}

	// Match the network detail page's color convention for driver badges
	function driverVariant(driver: string): 'blue' | 'purple' | 'amber' | 'green' | 'gray' {
		if (driver === 'overlay') return 'blue';
		if (driver === 'macvlan') return 'purple';
		if (driver === 'bridge') return 'green';
		if (driver === 'host') return 'amber';
		return 'gray';
	}

	const vipMap = $derived.by(() => {
		const map: Record<string, string> = {};
		for (const vip of virtualIPs) {
			const id = vip.NetworkID;
			const addr = vip.Addr;
			if (id && addr) map[id] = addr;
		}
		return map;
	});
</script>

{#snippet networkAttachment(network: NetworkAttachmentConfig)}
	{const networkId = $derived(network.Target ?? '')}
	{const aliases = $derived(network.Aliases ?? [])}
	{const vip = $derived(vipMap[networkId])}
	{const info = $derived(networkDetails[networkId])}
	<section class="py-5 first:pt-0 last:pb-0">
		{@render networkSummary(info, aliases, networkId)}

		<KeyValueGrid>
			{#if vip}
				<KeyValueCard label={m.networks_service_vip_label()}>{vip}</KeyValueCard>
			{/if}

			<KeyValueCard label={m.common_id()}>{networkId}</KeyValueCard>

			{#if aliases.length > 0}
				<KeyValueCard label={m.containers_aliases()} stacked>
					{#each aliases as alias (alias)}
						<span class="cursor-pointer font-mono break-all select-all">{alias}</span>
					{/each}
				</KeyValueCard>
			{/if}

			{#if info?.configNetwork}
				{@render configurationNetwork(info.configNetwork)}
			{/if}
		</KeyValueGrid>
	</section>
{/snippet}

{#snippet configurationNetwork(configNetwork: NonNullable<SwarmServiceNetworkDetail['configNetwork']>)}
	<div class="border-b border-border/50 py-3 lg:col-span-2 2xl:col-span-3">
		<div>
			<div class="mb-2 flex items-center justify-between">
				<div>
					<div class="text-sm font-semibold text-foreground">{m.config_only()}: {configNetwork.name}</div>
					<div class="mt-1 flex flex-wrap items-center gap-1.5">
						{#if configNetwork.driver}
							<Badge variant="gray" size="sm">{configNetwork.driver}</Badge>
						{/if}
						{#if configNetwork.scope}
							<Badge variant="gray" size="sm">{configNetwork.scope}</Badge>
						{/if}
						{#if configNetwork.options?.['parent']}
							<span class="text-xs text-muted-foreground">{configNetwork.options['parent']}</span>
						{/if}
					</div>
				</div>
				<div class="flex items-center gap-2">
					<Badge variant={configNetwork.enableIPv4 ? 'indigo' : 'gray'} size="sm">
						{configNetwork.enableIPv4 ? m.ipv4_enabled() : m.common_disabled()}
					</Badge>
					<Badge variant={configNetwork.enableIPv6 ? 'indigo' : 'gray'} size="sm">
						{configNetwork.enableIPv6 ? m.ipv6_enabled() : m.common_disabled()}
					</Badge>
				</div>
			</div>
			<div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
				{#if configNetwork.ipv4Configs && configNetwork.ipv4Configs.length > 0}
					{@render IpamConfigList(configNetwork.ipv4Configs, m.ipv4_enabled())}
				{/if}
				{#if configNetwork.ipv6Configs && configNetwork.ipv6Configs.length > 0}
					{@render IpamConfigList(configNetwork.ipv6Configs, m.ipv6_enabled())}
				{/if}
			</div>
		</div>
	</div>
{/snippet}

{#snippet networkSummary(info: SwarmServiceNetworkDetail | undefined, aliases: string[], networkId: string)}
	<div class="flex items-center gap-3 pb-1">
		<div class="rounded-lg bg-info/10 p-2">
			<NetworksIcon class="size-4 text-info" />
		</div>
		<div class="min-w-0 flex-1">
			<div class="text-sm font-semibold break-all text-foreground">
				{info?.name ?? (aliases.length > 0 ? aliases[0] : networkId.slice(0, 12))}
			</div>
			<div class="mt-1 flex flex-wrap items-center gap-2">
				{#if info?.driver}
					<Badge variant={driverVariant(info.driver)} minWidth="20">{info.driver}</Badge>
				{/if}
				{#if info?.scope}
					<Badge variant="gray" minWidth="20">{info.scope}</Badge>
				{/if}
				{#if info?.internal}
					<Badge variant="blue" minWidth="20">{m.internal()}</Badge>
				{/if}
				{#if info?.attachable}
					<Badge variant="green" minWidth="20">{m.attachable()}</Badge>
				{/if}
				{#if info?.ingress}
					<Badge variant="cyan" minWidth="20">{m.ingress()}</Badge>
				{/if}
				{#if info?.configOnly}
					<Badge variant="pink" minWidth="20">{m.config_only()}</Badge>
				{/if}
				{#if info?.configFrom}
					<span class="text-xs text-muted-foreground">{info.configFrom}</span>
				{/if}
			</div>
		</div>
	</div>
{/snippet}

{#snippet IpamConfigList(
	configs: NonNullable<NonNullable<SwarmServiceNetworkDetail['configNetwork']>['ipv4Configs']>,
	heading: string
)}
	{#each configs as cfg (`${cfg.subnet ?? ''}:${cfg.gateway ?? ''}:${cfg.ipRange ?? ''}`)}
		<div class="space-y-1">
			<div class="mb-1 text-xs font-semibold text-muted-foreground">{heading}</div>
			{#if cfg.subnet}
				<div class="flex flex-col sm:flex-row sm:items-center">
					<span class="w-full text-sm font-medium text-muted-foreground sm:w-16">{m.common_subnet()}:</span>
					<code
						class="cursor-pointer rounded-xl bg-muted px-1.5 py-0.5 font-mono text-xs break-all text-muted-foreground select-all sm:text-sm"
					>
						{cfg.subnet}
					</code>
				</div>
			{/if}
			{#if cfg.gateway}
				<div class="flex flex-col sm:flex-row sm:items-center">
					<span class="w-full text-sm font-medium text-muted-foreground sm:w-16">{m.common_gateway()}:</span>
					<code
						class="cursor-pointer rounded-xl bg-muted px-1.5 py-0.5 font-mono text-xs break-all text-muted-foreground select-all sm:text-sm"
					>
						{cfg.gateway}
					</code>
				</div>
			{/if}
			{#if cfg.ipRange}
				<div class="flex flex-col sm:flex-row sm:items-center">
					<span class="w-full text-sm font-medium text-muted-foreground sm:w-16">
						{m.networks_ipam_iprange_label()}:
					</span>
					<code
						class="cursor-pointer rounded-xl bg-muted px-1.5 py-0.5 font-mono text-xs break-all text-muted-foreground select-all sm:text-sm"
					>
						{cfg.ipRange}
					</code>
				</div>
			{/if}
		</div>
	{/each}
{/snippet}

<div class="space-y-6">
	<DetailCard
		icon={GlobeIcon}
		title={m.common_port_mappings()}
		empty={ports.length === 0}
		emptyMessage={m.containers_no_ports()}
	>
		<div class="flex flex-wrap gap-2">
			{#each
				ports as port (`${port.publishedPort ?? 'internal'}:${port.targetPort}/${port.protocol}:${port.publishMode ?? ''}`)
			}
				<Badge variant="gray">{formatPort(port)}</Badge>
			{/each}
		</div>
	</DetailCard>

	<DetailCard
		icon={NetworksIcon}
		title={m.resource_networks_cap()}
		empty={networks.length === 0 && virtualIPs.length === 0}
		emptyMessage={m.containers_no_networks_connected()}
	>
		<div class="divide-y divide-border/60">
			{#each networks as network (network.Target)}
				{@render networkAttachment(network)}
			{/each}
		</div>
	</DetailCard>
</div>
