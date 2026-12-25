<script lang="ts">
	import { z } from 'zod/v4';

	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import { Label } from '#lib/components/ui/label/index.js';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { ImportGitOpsSyncRequest } from '#lib/types/gitops.js';

	type GitOpsImportFormProps = {
		open: boolean;
		environmentId: string;
		onSubmit: (data: ImportGitOpsSyncRequest[]) => void;
		isLoading: boolean;
	};

	let { open = $bindable(false), environmentId = $bindable(), onSubmit, isLoading }: GitOpsImportFormProps = $props();

	let jsonContent = $derived.by(() => {
		void open;
		return '';
	});
	let error = $derived.by<string | null>(() => {
		void open;
		return null;
	});

	const requiredText = z.string().trim().min(1);
	const requiredTextFields = z.object({
		syncName: requiredText,
		gitRepo: requiredText,
		branch: requiredText,
		dockerComposePath: requiredText
	});
	// Optional settings pass through unchanged for the server to check.
	const importSchema = z
		.string()
		.trim()
		.min(1, m.git_sync_import_json_required())
		.transform((json, ctx): unknown => {
			try {
				return JSON.parse(json);
			} catch (e) {
				ctx.addIssue({
					code: 'custom',
					message: m.git_sync_import_invalid_json({ error: e instanceof Error ? e.message : String(e) })
				});
				return z.NEVER;
			}
		})
		.pipe(
			z
				.array(
					z.looseObject({ ...requiredTextFields.shape, autoSync: z.boolean(), syncInterval: z.int() }),
					m.git_sync_import_json_invalid_array()
				)
				.min(1, m.git_sync_import_json_empty())
		);

	function importErrorMessage({ path, message }: z.core.$ZodIssue): string {
		const [index, field] = path;
		if (typeof index !== 'number') return message;
		if (field === undefined || field in requiredTextFields.shape) return m.git_sync_import_missing_fields({ index });
		return m.git_sync_import_invalid_json({ error: `[${index}].${String(field)}: ${message}` });
	}

	function handleSubmit() {
		const result = importSchema.safeParse(jsonContent);
		const issue = result.error?.issues[0];
		error = issue ? importErrorMessage(issue) : null;
		if (result.success) onSubmit(result.data);
	}

	function handleFileUpload(event: Event) {
		const input = event.target as HTMLInputElement;
		if (input.files && input.files[0]) {
			const file = input.files[0];
			const reader = new FileReader();
			reader.onload = (e) => {
				if (e.target?.result) {
					jsonContent = e.target.result as string;
				}
			};
			reader.readAsText(file);
		}
	}
</script>

<ResponsiveDialog
	{open}
	onOpenChange={(nextOpen) => (open = nextOpen)}
	title={m.git_sync_import_title()}
	description={m.git_sync_import_description()}
	contentClass="sm:max-w-2xl"
>
	<div class="grid gap-y-3 py-4">
		<EnvironmentDestinationSelect bind:value={environmentId} permission="gitops:create" variant="field" />
		<div class="space-y-1.5">
			<Label for="json-file">{m.git_sync_import_upload_label()}</Label>
			<input
				id="json-file"
				type="file"
				accept=".json"
				onchange={handleFileUpload}
				class="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm ring-offset-background file:border-0 file:bg-transparent file:text-sm file:font-medium placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:outline-none disabled:cursor-not-allowed disabled:opacity-50"
			/>
		</div>

		<div class="space-y-1.5">
			<Label for="json-content">{m.git_sync_import_content_label()}</Label>
			<Textarea
				id="json-content"
				bind:value={jsonContent}
				placeholder={`[\n  {\n    "syncName": "example-sync",\n    "gitRepo": "my-repo",\n    "branch": "main",\n    "dockerComposePath": "docker-compose.yml",\n    "autoSync": true,\n    "syncInterval": 10,\n    "projectName": "example",\n    "redeployAfterSync": true\n  }\n]`}
				mono
				size="sm"
				class="h-75"
			/>
			{#if error}
				<p class="text-sm text-destructive">{error}</p>
			{/if}
		</div>
	</div>

	{#snippet footer()}
		<SheetFooterActions
			bind:open
			submitLabel={m.git_sync_import_button()}
			loading={isLoading}
			onSubmit={handleSubmit}
		/>
	{/snippet}
</ResponsiveDialog>
