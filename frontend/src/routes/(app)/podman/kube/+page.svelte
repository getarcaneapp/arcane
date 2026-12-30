<script lang="ts">
	import { resolve } from '$app/paths';
	import type { KubeGenerateRequest } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Badge } from '@getarcaneapp/ui/badge';
	import { Checkbox } from '@getarcaneapp/ui/checkbox';
	import { Label } from '@getarcaneapp/ui/label';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import CodePanel from '#lib/components/code-panel.svelte';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import LabeledSwitch from '#lib/components/form/labeled-switch.svelte';
	import SearchableSelect from '#lib/components/form/searchable-select.svelte';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import EmptyState from '#lib/components/states/empty-state.svelte';
	import { useUnsavedChangesGuard } from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
	import { ArrowLeftIcon, CloseIcon, LayersIcon, TerminalIcon, TrashIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { podmanKubeGenerateSourcesQuery, podmanKubeNetworksQuery } from '#lib/query/podman.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { podmanService } from '#lib/services/podman-service.js';
	import { PODMAN_KUBE_GENERATE_TYPES } from '#lib/types/ui/podman.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { templateBtnClass } from '#lib/utils/compose-flow.js';
	import { destinationEnvironmentId } from '#lib/utils/environments.js';
	import { withOccurrenceKeys } from '#lib/utils/formatting.js';
	import { shownPodmanEnvironments } from '#lib/utils/podman.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let { data } = $props();
	const queryClient = useQueryClient();

	const podmanEnvs = $derived(shownPodmanEnvironments(data.podmanStatuses, 'podman-kube:create'));
	let picked = $state('');
	const environmentId = $derived(destinationEnvironmentId(picked, 'podman-kube:create', podmanEnvs));

	let yaml = $state('');
	// YAML that was last generated or played, so leaving loses nothing new.
	let settledYaml = $state('');
	useUnsavedChangesGuard(() => yaml.trim() !== '' && yaml !== settledYaml);
	let start = $state(true);
	let replace = $state(false);
	let generateOpen = $state(false);
	let generateType = $state<NonNullable<KubeGenerateRequest['type']>>('pod');
	let generateService = $state(false);
	const loading = $state({ play: false, down: false, generate: false });

	type PickerItem = { value: string; label: string; hint?: string };
	type EnvironmentSelection = {
		environmentId: string;
		networks: string[];
		generateNames: string[];
		resultLines: string[];
	};

	let storedSelection = $state.raw<EnvironmentSelection>({
		environmentId: '',
		networks: [],
		generateNames: [],
		resultLines: []
	});
	const selection = $derived.by<EnvironmentSelection>(() => {
		if (storedSelection.environmentId === environmentId) {
			return storedSelection;
		}
		return { environmentId, networks: [], generateNames: [], resultLines: [] };
	});

	function updateSelection(patch: Partial<Omit<EnvironmentSelection, 'environmentId'>>) {
		storedSelection = { ...selection, ...patch };
	}

	const networksQuery = createQuery(() => ({
		...podmanKubeNetworksQuery(environmentId),
		enabled: podmanEnvs.length > 0 && hasPermission('networks:list', environmentId)
	}));

	const networkItems = $derived<PickerItem[]>(
		(networksQuery.data?.data ?? []).map((network) => ({ value: network.name, label: network.name }))
	);

	const generateSourcesQuery = createQuery(() => ({
		...podmanKubeGenerateSourcesQuery(environmentId),
		enabled: generateOpen
	}));

	function toggleValue(selected: string[], value: string) {
		return selected.includes(value) ? selected.filter((entry) => entry !== value) : [...selected, value];
	}

	async function invalidatePods(targetId: string) {
		await Promise.all([
			queryClient.invalidateQueries({ queryKey: queryKeys.podman.environment(targetId) }),
			queryClient.invalidateQueries({ queryKey: queryKeys.podman.podsAll })
		]);
	}

	const yamlSchema = z.string().refine((value) => value.trim() !== '', {
		error: () => m.common_field_required({ field: m.podman_kube_yaml() })
	});
	const hasYaml = $derived(yamlSchema.safeParse(yaml).success);

	const generateSchema = z.object({
		names: z.array(z.string()).min(1, {
			error: () => m.common_field_required({ field: m.podman_kube_generate_names() })
		}),
		type: z.enum(PODMAN_KUBE_GENERATE_TYPES),
		service: z.boolean()
	});
	const generateValidation = $derived(
		generateSchema.safeParse({ names: selection.generateNames, type: generateType, service: generateService })
	);

	async function handlePlay() {
		if (!hasYaml) return;
		const targetId = environmentId;
		const playYaml = yaml;
		loading.play = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(
				podmanService.kubePlay(
					{ yaml: playYaml, start, replace, networks: selection.networks.length > 0 ? selection.networks : undefined },
					targetId
				)
			),
			message: m.podman_kube_play_failed(),
			setLoadingState: (value) => (loading.play = value),
			onSuccess: async (report) => {
				if ((report.pods ?? []).some((pod) => (pod.containerErrors ?? []).length > 0)) {
					toast.error(
						report.pods?.length === 1
							? m.podman_kube_play_partial_one()
							: m.podman_kube_play_partial({ count: report.pods?.length ?? 0 })
					);
				} else {
					settledYaml = playYaml;
					toast.success(
						report.pods?.length === 1
							? m.podman_kube_play_success_one()
							: m.podman_kube_play_success({ count: report.pods?.length ?? 0 })
					);
				}
				await invalidatePods(targetId);
				if (targetId !== environmentId) return;
				const podLines = (report.pods ?? []).flatMap((pod) => {
					const id = pod.id.slice(0, 12);
					const count = pod.containers?.length ?? 0;
					const created =
						count === 1 ? m.podman_kube_pod_created_one({ id }) : m.podman_kube_pod_created({ id, count });
					return [created, ...(pod.containerErrors ?? [])];
				});
				updateSelection({
					resultLines: [...podLines, ...(report.volumes ?? []).map((volume) => volume.name)]
				});
			}
		});
	}

	function handleDown() {
		if (!hasYaml) return;
		const targetId = environmentId;
		const downYaml = yaml;
		openConfirmDialog({
			title: m.common_down(),
			message: m.podman_kube_down_confirm(),
			checkboxes: [{ id: 'force', label: m.podman_kube_force_description() }],
			confirm: {
				label: m.common_down(),
				destructive: true,
				button: 'stop',
				action: async (checkboxStates) => {
					loading.down = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(
							podmanService.kubeDown({ yaml: downYaml, force: checkboxStates['force'] === true }, targetId)
						),
						message: m.podman_kube_down_failed(),
						setLoadingState: (value) => (loading.down = value),
						onSuccess: async (report) => {
							toast.success(
								report.rmReport?.length === 1
									? m.podman_kube_down_success_one()
									: m.podman_kube_down_success({ count: report.rmReport?.length ?? 0 })
							);
							await invalidatePods(targetId);
							if (targetId !== environmentId) return;
							updateSelection({
								resultLines: (report.rmReport ?? []).map((pod) =>
									m.podman_kube_pod_removed({ id: pod.id.slice(0, 12) })
								)
							});
						}
					});
				}
			}
		});
	}

	function handleGenerate() {
		if (!generateValidation.success) return;
		const values = generateValidation.data;
		if (!hasYaml) {
			return generate(values);
		}
		openConfirmDialog({
			title: m.replace_yaml_title(),
			message: m.replace_yaml_description(),
			confirm: { label: m.replace(), destructive: true, button: 'confirm', action: () => generate(values) }
		});
	}

	async function generate(values: z.infer<typeof generateSchema>) {
		const targetId = environmentId;
		loading.generate = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(podmanService.kubeGenerate({ ...values, service: values.service || undefined }, targetId)),
			message: m.podman_kube_generate_failed(),
			setLoadingState: (value) => (loading.generate = value),
			onSuccess: (response) => {
				if (targetId !== environmentId) return;
				yaml = response.yaml;
				settledYaml = response.yaml;
				generateOpen = false;
			}
		});
	}
</script>

{#snippet multiSelect(
	id: string,
	items: PickerItem[],
	selected: string[],
	isLoading: boolean,
	setSelected: (value: string[]) => void
)}
	<div class="flex min-w-0 flex-wrap items-center gap-1.5">
		<SearchableSelect
			triggerId={id}
			items={items.map((item) => ({ ...item, selected: selected.includes(item.value) }))}
			closeOnSelect={false}
			{isLoading}
			onSelect={(value) => setSelected(toggleValue(selected, value))}
			class="min-w-48"
		/>
		{#each selected as name (name)}
			<Badge variant="secondary">
				{name}
				<button
					type="button"
					aria-label={m.common_remove()}
					onclick={() => setSelected(selected.filter((entry) => entry !== name))}
				>
					<CloseIcon class="size-3" />
				</button>
			</Badge>
		{/each}
	</div>
{/snippet}

<div class="flex h-full min-h-0 flex-col">
	<div class="sticky top-0 mb-2 border-b">
		<div
			class="mx-auto flex min-h-16 max-w-full flex-wrap items-center justify-between gap-x-4 gap-y-2 px-2 py-2 sm:px-6"
		>
			<div class="flex items-center gap-4">
				<ArcaneButton
					action="base"
					tone="ghost"
					href={resolve('/(app)/podman/pods')}
					class="gap-2 bg-transparent"
					icon={ArrowLeftIcon}
					customLabel={m.common_back()}
				/>
				<div class="hidden h-4 w-px bg-border sm:block"></div>
				<div class="hidden items-center gap-2 sm:flex">
					<LayersIcon class="size-4 text-muted-foreground" />
					<h1 class="text-2xl font-semibold">{m.podman_kube_title()}</h1>
				</div>
			</div>

			{#if podmanEnvs.length > 0}
				<div class="flex flex-wrap items-center gap-2">
					<EnvironmentDestinationSelect
						bind:value={() => environmentId, (value) => (picked = value)}
						permission="podman-kube:create"
						environments={podmanEnvs}
					/>
					{#if hasPermission('podman-kube:delete', environmentId) && hasYaml}
						<ArcaneButton
							action="base"
							tone="ghost"
							icon={TrashIcon}
							customLabel={m.common_down()}
							onclick={handleDown}
							loading={loading.down}
							disabled={loading.play || loading.down}
						/>
					{/if}
					<ArcaneButton
						action="deploy"
						tone="ghost"
						class={`${templateBtnClass} gap-2`}
						customLabel={m.podman_kube_play()}
						onclick={handlePlay}
						loading={loading.play}
						disabled={loading.play || loading.down || !hasYaml}
					/>
				</div>
			{/if}
		</div>
	</div>

	{#if podmanEnvs.length === 0}
		<div class="mx-auto w-full max-w-full px-6 py-6">
			<EmptyState icon={LayersIcon} title={m.common_unavailable()} description={m.podman_environments_unavailable()} />
		</div>
	{:else}
		<div class="flex min-h-0 flex-1 flex-col gap-3">
			<div class="flex shrink-0 flex-wrap items-center gap-x-6 gap-y-3">
				<div class="flex items-center gap-2">
					<Checkbox id="kube-start" checked={start} onCheckedChange={(checked) => (start = checked === true)} />
					<Label for="kube-start" weight="normal">{m.podman_kube_start()}</Label>
				</div>
				<div class="flex items-center gap-2">
					<Checkbox id="kube-replace" checked={replace} onCheckedChange={(checked) => (replace = checked === true)} />
					<Label for="kube-replace" weight="normal">{m.podman_kube_replace()}</Label>
				</div>
				<div class="flex min-w-72 items-center gap-2">
					<Label for="kube-networks" weight="normal" class="shrink-0">{m.resource_networks_cap()}</Label>
					{@render multiSelect('kube-networks', networkItems, selection.networks, networksQuery.isLoading, (value) =>
						updateSelection({ networks: value })
					)}
				</div>
				{#if hasPermission('podman-kube:read', environmentId)}
					<ArcaneButton
						action="base"
						tone="outline"
						icon={TerminalIcon}
						customLabel={m.podman_kube_generate()}
						disabled={loading.play || loading.down}
						onclick={() => (generateOpen = true)}
					/>
				{/if}
			</div>

			{#if selection.resultLines.length > 0}
				<ul class="shrink-0 space-y-1 font-mono text-xs text-muted-foreground">
					{#each withOccurrenceKeys(selection.resultLines) as line (line.key)}
						<li>{line.value}</li>
					{/each}
				</ul>
			{/if}

			<div class="flex min-h-0 flex-1 flex-col">
				<CodePanel
					open={true}
					title={m.podman_kube_yaml()}
					language="yaml"
					validationMode="none"
					bind:value={yaml}
					fileId="podman:kube:yaml"
				/>
			</div>
		</div>
	{/if}
</div>

<ResponsiveDialog
	bind:open={generateOpen}
	title={m.podman_kube_generate()}
	description={m.podman_kube_generate_description()}
	contentClass="sm:max-w-lg"
>
	<div class="space-y-4">
		<div class="space-y-2">
			<Label for="kube-generate-names">{m.podman_kube_generate_names()}</Label>
			{@render multiSelect(
				'kube-generate-names',
				generateSourcesQuery.data ?? [],
				selection.generateNames,
				generateSourcesQuery.isLoading,
				(value) => updateSelection({ generateNames: value })
			)}
		</div>
		<SelectWithLabel
			id="kube-generate-type"
			label={m.common_type()}
			bind:value={() => generateType, (value) => (generateType = value as NonNullable<KubeGenerateRequest['type']>)}
			options={PODMAN_KUBE_GENERATE_TYPES.map((type) => ({ label: type, value: type }))}
		/>
		<LabeledSwitch id="kube-generate-service" label={m.podman_kube_generate_service()} bind:checked={generateService} />
	</div>
	{#snippet footer()}
		<ArcaneButton
			action="create"
			customLabel={m.podman_kube_generate()}
			onclick={handleGenerate}
			loading={loading.generate}
			disabled={loading.generate || !generateValidation.success}
		/>
	{/snippet}
</ResponsiveDialog>
