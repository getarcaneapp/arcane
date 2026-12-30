<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import type { QuadletDetail } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Input } from '@getarcaneapp/ui/input';
	import { Label } from '@getarcaneapp/ui/label';
	import * as Select from '@getarcaneapp/ui/select';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import { analyzeQuadlet } from '#lib/components/code-editor/analysis/quadlet.js';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import EmptyState from '#lib/components/states/empty-state.svelte';
	import { useUnsavedChangesGuard } from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
	import { ArrowLeftIcon, FileTextIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { podmanService } from '#lib/services/podman-service.js';
	import { PODMAN_QUADLET_TYPES } from '#lib/types/ui/podman.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { destinationEnvironmentId } from '#lib/utils/environments.js';
	import { shownPodmanEnvironments } from '#lib/utils/podman.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import EditableName from '../../../projects/components/editable-name.svelte';
	import QuadletSetup from '../components/quadlet-setup.svelte';
	import QuadletWorkspaceEditor, {
		createQuadletWorkspace,
		quadletWorkspaceFiles
	} from '../components/quadlet-workspace-editor.svelte';
	import { runQuadletAction, quadletActionPermissions } from '../quadlet-actions';

	let { data } = $props();
	const queryClient = useQueryClient();

	const templates: Record<QuadletDetail['type'], string> = {
		container: '[Unit]\nDescription=\n\n[Container]\nImage=\n\n[Install]\nWantedBy=default.target\n',
		pod: '[Pod]\nPodName=\n',
		kube: '[Kube]\nYaml=\n\n[Install]\nWantedBy=default.target\n',
		network: '[Network]\n',
		volume: '[Volume]\n',
		image: '[Image]\nImage=\n',
		build: '[Build]\nImageTag=\nSetWorkingDirectory=unit\n',
		artifact: '[Artifact]\nArtifact=\n'
	};

	const examples: Record<Exclude<QuadletDetail['type'], 'container'>, string> = {
		pod: '[Pod]\nPodName=web\nPublishPort=8080:80\n\n[Install]\nWantedBy=default.target\n',
		kube: '[Kube]\nYaml=./web.yaml\n\n[Install]\nWantedBy=default.target\n',
		network: '[Network]\nNetworkName=web\nDriver=bridge\n',
		volume: '[Volume]\nVolumeName=web-data\n',
		image: '[Image]\nImage=docker.io/library/nginx:alpine\n',
		build: '[Build]\nImageTag=localhost/web:latest\nFile=./Containerfile\nSetWorkingDirectory=unit\n',
		artifact: '[Artifact]\nArtifact=quay.io/example/artifact:latest\n'
	};

	const podmanEnvironments = $derived(shownPodmanEnvironments(data.podmanStatuses, 'podman-quadlets:create'));
	const quadletEnvironments = $derived(
		shownPodmanEnvironments(data.podmanStatuses, 'podman-quadlets:create', (status) => status.quadletsSupported)
	);
	const installEnvironments = $derived(
		quadletEnvironments.filter((env) => hasPermission('podman-quadlets:create', env.id))
	);
	let picked = $state('');
	const environmentId = $derived(destinationEnvironmentId(picked, 'podman-quadlets:create', installEnvironments));
	const status = $derived(data.podmanStatuses[environmentId]);
	const appsSupported = $derived(status?.quadletAppsSupported === true);

	let baseName = $state('');
	let nameInputRef = $state<HTMLInputElement | null>(null);
	let quadletType = $state<QuadletDetail['type']>('container');
	let content = $state(templates.container);
	let app = $state('');
	let submitting = $state(false);
	let setupOpen = $state(false);
	const canStart = $derived(
		status?.systemdAvailable &&
			hasPermission(quadletActionPermissions.start, environmentId) &&
			!baseName.trim().endsWith('@')
	);
	const workspace = createQuadletWorkspace();
	const leaveGuard = useUnsavedChangesGuard(
		() => !!baseName.trim() || !!app.trim() || content !== templates[quadletType] || workspace.files.length > 0
	);

	const fileName = $derived(`${baseName.trim()}.${quadletType}`);
	const draftAnalysis = $derived(analyzeQuadlet(content, quadletType));
	const analysis = $derived(
		content === templates[quadletType] && !baseName.trim() ? { ...draftAnalysis, diagnostics: [] } : draftAnalysis
	);
	const installSchema = z.object({
		name: z
			.string()
			.trim()
			.min(1, { error: () => m.name_before_install() }),
		content: z.string().refine((value) => value.trim() !== '', { error: () => m.common_required() }),
		app: z.string().trim()
	});
	const validation = $derived(installSchema.safeParse({ name: baseName, content, app }));
	const nameError = $derived(validation.error?.issues.find((issue) => issue.path[0] === 'name')?.message);
	const canSubmit = $derived(
		validation.success && !submitting && !analysis.diagnostics.some((issue) => issue.severity === 'error')
	);

	function replaceDraft(next: QuadletDetail['type'], draft: string, companion?: { name: string; content: string }) {
		function apply() {
			quadletType = next;
			content = draft;
			if (companion && !workspace.files.some((file) => file.relativePath === companion.name))
				workspace.createFile('', companion.name, companion.content);
			workspace.openTab('main');
		}
		if (content === templates[quadletType] || !content.trim() || content === draft) {
			apply();
			return;
		}
		openConfirmDialog({
			title: m.replace_draft(),
			message: m.replace_draft_description(),
			confirm: { label: m.replace(), destructive: true, button: 'confirm', action: async () => apply() }
		});
	}
	function loadExample() {
		if (quadletType === 'container') return;
		let companion: { name: string; content: string } | undefined;
		if (quadletType === 'kube')
			companion = {
				name: 'web.yaml',
				content:
					'apiVersion: v1\nkind: Pod\nmetadata:\n  name: web\nspec:\n  containers:\n    - name: web\n      image: docker.io/library/nginx:alpine\n'
			};
		if (quadletType === 'build')
			companion = { name: 'Containerfile', content: 'FROM docker.io/library/nginx:alpine\n' };
		replaceDraft(quadletType, examples[quadletType], companion);
	}

	function handleTypeChange(value: string) {
		const next = PODMAN_QUADLET_TYPES.find((type) => type === value);
		if (next && next !== quadletType) replaceDraft(next, templates[next]);
	}

	async function handleSubmit(start: boolean) {
		if (!validation.success) return;
		const values = validation.data;
		const installEnvironmentId = environmentId;
		const installFileName = fileName;
		const extraFiles = quadletWorkspaceFiles(workspace);
		submitting = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(
				podmanService.installQuadlet(
					{
						name: installFileName,
						content: values.content,
						extraFiles: extraFiles.length > 0 ? extraFiles : undefined,
						app: (appsSupported && values.app) || undefined
					},
					installEnvironmentId
				)
			),
			message: m.podman_quadlet_install_failed({ name: installFileName }),
			setLoadingState: (value) => (submitting = value),
			onSuccess: async (report) => {
				const errors = Object.entries(report.quadletErrors ?? {});
				if (errors.length > 0) {
					toast.error(m.podman_quadlet_install_failed({ name: installFileName }), {
						description: errors.map(([name, error]) => `${name}: ${error}`).join('\n')
					});
					return;
				}
				toast.success(m.podman_quadlet_install_success({ name: installFileName }));
				if (start)
					await runQuadletAction(installFileName, 'start', installEnvironmentId, () =>
						queryClient.invalidateQueries({ queryKey: queryKeys.podman.environment(installEnvironmentId) })
					);
				await Promise.all([
					queryClient.invalidateQueries({ queryKey: queryKeys.podman.environment(installEnvironmentId) }),
					queryClient.invalidateQueries({ queryKey: queryKeys.podman.quadletsAll })
				]);
				if (leaveGuard.allowLeave()) {
					await goto(
						resolve(`/(app)/podman/quadlets/[name]?env=${encodeURIComponent(installEnvironmentId)}`, {
							name: encodeURIComponent(installFileName)
						})
					);
				}
			}
		});
	}
</script>

{#snippet nameField(variant: 'inline' | 'block')}
	<EditableName
		bind:value={baseName}
		bind:ref={nameInputRef}
		{variant}
		originalValue=""
		placeholder={m.podman_quadlet_name_placeholder()}
		canEdit={!submitting}
		class={variant === 'inline' ? 'hidden sm:block' : undefined}
	/>
{/snippet}

<div class="flex h-full min-h-0 flex-col">
	<div class="sticky top-0 mb-2 border-b">
		<div class="mx-auto flex min-h-16 max-w-full flex-wrap items-center justify-between gap-2 px-2 py-2 sm:px-6">
			<div class="flex items-center gap-4">
				<ArcaneButton
					action="base"
					tone="ghost"
					href={resolve('/(app)/podman/quadlets')}
					class="gap-2 bg-transparent"
					icon={ArrowLeftIcon}
					customLabel={m.common_back()}
				/>
				<div class="hidden h-4 w-px bg-border sm:block"></div>
				{#if quadletEnvironments.length > 0}
					<div class="hidden items-center gap-3 sm:flex">
						{@render nameField('inline')}
					</div>
				{:else}
					<h1 class="text-sm font-semibold">{m.podman_quadlet_install()}</h1>
				{/if}
			</div>

			{#if quadletEnvironments.length > 0}
				<div class="flex flex-wrap items-center gap-2">
					<EnvironmentDestinationSelect
						bind:value={() => environmentId, (value) => (picked = value)}
						permission="podman-quadlets:create"
						environments={installEnvironments}
					/>
					{#if installEnvironments.length > 0}
						<ArcaneButton
							action="create"
							customLabel={m.podman_quadlet_install()}
							loadingLabel={m.common_action_creating()}
							onclick={() => handleSubmit(false)}
							loading={submitting}
							disabled={!canSubmit}
						/>
						{#if canStart}
							<ArcaneButton
								action="start"
								tone="outline"
								customLabel={m.install_and_start()}
								disabled={!canSubmit}
								onclick={() => handleSubmit(true)}
							/>
						{/if}
					{/if}
				</div>
			{/if}
		</div>
	</div>

	{#if quadletEnvironments.length === 0}
		<div class="mx-auto w-full max-w-full px-6 py-6">
			<EmptyState
				icon={FileTextIcon}
				title={m.common_unavailable()}
				description={
					podmanEnvironments.length === 0 ? m.podman_environments_unavailable() : m.podman_quadlets_unsupported()
				}
			/>
		</div>
	{:else}
		<div class="flex min-h-0 flex-1 overflow-hidden">
			<div class="mx-auto h-full w-full max-w-full min-w-0">
				<div class="flex h-full min-h-0 flex-col gap-3">
					<div class="block flex-shrink-0 py-4 sm:hidden">
						{@render nameField('block')}
					</div>

					<div class="flex shrink-0 flex-wrap items-center gap-x-6 gap-y-3">
						<div class="flex items-center gap-2">
							<Label for="quadlet-type" weight="normal" class="shrink-0">{m.common_type()}</Label>
							<Select.Root type="single" value={quadletType} onValueChange={handleTypeChange} disabled={submitting}>
								<Select.Trigger id="quadlet-type" class="h-8 min-w-32">
									<span class="truncate">.{quadletType}</span>
								</Select.Trigger>
								<Select.Content>
									{#each PODMAN_QUADLET_TYPES as type (type)}
										<Select.Item value={type}>.{type}</Select.Item>
									{/each}
								</Select.Content>
							</Select.Root>
						</div>
						{#if quadletType === 'container'}
							<ArcaneButton
								action="base"
								tone="outline"
								customLabel={m.guided_setup()}
								disabled={submitting}
								onclick={() => (setupOpen = true)}
							/>
							<QuadletSetup
								bind:open={setupOpen}
								{environmentId}
								rootless={status?.rootless ?? true}
								onApply={(draft) => replaceDraft('container', draft)}
							/>
						{:else}
							<ArcaneButton
								action="base"
								tone="outline"
								customLabel={m.common_use_template()}
								disabled={submitting}
								onclick={loadExample}
							/>
						{/if}
						{#if nameError}<span class="text-xs text-muted-foreground">{nameError}</span>{/if}
						{#if appsSupported}
							<div class="flex items-center gap-2">
								<Label for="quadlet-app" weight="normal" class="shrink-0" title={m.podman_quadlet_app_description()}>
									{m.podman_quadlet_app()}
								</Label>
								<Input
									id="quadlet-app"
									class="h-8 w-72"
									placeholder={m.podman_quadlet_app_description()}
									bind:value={app}
									disabled={submitting}
								/>
							</div>
						{/if}
					</div>

					<QuadletWorkspaceEditor
						{analysis}
						{workspace}
						mainFileName={baseName.trim() ? fileName : `${m.podman_quadlet_name_placeholder()}.${quadletType}`}
						bind:content
						fileId="podman:quadlets:new"
						version={status?.version}
						{environmentId}
						disabled={submitting}
					/>
				</div>
			</div>
		</div>
	{/if}
</div>
