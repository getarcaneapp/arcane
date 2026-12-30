import type { Template, UserPreferences } from '@getarcaneapp/types';
import { arcaneButtonVariants, actionConfigs } from '@getarcaneapp/ui/arcane-button';
import { toast } from 'svelte-sonner';
import { parseDocument } from 'yaml';
import { z } from 'zod/v4';

import { m } from '#lib/paraglide/messages.js';
import { templateService } from '#lib/services/template-service.js';
import userStore from '#lib/stores/user-store.svelte.js';
import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
import { tryCatch } from '#lib/utils/try-catch.js';
import { workspaceFileBasename } from '#lib/utils/workspace-files.js';

export type ConvertedDockerRun = {
	dockerCompose: string;
	envVars: string;
	serviceName: string;
};

type ComposeFieldAccessors = {
	getName: () => string | undefined;
	setName: (value: string) => void;
	setComposeContent: (value: string) => void;
	setEnvContent: (value: string) => void;
};

type ComposeFormInputs = {
	name: { value: string };
	composeContent: { value: string };
	envContent: { value: string };
};

type ComposeFieldKey = keyof ComposeFormInputs;
type ComposeFieldSetter = (key: ComposeFieldKey, value: string) => void;

export const templateBtnClass = arcaneButtonVariants({
	tone: actionConfigs.template?.tone ?? 'outline-primary',
	size: 'default',
	hoverEffect: 'none'
});

export const composeTreeSplitProps = {
	variant: 'gap',
	handleSize: 12,
	firstClass: 'flex min-h-0 flex-col data-stacked:max-h-[30%] data-stacked:flex-initial',
	secondClass: 'flex min-h-0 flex-col',
	minSize: 200,
	maxSize: 480,
	minSecondSize: 360,
	defaultRatio: 0.22,
	stackBelow: 'auto',
	fitFirst: true
} as const;

// Tab keys are fixed names (compose, env, ...) or `file:<relativePath>`.
export function composeWorkspaceTabs(
	keys: string[],
	fixedNames: Record<string, string>,
	fixedIconClass: Record<string, string>
) {
	return keys.map((key) => ({
		key,
		label: fixedNames[key] ?? workspaceFileBasename(key.slice(5)),
		title: fixedNames[key] ?? key.slice(5),
		iconClass: fixedIconClass[key] ?? 'text-muted-foreground',
		pending: false
	}));
}

export type ProjectEditorLayoutMode = Exclude<NonNullable<UserPreferences['defaultProjectEditorLayout']>, 'auto'>;

export function composeMayRenameManagedVolumes(content: string): boolean {
	if (!content.trim()) return false;
	try {
		const doc = parseDocument(content);
		if (doc.errors.length > 0) return false;
		const parsed: unknown = doc.toJS();
		if (!parsed || typeof parsed !== 'object') return false;
		const volumes = (parsed as Record<string, unknown>)['volumes'];
		if (!volumes || typeof volumes !== 'object' || Array.isArray(volumes)) return false;

		return Object.values(volumes).some((value) => {
			if (!value || typeof value !== 'object' || Array.isArray(value)) return true;
			const volume = value as Record<string, unknown>;
			const external = volume['external'];
			if (external === true || (typeof external === 'object' && external !== null)) return false;
			if (typeof external === 'string' && external.trim().toLowerCase() === 'true') return false;
			const name = volume['name'];
			return (
				typeof name !== 'string' || !name.trim() || /(?:^|[^$])(?:\$\$)*\$(?:[A-Za-z_][A-Za-z0-9_]*|\{)/.test(name)
			);
		});
	} catch {
		return false;
	}
}

export function projectEditorLayoutPreference(): NonNullable<UserPreferences['defaultProjectEditorLayout']> {
	const value = userStore.current?.preferences?.defaultProjectEditorLayout;
	return value === 'classic' || value === 'tree' ? value : 'auto';
}

export function resolveProjectEditorLayout(autoLayout: ProjectEditorLayoutMode): ProjectEditorLayoutMode {
	const preference = projectEditorLayoutPreference();
	return preference === 'auto' ? autoLayout : preference;
}

export function templateNameSlug(name: string): string {
	return name.toLowerCase().replace(/[^a-z0-9-_]/g, '-');
}

// Returns the normalized top-level `name:` from compose YAML content, or null
// when the key is absent or unusable. Interpolated names (containing `${`)
// and unparseable content are treated as absent, mirroring the backend's
// ComposeContentProjectName so the name lock engages identically on both sides.
export function extractComposeYamlName(content: string): string | null {
	if (!content?.trim()) return null;
	const topLevelLines = content
		.split('\n')
		.filter((line) => line.trim() && !line.trimStart().startsWith('#'))
		.filter((line, index) => index === 0 || !line.startsWith(' '));
	const hasOnlyOtherKeys = topLevelLines.every(
		(line) => line.charAt(0) >= 'a' && line.charAt(0) <= 'z' && !line.startsWith('name')
	);
	if (hasOnlyOtherKeys) return null;
	try {
		const doc = parseDocument(content);
		if (doc.errors.length > 0) return null;
		const raw = doc.get('name', false);
		if (typeof raw !== 'string' || raw.includes('${')) return null;
		const normalized = raw
			.trim()
			.toLowerCase()
			.replace(/[^a-z0-9_-]/g, '')
			.replace(/^[_-]+/, '');
		return normalized || null;
	} catch {
		return null;
	}
}

// File contents keep their whitespace, but a compose file of only whitespace counts as missing.
export const composeFilesSchema = z.object({
	composeContent: z.string().regex(/\S/, { error: () => m.compose_content_is_required() }),
	envContent: z.string()
});

export function createComposeEditorSchema(nameRequiredMessage: string) {
	return composeFilesSchema.extend({ name: z.string().trim().min(1, nameRequiredMessage) });
}

// The backend names the project directory after the project, replaces every character outside
// A-Z, a-z, 0-9, "-" and "_" with "_", and refuses a name that leaves only underscores.
// A project found on disk can already have such a name, so its editor passes `currentName`.
export function createProjectNameSchema(currentName?: () => string) {
	return z
		.string()
		.trim()
		.min(1, { error: () => m.compose_project_name_required() })
		.refine((name) => /[A-Za-z0-9-]/.test(name) || name === currentName?.().trim(), {
			error: () => m.project_name_invalid()
		});
}

function createComposeFieldAccessors(
	getInputs: () => ComposeFormInputs,
	setInputValue: ComposeFieldSetter
): ComposeFieldAccessors {
	return {
		getName: () => getInputs().name.value,
		setName: (value: string) => setInputValue('name', value),
		setComposeContent: (value: string) => setInputValue('composeContent', value),
		setEnvContent: (value: string) => setInputValue('envContent', value)
	};
}

function applyTemplateToComposeFields(template: Template, fields: ComposeFieldAccessors) {
	fields.setComposeContent(template.content ?? '');
	fields.setEnvContent(template.envContent ?? '');

	if (!fields.getName()?.trim()) {
		fields.setName(templateNameSlug(template.name));
	}
	toast.success(m.compose_template_loaded({ name: template.name }));
}

function applyConvertedDockerRunToComposeFields(data: ConvertedDockerRun, fields: ComposeFieldAccessors) {
	fields.setComposeContent(data.dockerCompose);
	fields.setEnvContent(data.envVars);
	if (!fields.getName()?.trim()) {
		fields.setName(templateNameSlug(data.serviceName));
	}
}

function createComposeFieldHandlers(fields: ComposeFieldAccessors, closeTemplateDialog: () => void) {
	return {
		handleTemplateSelect(template: Template) {
			closeTemplateDialog();
			applyTemplateToComposeFields(template, fields);
		},
		handleDockerRunConverted(data: ConvertedDockerRun) {
			applyConvertedDockerRunToComposeFields(data, fields);
		}
	};
}

type ValidatedComposeTemplate = z.infer<ReturnType<typeof createComposeEditorSchema>>;

type SubmitComposeResourceOptions<TResult> = {
	validate: () => ValidatedComposeTemplate | undefined | false | null;
	setLoading: (value: boolean) => void;
	submit: (payload: ValidatedComposeTemplate) => Promise<TResult>;
	failureMessage: (name: string) => string;
	onSuccess: (result: TResult, payload: ValidatedComposeTemplate) => void | Promise<void>;
};

type CreateComposeTemplateOptions = {
	validate: () => ValidatedComposeTemplate | undefined | false | null;
	setLoading: (value: boolean) => void;
	beforeValidate?: () => boolean;
};

type CreateComposeTemplateWithValidationOptions = Omit<CreateComposeTemplateOptions, 'beforeValidate'> & {
	hasEditorErrors?: () => boolean;
};

type CreateComposeTemplateDialogFlowOptions = CreateComposeTemplateWithValidationOptions & {
	getInputs: () => ComposeFormInputs;
	setInputValue: ComposeFieldSetter;
	closeTemplateDialog: () => void;
};

async function createComposeTemplate({ validate, setLoading, beforeValidate }: CreateComposeTemplateOptions) {
	if (beforeValidate && !beforeValidate()) return;

	const validated = validate();
	if (!validated) return;

	const { name, composeContent, envContent } = validated;

	setLoading(true);
	await handleApiResultWithCallbacks({
		result: await tryCatch(
			templateService.createTemplate({
				name,
				content: composeContent,
				envContent
			})
		),
		message: m.common_create_failed({ resource: `${m.resource_template()} "${name}"` }),
		setLoadingState: setLoading,
		onSuccess: async () => {
			toast.success(m.common_create_success({ resource: `${m.resource_template()} "${name}"` }));
		}
	});
}

export async function submitComposeResourceForm<TResult>({
	validate,
	setLoading,
	submit,
	failureMessage,
	onSuccess
}: SubmitComposeResourceOptions<TResult>) {
	const validated = validate();
	if (!validated) return;

	setLoading(true);
	await handleApiResultWithCallbacks({
		result: await tryCatch((async () => await submit(validated))()),
		message: failureMessage(validated.name),
		setLoadingState: setLoading,
		onSuccess: async (result) => {
			await onSuccess(result, validated);
		}
	});
}

async function createComposeTemplateWithValidation({
	validate,
	setLoading,
	hasEditorErrors
}: CreateComposeTemplateWithValidationOptions) {
	if (!hasEditorErrors) {
		await createComposeTemplate({ validate, setLoading });
		return;
	}
	await createComposeTemplate({
		validate,
		setLoading,
		beforeValidate: () => {
			if (!hasEditorErrors()) return true;
			toast.error(m.templates_validation_error());
			return false;
		}
	});
}

export function createComposeTemplateDialogFlow({
	getInputs,
	setInputValue,
	closeTemplateDialog,
	validate,
	setLoading,
	hasEditorErrors
}: CreateComposeTemplateDialogFlowOptions) {
	return {
		composeHandlers: createComposeFieldHandlers(
			createComposeFieldAccessors(getInputs, setInputValue),
			closeTemplateDialog
		),
		handleCreateTemplate: () => createComposeTemplateWithValidation({ validate, setLoading, hasEditorErrors })
	};
}
