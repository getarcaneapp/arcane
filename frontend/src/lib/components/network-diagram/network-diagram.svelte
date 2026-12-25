<script lang="ts">
	import { browser } from '$app/env';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import {
		Background,
		BackgroundVariant,
		Controls,
		MiniMap,
		Position,
		SvelteFlow,
		type Edge,
		type Node,
		type XYPosition
	} from '@xyflow/svelte';
	import { mode } from 'mode-watcher';
	import { onMount } from 'svelte';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import RetryBoundary from '#lib/components/retry-boundary.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { EyeOnIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { NetworkTopologyEdge } from '#lib/types/network.js';
	import { cn } from '#lib/utils.js';
	import { userPreferenceState } from '#lib/utils/user-preferences.js';

	import type { EnvironmentTopology } from './topology.js';

	import '@xyflow/svelte/dist/style.css';

	let {
		topology,
		class: className = ''
	}: {
		topology: Pick<EnvironmentTopology, 'nodes' | 'edges'>;
		class?: string;
	} = $props();

	type TopologyNode = EnvironmentTopology['nodes'][number];

	function nodeResourceId(node: TopologyNode): string {
		const prefix = `${node.environmentId}/`;
		return node.id.startsWith(prefix) ? node.id.slice(prefix.length) : node.id;
	}

	let isReady = $state(false);

	onMount(() => {
		isReady = true;
	});

	type DiagramNodeData = {
		resourceId: string;
		environmentId: string;
		kind: 'network' | 'container';
		label: string;
	};

	type DiagramLayout = {
		networkPositions: Record<string, XYPosition>;
		containerPositions: Record<string, XYPosition>;
	};

	type ContainerConnection = {
		address: string;
		networkName?: string;
	};

	type NodePalette = {
		background: string;
		surface: string;
		border: string;
		text: string;
	};

	const visibleDefaults = userPreferenceState('topologyDefaultNetworks', {});

	const presentDefaults = $derived(
		topology.nodes
			.filter((node) => node.type === 'network' && node.metadata.isDefault)
			.sort((left, right) => left.name.localeCompare(right.name))
	);
	const visibleDefaultsCount = $derived(
		presentDefaults.filter((node) => visibleDefaults.current[node.id] !== false).length
	);

	const visibleNetworkIds = $derived(
		new Set(
			topology.nodes
				.filter(
					(node) => node.type === 'network' && (!node.metadata.isDefault || visibleDefaults.current[node.id] !== false)
				)
				.map((node) => node.id)
		)
	);
	const visibleEdges = $derived(topology.edges.filter((edge) => visibleNetworkIds.has(edge.source)));
	const visibleContainerIds = $derived(new Set(visibleEdges.map((edge) => edge.target)));
	const allEdgeTargets = $derived(new Set(topology.edges.map((edge) => edge.target)));

	const networkNodes = $derived(
		topology.nodes.filter((node) => node.type === 'network' && visibleNetworkIds.has(node.id))
	);
	const containerNodes = $derived(
		topology.nodes.filter(
			(node) => node.type === 'container' && (visibleContainerIds.has(node.id) || !allEdgeTargets.has(node.id))
		)
	);
	const isDarkMode = $derived(mode.current === 'dark');

	const canvasTheme = $derived.by(() => {
		if (isDarkMode) {
			return {
				edgeLabel: '#cbd5e1',
				edgeStroke: 'rgba(148, 163, 184, 0.42)',
				backgroundDots: 'rgba(148, 163, 184, 0.22)',
				minimapBackground: 'rgba(15, 23, 42, 0.92)',
				minimapMask: 'rgba(15, 23, 42, 0.45)',
				minimapMaskStroke: 'rgba(148, 163, 184, 0.34)',
				nodeShadow: '0 18px 52px rgba(2, 6, 23, 0.42)'
			};
		}
		return {
			edgeLabel: '#475569',
			edgeStroke: 'rgba(71, 85, 105, 0.55)',
			backgroundDots: 'rgba(100, 116, 139, 0.18)',
			minimapBackground: 'rgba(248, 250, 252, 0.95)',
			minimapMask: 'rgba(15, 23, 42, 0.12)',
			minimapMaskStroke: 'rgba(15, 23, 42, 0.28)',
			nodeShadow: '0 16px 40px rgba(15, 23, 42, 0.08)'
		};
	});

	function networkPalette(driver?: string, darkMode = false): NodePalette {
		if (darkMode) {
			switch ((driver ?? '').toLowerCase()) {
				case 'bridge':
					return { background: '#083344', surface: '#0f172a', border: '#22d3ee', text: '#cffafe' };
				case 'overlay':
					return { background: '#3b0764', surface: '#111827', border: '#a855f7', text: '#f3e8ff' };
				case 'ipvlan':
					return { background: '#7c2d12', surface: '#111827', border: '#fb923c', text: '#ffedd5' };
				case 'macvlan':
					return { background: '#881337', surface: '#111827', border: '#f472b6', text: '#fce7f3' };
				default:
					return { background: '#1e293b', surface: '#0f172a', border: '#94a3b8', text: '#e2e8f0' };
			}
		}

		switch ((driver ?? '').toLowerCase()) {
			case 'bridge':
				return { background: '#ecfeff', surface: '#ffffff', border: '#0891b2', text: '#155e75' };
			case 'overlay':
				return { background: '#f5f3ff', surface: '#ffffff', border: '#7c3aed', text: '#5b21b6' };
			case 'ipvlan':
				return { background: '#fff7ed', surface: '#ffffff', border: '#ea580c', text: '#9a3412' };
			case 'macvlan':
				return { background: '#fff1f2', surface: '#ffffff', border: '#e11d48', text: '#9f1239' };
			default:
				return { background: '#f8fafc', surface: '#ffffff', border: '#64748b', text: '#334155' };
		}
	}

	function containerPalette(status?: string, darkMode = false): NodePalette {
		if (darkMode) {
			switch ((status ?? '').toLowerCase()) {
				case 'running':
					return { background: '#064e3b', surface: '#0f172a', border: '#34d399', text: '#d1fae5' };
				case 'paused':
					return { background: '#78350f', surface: '#111827', border: '#fbbf24', text: '#fef3c7' };
				case 'exited':
				case 'dead':
					return { background: '#7f1d1d', surface: '#111827', border: '#f87171', text: '#fee2e2' };
				default:
					return { background: '#1e293b', surface: '#0f172a', border: '#94a3b8', text: '#e2e8f0' };
			}
		}

		switch ((status ?? '').toLowerCase()) {
			case 'running':
				return { background: '#ecfdf5', surface: '#ffffff', border: '#10b981', text: '#065f46' };
			case 'paused':
				return { background: '#fffbeb', surface: '#ffffff', border: '#f59e0b', text: '#92400e' };
			case 'exited':
			case 'dead':
				return { background: '#fef2f2', surface: '#ffffff', border: '#ef4444', text: '#991b1b' };
			default:
				return { background: '#f8fafc', surface: '#ffffff', border: '#64748b', text: '#334155' };
		}
	}

	function nodeLabel(node: TopologyNode): string {
		if (node.type === 'network') {
			const suffix = node.metadata.driver ? ` · ${node.metadata.driver}` : '';
			return `${node.name}${suffix}`;
		}

		const status = node.metadata.status ? ` · ${node.metadata.status}` : '';
		return `${node.name}${status}`;
	}

	function nodeTitle(node: TopologyNode): string {
		if (node.type === 'network') {
			return [
				node.name,
				node.environmentName,
				node.metadata.driver ? `Driver: ${node.metadata.driver}` : null,
				node.metadata.scope ? `Scope: ${node.metadata.scope}` : null,
				node.metadata.isDefault ? 'Default Docker network' : null
			]
				.filter(Boolean)
				.join('\n');
		}

		return [
			node.name,
			node.environmentName,
			node.metadata.status ? `Status: ${node.metadata.status}` : null,
			node.metadata.image ?? null
		]
			.filter(Boolean)
			.join('\n');
	}

	function edgeLabel(edge: NetworkTopologyEdge): string | undefined {
		const labels = [edge.ipv4Address, edge.ipv6Address].filter(Boolean);
		if (labels.length === 0) {
			return undefined;
		}
		return labels.join(' | ');
	}

	function containerSourceMap(edges: NetworkTopologyEdge[]): Record<string, string[]> {
		const map: Record<string, string[]> = {};
		for (const edge of edges) {
			map[edge.target] = [...(map[edge.target] ?? []), edge.source];
		}
		return map;
	}

	function containerConnections(
		edges: NetworkTopologyEdge[],
		networksById: Record<string, TopologyNode>,
		sourceOrder: Record<string, number>
	): Record<string, ContainerConnection[]> {
		const map: Record<string, ContainerConnection[]> = {};

		const orderedEdges = [...edges].sort((left, right) => {
			const leftOrder = sourceOrder[left.source] ?? Number.MAX_SAFE_INTEGER;
			const rightOrder = sourceOrder[right.source] ?? Number.MAX_SAFE_INTEGER;
			if (leftOrder !== rightOrder) {
				return leftOrder - rightOrder;
			}
			return left.target.localeCompare(right.target);
		});

		for (const edge of orderedEdges) {
			const address = edgeLabel(edge);
			if (!address) {
				continue;
			}

			map[edge.target] = [
				...(map[edge.target] ?? []),
				{
					address,
					networkName: networksById[edge.source]?.name
				}
			];
		}

		return map;
	}

	function containerLabel(node: TopologyNode, connections: ContainerConnection[]): string {
		const header = node.metadata.status ? `${node.name} · ${node.metadata.status}` : node.name;
		if (connections.length === 0) {
			return header;
		}

		if (connections.length === 1) {
			return [header, connections[0]!.address].join('\n');
		}
		const details = connections.map((connection) =>
			connection.networkName ? `${connection.networkName}: ${connection.address}` : connection.address
		);
		return [header, ...details].join('\n');
	}

	function buildDiagramLayout(
		networks: TopologyNode[],
		edges: NetworkTopologyEdge[],
		containers: TopologyNode[]
	): DiagramLayout {
		const networkPositions: Record<string, XYPosition> = {};
		const containerPositions: Record<string, XYPosition> = {};
		const sourcesByContainer = containerSourceMap(edges);
		const networkOrder = Object.fromEntries(networks.map((node, index) => [node.id, index]));
		const containersByPrimaryNetwork: Record<string, TopologyNode[]> = {};

		for (const network of networks) {
			containersByPrimaryNetwork[network.id] = [];
		}

		for (const container of containers) {
			const orderedSources = [...(sourcesByContainer[container.id] ?? [])].sort((left, right) => {
				const leftOrder = networkOrder[left] ?? Number.MAX_SAFE_INTEGER;
				const rightOrder = networkOrder[right] ?? Number.MAX_SAFE_INTEGER;
				return leftOrder - rightOrder;
			});
			const primaryNetworkId = orderedSources[0] ?? networks[0]?.id;
			if (!primaryNetworkId) {
				continue;
			}

			containersByPrimaryNetwork[primaryNetworkId] = [
				...(containersByPrimaryNetwork[primaryNetworkId] ?? []),
				container
			];
		}

		for (const groupedContainers of Object.values(containersByPrimaryNetwork)) {
			groupedContainers.sort((left, right) => left.name.localeCompare(right.name));
		}

		const maxGroupSize = Math.max(...Object.values(containersByPrimaryNetwork).map((group) => group.length), 1);
		const columns =
			maxGroupSize <= 2 ? maxGroupSize || 1 : Math.min(4, Math.max(2, Math.ceil(Math.sqrt(maxGroupSize))));

		const networkX = 40;
		const containerStartX = 440;
		const containerColumnGap = 360;
		const containerRowGap = 170;
		const groupGap = 130;
		const minimumGroupHeight = 140;

		let currentTop = 0;
		for (const network of networks) {
			const groupedContainers = containersByPrimaryNetwork[network.id] ?? [];
			const rows = groupedContainers.length === 0 ? 1 : Math.ceil(groupedContainers.length / columns);
			const groupHeight = Math.max(minimumGroupHeight, 96 + (rows - 1) * containerRowGap);
			const networkY = currentTop + Math.max(0, (rows - 1) * containerRowGap * 0.5);

			networkPositions[network.id] = { x: networkX, y: networkY };

			for (const [index, container] of groupedContainers.entries()) {
				const row = Math.floor(index / columns);
				const column = index % columns;

				containerPositions[container.id] = {
					x: containerStartX + column * containerColumnGap,
					y: currentTop + row * containerRowGap
				};
			}

			currentTop += groupHeight + groupGap;
		}

		return {
			networkPositions,
			containerPositions
		};
	}

	let measuredSizes = $state.raw(new Map<string, Node['measured']>());

	const diagramNodes = $derived.by<Node<DiagramNodeData>[]>(() => {
		const networksById = Object.fromEntries(networkNodes.map((node) => [node.id, node]));
		const sourceOrder = Object.fromEntries(networkNodes.map((node, index) => [node.id, index]));
		const connectionsByContainer = containerConnections(visibleEdges, networksById, sourceOrder);
		const layout = buildDiagramLayout(networkNodes, visibleEdges, containerNodes);

		const graphNodes: Node<DiagramNodeData>[] = [];

		for (const node of networkNodes) {
			const palette = networkPalette(node.metadata.driver, isDarkMode);
			graphNodes.push({
				id: node.id,
				measured: measuredSizes.get(node.id),
				position: layout.networkPositions[node.id] ?? { x: 40, y: 0 },
				sourcePosition: Position.Right,
				targetPosition: Position.Left,
				type: 'default',
				class: 'arcane-topology-node arcane-topology-node-network',
				style: [
					'width: 280px',
					'border-radius: 20px',
					'padding: 18px 20px',
					`border: 1px solid ${palette.border}`,
					`background: linear-gradient(135deg, ${palette.background}, ${palette.surface})`,
					`color: ${palette.text}`,
					`box-shadow: ${canvasTheme.nodeShadow}`,
					'font-size: 13px',
					'font-weight: 600'
				].join('; '),
				data: {
					resourceId: nodeResourceId(node),
					environmentId: node.environmentId,
					kind: 'network',
					label: nodeLabel(node)
				},
				ariaLabel: nodeLabel(node),
				domAttributes: {
					title: nodeTitle(node)
				}
			});
		}

		for (const node of containerNodes) {
			const palette = containerPalette(node.metadata.status, isDarkMode);
			graphNodes.push({
				id: node.id,
				measured: measuredSizes.get(node.id),
				position: layout.containerPositions[node.id] ?? { x: 440, y: 0 },
				data: {
					resourceId: nodeResourceId(node),
					environmentId: node.environmentId,
					kind: 'container',
					label: containerLabel(node, connectionsByContainer[node.id] ?? [])
				},
				sourcePosition: Position.Right,
				targetPosition: Position.Left,
				type: 'default',
				class: 'arcane-topology-node arcane-topology-node-container',
				style: [
					'width: 300px',
					'border-radius: 20px',
					'padding: 18px 20px',
					`border: 1px solid ${palette.border}`,
					`background: linear-gradient(135deg, ${palette.background}, ${palette.surface})`,
					`color: ${palette.text}`,
					`box-shadow: ${canvasTheme.nodeShadow}`,
					'white-space: pre-line',
					'font-size: 13px',
					'font-weight: 600'
				].join('; '),
				ariaLabel: nodeLabel(node),
				domAttributes: {
					title: nodeTitle(node)
				}
			});
		}

		const shownIds = new Set(graphNodes.map((node) => node.id));
		for (const id of measuredSizes.keys()) {
			if (!shownIds.has(id)) measuredSizes.delete(id);
		}

		return graphNodes;
	});

	const diagramEdges = $derived.by<Edge[]>(() =>
		visibleEdges.map((edge) => ({
			id: edge.id,
			source: edge.source,
			target: edge.target,
			type: 'step',
			pathOptions: {
				offset: 28
			},
			style: `stroke: ${canvasTheme.edgeStroke}; stroke-width: 1.5;`,
			interactionWidth: 24,
			selectable: false,
			focusable: false
		}))
	);

	function miniMapColor(node: Node): string {
		const kind = (node.data as DiagramNodeData | undefined)?.kind;
		if (kind === 'network') {
			return '#7c3aed';
		}
		return '#10b981';
	}

	function handleNodeClick({ node }: { node: Node }) {
		const data = node.data as DiagramNodeData | undefined;
		if (!data) return;
		const env = encodeURIComponent(data.environmentId);
		if (data.kind === 'network') {
			void goto(resolve(`/(app)/networks/[networkId]?env=${env}`, { networkId: data.resourceId }));
		} else {
			void goto(resolve(`/(app)/containers/[containerId]?env=${env}`, { containerId: data.resourceId }));
		}
	}
</script>

<div class={cn('space-y-4', className)}>
	<div class="flex flex-wrap items-center gap-2">
		<Badge variant="violet">{m.resource_networks_cap()}</Badge>
		<Badge variant="emerald">{m.containers()}</Badge>
		<p class="text-sm text-muted-foreground">{m.networks_topology_hint()}</p>
		{#if presentDefaults.length > 0}
			<div class="ml-auto">
				<DropdownMenu.Root>
					<DropdownMenu.Trigger>
						{#snippet child({ props })}
							<ArcaneButton
								{...props}
								action="base"
								tone="ghost"
								icon={EyeOnIcon}
								customLabel={`${m.networks_topology_default_networks()} (${visibleDefaultsCount}/${presentDefaults.length})`}
								class="border border-input hover:bg-card/60 hover:text-inherit"
							/>
						{/snippet}
					</DropdownMenu.Trigger>
					<DropdownMenu.Content align="end">
						<DropdownMenu.Label>{m.networks_topology_default_networks()}</DropdownMenu.Label>
						<DropdownMenu.Separator />
						{#each presentDefaults as node (node.id)}
							<DropdownMenu.CheckboxItem
								checked={visibleDefaults.current[node.id] !== false}
								onCheckedChange={(checked) =>
									(visibleDefaults.current = { ...visibleDefaults.current, [node.id]: checked === true })
								}
							>
								{node.name} · {node.environmentName}
							</DropdownMenu.CheckboxItem>
						{/each}
					</DropdownMenu.Content>
				</DropdownMenu.Root>
			</div>
		{/if}
	</div>

	{#if topology.nodes.length === 0}
		<div class="rounded-3xl border border-border/70 bg-card px-6 py-16 text-center shadow-sm">
			<p class="text-base font-medium text-foreground">{m.networks_topology_empty()}</p>
		</div>
	{:else if browser && isReady}
		<RetryBoundary>
			<div
				class="network-diagram-shell overflow-hidden rounded-3xl border"
				{@attach () => () => {
					measuredSizes = new Map();
				}}
			>
				<SvelteFlow
					nodes={diagramNodes}
					onnodeschange={(changes) => {
						for (const { id, dimensions } of changes.getByType('dimensions')) {
							measuredSizes.set(id, dimensions);
						}
					}}
					edges={diagramEdges}
					forceColorMode={isDarkMode ? 'dark' : 'light'}
					fitView
					minZoom={0.35}
					maxZoom={1.75}
					zoomOnScroll
					zoomOnPinch
					panOnDrag
					nodesDraggable
					nodesConnectable={false}
					elementsSelectable
					attributionPosition="bottom-left"
					class="network-diagram-flow"
					onnodeclick={handleNodeClick}
				>
					<Controls showLock={false} />
					<MiniMap
						bgColor={canvasTheme.minimapBackground}
						maskColor={canvasTheme.minimapMask}
						maskStrokeColor={canvasTheme.minimapMaskStroke}
						nodeColor={miniMapColor}
						nodeStrokeColor={miniMapColor}
					/>
					<Background variant={BackgroundVariant.Dots} gap={18} size={1.2} bgColor={canvasTheme.backgroundDots} />
				</SvelteFlow>
			</div>
		</RetryBoundary>
	{/if}
</div>

<style>
	.network-diagram-shell {
		--diagram-shell-background:
			radial-gradient(circle at top left, rgba(125, 211, 252, 0.18), transparent 28%),
			radial-gradient(circle at top right, rgba(196, 181, 253, 0.2), transparent 24%),
			linear-gradient(180deg, rgba(248, 250, 252, 0.96), rgba(255, 255, 255, 0.98));
		--diagram-shell-border: color-mix(in srgb, var(--border) 72%, transparent);
		--diagram-shell-shadow: 0 20px 60px rgba(15, 23, 42, 0.08);
		--diagram-node-hover-shadow: 0 24px 56px rgba(15, 23, 42, 0.12);
		--diagram-node-selected-shadow: 0 0 0 3px rgba(56, 189, 248, 0.2);
		--diagram-controls-background: rgba(255, 255, 255, 0.96);
		--diagram-controls-foreground: rgb(51, 65, 85);
		--diagram-controls-border: rgba(148, 163, 184, 0.24);
		--diagram-controls-shadow: 0 12px 28px rgba(15, 23, 42, 0.12);
		--diagram-flow-background: #f8fafc;
		--diagram-edge-label-background: rgba(255, 255, 255, 0.96);
		--diagram-minimap-border: rgba(148, 163, 184, 0.24);
		--diagram-minimap-shadow: 0 12px 28px rgba(15, 23, 42, 0.12);
		height: calc(100dvh - 12.5rem);
		min-height: 36rem;
		background: var(--diagram-shell-background);
		border-color: var(--diagram-shell-border);
		box-shadow: var(--diagram-shell-shadow);
	}

	:global(.dark) .network-diagram-shell {
		--diagram-shell-background:
			radial-gradient(circle at top left, rgba(14, 165, 233, 0.14), transparent 28%),
			radial-gradient(circle at top right, rgba(124, 58, 237, 0.16), transparent 24%),
			linear-gradient(180deg, rgba(12, 18, 32, 0.96), rgba(8, 12, 24, 0.98));
		--diagram-shell-border: color-mix(in srgb, var(--border) 82%, transparent);
		--diagram-shell-shadow: 0 24px 72px rgba(2, 6, 23, 0.5);
		--diagram-node-hover-shadow: 0 28px 64px rgba(2, 6, 23, 0.54);
		--diagram-node-selected-shadow: 0 0 0 3px rgba(56, 189, 248, 0.22);
		--diagram-controls-background: rgba(15, 23, 42, 0.92);
		--diagram-controls-foreground: rgb(226, 232, 240);
		--diagram-controls-border: rgba(148, 163, 184, 0.18);
		--diagram-controls-shadow: 0 14px 32px rgba(2, 6, 23, 0.36);
		--diagram-flow-background: #0b1220;
		--diagram-edge-label-background: rgba(15, 23, 42, 0.92);
		--diagram-minimap-border: rgba(148, 163, 184, 0.18);
		--diagram-minimap-shadow: 0 14px 32px rgba(2, 6, 23, 0.36);
	}

	:global(.network-diagram-flow .svelte-flow__renderer) {
		background: transparent;
	}

	:global(.network-diagram-flow.svelte-flow) {
		--xy-background-color: var(--diagram-flow-background);
		--xy-edge-label-background-color: var(--diagram-edge-label-background);
		background-color: var(--diagram-flow-background);
	}

	:global(.network-diagram-flow .svelte-flow__background) {
		background-color: var(--diagram-flow-background) !important;
	}

	:global(.network-diagram-flow .svelte-flow__node.arcane-topology-node) {
		cursor: pointer;
		line-height: 1.45;
		transition:
			transform 180ms ease,
			box-shadow 180ms ease,
			border-color 180ms ease;
	}

	:global(.network-diagram-flow .svelte-flow__node.arcane-topology-node:hover) {
		transform: translateY(-2px);
		box-shadow: var(--diagram-node-hover-shadow);
	}

	:global(.network-diagram-flow .svelte-flow__node.arcane-topology-node.selected) {
		box-shadow: var(--diagram-node-selected-shadow);
	}

	:global(.network-diagram-flow .svelte-flow__controls) {
		border-radius: 18px;
		overflow: hidden;
		border: 1px solid var(--diagram-controls-border);
		box-shadow: var(--diagram-controls-shadow);
	}

	:global(.network-diagram-flow .svelte-flow__controls-button) {
		background: var(--diagram-controls-background);
		color: var(--diagram-controls-foreground);
	}

	:global(.network-diagram-flow .svelte-flow__minimap) {
		border-radius: 18px;
		overflow: hidden;
		border: 1px solid var(--diagram-minimap-border);
		box-shadow: var(--diagram-minimap-shadow);
	}
</style>
