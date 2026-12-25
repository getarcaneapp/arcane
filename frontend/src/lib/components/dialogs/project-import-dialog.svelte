<script lang="ts">
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import LabeledSwitch from '#lib/components/form/labeled-switch.svelte';
	import SelectedFileRow from '#lib/components/selected-file-row.svelte';
	import {
		FileDropZone,
		fileRejectedMessage,
		type FileDropZoneProps
	} from '#lib/components/ui/file-drop-zone/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { Progress } from '#lib/components/ui/progress/index.js';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { UploadIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { projectService } from '#lib/services/project-service.js';
	import type { ChunkedUploadProgress } from '#lib/types/ui/upload.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { createProjectNameSchema } from '#lib/utils/compose-flow.js';
	import { destinationEnvironmentId } from '#lib/utils/environments.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		open = $bindable(false),
		onImported
	}: {
		open?: boolean;
		onImported: (environmentId: string) => Promise<void>;
	} = $props();

	const archiveSuffixes = ['.arcane.tar.gz', '.tar.gz', '.tgz'];
	const importSchema = z.object({
		file: z.file(),
		name: createProjectNameSchema(),
		start: z.boolean()
	});

	let file = $state.raw<File | null>(null);
	let nameOverride = $state<string | null>(null);
	let start = $state(false);
	let importing = $state(false);
	let progress = $state.raw<ChunkedUploadProgress | null>(null);
	let pickedEnvironmentId = $state('');
	const environmentId = $derived(destinationEnvironmentId(pickedEnvironmentId, 'projects:create'));
	const canStart = $derived(hasPermission('projects:deploy', environmentId));
	const name = $derived(nameOverride ?? archiveName(file?.name ?? ''));
	const validation = $derived(importSchema.safeParse({ file, name, start: start && canStart }));
	// The name starts out empty and is filled in from the archive, so it isn't reported missing before then.
	const nameError = $derived(
		file || nameOverride !== null
			? validation.error?.issues.find((issue) => issue.path[0] === 'name')?.message
			: undefined
	);
	const percent = $derived(
		progress && progress.totalBytes > 0 ? Math.round((progress.bytesDone / progress.totalBytes) * 100) : 0
	);

	function archiveName(filename: string): string {
		const suffix = archiveSuffixes.find((candidate) => filename.toLowerCase().endsWith(candidate));
		if (!suffix) return filename;
		return filename.slice(0, -suffix.length);
	}

	const onFile: FileDropZoneProps['onUpload'] = async (files) => {
		file = files[0] ?? file;
	};

	const onFileRejected: FileDropZoneProps['onFileRejected'] = async ({ reason, file: rejected }) => {
		toast.error(m.project_import_failed(), { description: `${rejected.name}: ${fileRejectedMessage(reason)}` });
	};

	function reset() {
		file = null;
		nameOverride = null;
		start = false;
		progress = null;
		pickedEnvironmentId = '';
		open = false;
	}

	function handleOpenChange(next: boolean) {
		if (!next && !importing) reset();
	}

	async function handleImport() {
		if (!validation.success || importing) return;
		const request = validation.data;
		const requestedEnvironmentId = environmentId;
		importing = true;
		const result = await tryCatch(
			projectService.importProject(
				request.file,
				{ name: request.name, start: request.start },
				requestedEnvironmentId,
				(next) => (progress = next)
			)
		);
		await handleApiResultWithCallbacks({
			result,
			message: m.project_import_failed(),
			setLoadingState: (value) => (importing = value),
			onSuccess: async (project) => {
				toast.success(m.project_imported({ name: project.name }));
				reset();
				await onImported(requestedEnvironmentId);
			},
			onError: async () => {
				progress = null;
				if (request.start) {
					await onImported(requestedEnvironmentId);
				}
			}
		});
	}
</script>

<ResponsiveDialog
	{open}
	onOpenChange={handleOpenChange}
	title={m.import_project()}
	description={m.import_project_description()}
	contentClass="sm:max-w-xl"
	dismissible={!importing}
>
	<div class="grid min-w-0 gap-y-4 py-4" data-testid="project-import-dialog">
		<EnvironmentDestinationSelect
			bind:value={() => environmentId, (value) => (pickedEnvironmentId = value)}
			permission="projects:create"
			variant="field"
		/>
		{#if file}
			<SelectedFileRow {file} disabled={importing} onRemove={() => (file = null)} />
		{:else}
			<FileDropZone
				onUpload={onFile}
				{onFileRejected}
				accept=".tar.gz,.tgz"
				maxFiles={1}
				fileCount={0}
				disabled={importing}
			/>
		{/if}
		<div class="space-y-2">
			<Label for="import-project-name">{m.project_name()}</Label>
			<Input
				id="import-project-name"
				value={name}
				autocomplete="off"
				disabled={importing}
				oninput={(event) => (nameOverride = event.currentTarget.value)}
				aria-invalid={!!nameError}
			/>
			{#if nameError}
				<p class="text-xs font-medium text-destructive">{nameError}</p>
			{/if}
		</div>
		<LabeledSwitch
			id="import-start"
			checked={start && canStart}
			label={m.start_after_import()}
			disabled={!canStart || importing}
			onCheckedChange={(next) => (start = next)}
		/>
		{#if importing}
			<div class="flex flex-col gap-2" aria-live="polite">
				<div class="flex items-center gap-2 text-sm text-muted-foreground">
					<Spinner class="size-4" />
					<span>{progress && percent < 100 ? m.uploading() : m.importing_project()}</span>
					{#if progress && percent < 100}
						<span class="ml-auto tabular-nums">{percent}%</span>
					{/if}
				</div>
				{#if progress && percent < 100}
					<Progress value={percent} class="h-1.5" />
				{/if}
			</div>
		{/if}
	</div>

	{#snippet footer()}
		<ArcaneButton action="cancel" onclick={reset} disabled={importing} />
		<ArcaneButton
			action="create"
			customLabel={m.import()}
			icon={UploadIcon}
			onclick={handleImport}
			loading={importing}
			disabled={!validation.success || importing}
		/>
	{/snippet}
</ResponsiveDialog>
