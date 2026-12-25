<script lang="ts">
	import { z } from 'zod/v4';

	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import { FileDropZone, type FileDropZoneProps } from '#lib/components/ui/file-drop-zone/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { THEME_TOKENS, type ThemeDefinition } from '#lib/types/ui/theme.js';
	import type { CustomTheme, ThemePalette } from '#lib/types/user.js';
	import { trySync } from '#lib/utils/try-catch.js';

	type ThemeField = 'json' | 'id' | 'name' | 'light' | 'dark';

	const MAX_CUSTOM_THEMES = 20;
	const MAX_LENGTH = 48;
	const ID_CHARACTERS = 'abcdefghijklmnopqrstuvwxyz0123456789-';
	const HEX_CHARACTERS = '0123456789abcdefABCDEF';
	const COLOR_FUNCTIONS = ['rgb(', 'rgba(', 'hsl(', 'hsla(', 'oklch(', 'oklab('];
	const FUNCTION_CHARACTERS = `${ID_CHARACTERS}ABCDEFGHIJKLMNOPQRSTUVWXYZ%., /`;

	let {
		open = $bindable(false),
		customThemes,
		onSubmit
	}: {
		open: boolean;
		customThemes: readonly ThemeDefinition[];
		onSubmit: (theme: CustomTheme) => Promise<boolean>;
	} = $props();

	let jsonContent = $state('');
	let errors = $state.raw<Partial<Record<ThemeField, string[]>>>({});
	let isLoading = $state(false);

	const atLimit = $derived(customThemes.length >= MAX_CUSTOM_THEMES);
	const fieldLabels: Record<ThemeField, string> = {
		json: m.git_sync_import_content_label(),
		id: m.common_id(),
		name: m.common_name(),
		light: m.sidebar_light_mode(),
		dark: m.sidebar_dark_mode()
	};

	function slugify(value: string): string {
		return value
			.toLowerCase()
			.split('')
			.map((character) => (ID_CHARACTERS.includes(character) ? character : '-'))
			.join('')
			.split('-')
			.filter(Boolean)
			.join('-');
	}

	function isSafeColor(value: unknown): value is string {
		if (typeof value !== 'string' || !CSS.supports('color', value)) {
			return false;
		}
		if (value.startsWith('#')) {
			return (
				value.length >= 4 &&
				value.length <= 9 &&
				[...value].slice(1).every((character) => HEX_CHARACTERS.includes(character))
			);
		}
		const colorFunction = COLOR_FUNCTIONS.find((prefix) => value.startsWith(prefix));
		const inner = value.slice(colorFunction?.length ?? 0, -1);
		return (
			colorFunction !== undefined &&
			value.endsWith(')') &&
			inner.length >= 1 &&
			inner.length <= 64 &&
			[...inner].every((character) => FUNCTION_CHARACTERS.includes(character))
		);
	}

	// Reports missing and invalid tokens as one message each. Unknown tokens are dropped.
	const paletteSchema = z
		.record(z.string(), z.unknown())
		.catch({})
		.superRefine((palette, ctx) => {
			const missing = THEME_TOKENS.filter((token) => palette[token] === undefined);
			const invalid = THEME_TOKENS.filter((token) => palette[token] !== undefined && !isSafeColor(palette[token]));
			if (missing.length > 0) {
				ctx.addIssue({ code: 'custom', message: m.theme_missing_tokens({ tokens: missing.join(', ') }) });
			}
			if (invalid.length > 0) {
				ctx.addIssue({ code: 'custom', message: m.theme_invalid_colors({ tokens: invalid.join(', ') }) });
			}
		})
		.transform((palette) => Object.fromEntries(THEME_TOKENS.map((token) => [token, palette[token]])) as ThemePalette);

	const themeSchema = z
		.record(z.string(), z.unknown(), { error: () => m.theme_json_object_required() })
		// A theme without a custom- ID gets one from its name.
		.transform((theme) => {
			if (typeof theme['id'] === 'string' && theme['id'].startsWith('custom-')) return theme;
			const name = typeof theme['name'] === 'string' ? theme['name'] : '';
			return { ...theme, id: `custom-${slugify(name)}`.slice(0, MAX_LENGTH) };
		})
		.pipe(
			z.object({
				id: z
					.string()
					.regex(/^custom-[a-z0-9-]*$/, { error: () => m.theme_id_invalid(), abort: true })
					.max(MAX_LENGTH, { error: () => m.theme_id_invalid() })
					.refine((id) => !customThemes.some((theme) => theme.id === id), {
						error: (issue) => m.theme_id_in_use({ id: String(issue.input) })
					}),
				name: z
					.string({ error: () => m.theme_name_length() })
					.trim()
					.refine((name) => name !== '' && [...name].length <= MAX_LENGTH, { error: () => m.theme_name_length() }),
				description: z.string().trim().min(1).optional().catch(undefined),
				light: paletteSchema,
				dark: paletteSchema
			})
		);

	const jsonSchema = z
		.string()
		.refine((json) => json.trim() !== '', { error: () => m.git_sync_import_json_required() })
		.transform((json, ctx): unknown => {
			const parsed = trySync(() => JSON.parse(json) as unknown);
			if (parsed.error === null) return parsed.data;
			ctx.addIssue({ code: 'custom', message: m.git_sync_import_invalid_json({ error: parsed.error.message }) });
			return z.NEVER;
		})
		.pipe(themeSchema);

	function close() {
		open = false;
		jsonContent = '';
		errors = {};
	}

	async function handleSubmit() {
		const result = jsonSchema.safeParse(jsonContent);
		if (!result.success) {
			const { formErrors, fieldErrors } = z.flattenError(result.error);
			errors = { ...(formErrors.length > 0 && { json: formErrors }), ...fieldErrors };
			return;
		}

		errors = {};
		isLoading = true;
		const saved = await onSubmit(result.data);
		isLoading = false;
		if (saved) {
			close();
		}
	}

	const onUpload: FileDropZoneProps['onUpload'] = async (files) => {
		const file = files[0];
		if (file) {
			jsonContent = await file.text();
			errors = {};
		}
	};

	const onFileRejected: FileDropZoneProps['onFileRejected'] = () => {
		errors = { json: [m.theme_json_file_required()] };
	};
</script>

<ResponsiveDialog
	{open}
	onOpenChange={(nextOpen) => {
		if (!nextOpen) {
			close();
		}
	}}
	title={m.import_theme()}
	description={m.import_theme_description()}
	contentClass="sm:max-w-2xl"
>
	<div class="grid gap-y-3 py-4">
		{#if atLimit}
			<p class="text-sm text-destructive">{m.theme_limit_reached({ max: MAX_CUSTOM_THEMES })}</p>
		{/if}
		<div class="space-y-1.5">
			<Label for="theme-json-file">{m.git_sync_import_upload_label()}</Label>
			<FileDropZone
				id="theme-json-file"
				accept=".json,application/json"
				multiple={false}
				disabled={atLimit || isLoading}
				{onUpload}
				{onFileRejected}
			/>
		</div>

		<div class="space-y-1.5">
			<Label for="theme-json-content">{m.git_sync_import_content_label()}</Label>
			<Textarea
				id="theme-json-content"
				bind:value={jsonContent}
				placeholder={`{\n  "id": "custom-my-theme",\n  "name": "My Theme",\n  "light": { "background": "#ffffff", ... },\n  "dark": { "background": "#18181b", ... }\n}`}
				mono
				size="sm"
				rows={12}
				disabled={atLimit || isLoading}
			/>
		</div>

		{#if Object.keys(errors).length > 0}
			<ul class="space-y-1 text-sm text-destructive">
				{#each Object.entries(errors) as [field, messages] (field)}
					{#each messages as message (message)}
						<li><span class="font-medium">{fieldLabels[field as ThemeField]}:</span> {message}</li>
					{/each}
				{/each}
			</ul>
		{/if}
	</div>

	{#snippet footer()}
		<SheetFooterActions
			onCancel={close}
			submitLabel={m.import()}
			submitDisabled={atLimit}
			loading={isLoading}
			onSubmit={handleSubmit}
		/>
	{/snippet}
</ResponsiveDialog>
