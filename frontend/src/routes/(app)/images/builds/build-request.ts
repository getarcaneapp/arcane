import { z } from 'zod/v4';

import { m } from '#lib/paraglide/messages.js';
import type { ContainerRegistry } from '#lib/types/containerregistry.js';
import type { ImageBuildRequest } from '#lib/types/image.js';
import { parseList } from '#lib/utils/form-parsers.js';

const buildFields = z.object({
	contextMode: z.enum(['workspace', 'remote']),
	remoteContext: z.string().trim(),
	dockerfile: z.string().trim(),
	tags: z.string(),
	registryId: z.string(),
	repositoryName: z.string().trim(),
	pushTag: z.string().trim(),
	target: z.string().trim(),
	buildArgs: z.string(),
	labels: z.string(),
	cacheFrom: z.string(),
	cacheTo: z.string(),
	network: z.string().trim(),
	isolation: z.string().trim(),
	shmSize: z
		.string()
		.trim()
		.regex(/^\d*$/, { error: () => m.non_negative_integer() }),
	ulimits: z.string(),
	entitlements: z.string(),
	privileged: z.boolean(),
	extraHosts: z.string(),
	platforms: z.string(),
	noCache: z.boolean(),
	pull: z.boolean(),
	provider: z.enum(['local', 'depot']),
	push: z.boolean(),
	load: z.boolean()
});

export type BuildFormValues = z.infer<typeof buildFields>;
type BuildProvider = BuildFormValues['provider'];

export const emptyBuildForm: BuildFormValues = {
	contextMode: 'workspace',
	remoteContext: '',
	dockerfile: '',
	tags: '',
	registryId: '',
	repositoryName: '',
	pushTag: '',
	target: '',
	buildArgs: '',
	labels: '',
	cacheFrom: '',
	cacheTo: '',
	network: '',
	isolation: '',
	shmSize: '',
	ulimits: '',
	entitlements: '',
	privileged: false,
	extraHosts: '',
	platforms: '',
	noCache: false,
	pull: false,
	provider: 'local',
	push: false,
	load: true
};

/** `current` is read on every validation, because the available provider and registries change while the form is open. */
export function createBuildFormSchema(current: () => { provider: BuildProvider; registries: ContainerRegistry[] }) {
	return buildFields.superRefine((data, ctx) => {
		const { provider, registries } = current();
		const addIssue = (field: keyof BuildFormValues, message: string) =>
			ctx.addIssue({ code: 'custom', path: [field], message });

		if (data.contextMode === 'remote' && !data.remoteContext) {
			addIssue('remoteContext', m.build_remote_context_required());
		}

		if (provider === 'depot' || data.push) {
			const registry = registries.find((item) => item.id === data.registryId);
			if (!registry) addIssue('registryId', m.select_a_registry());
			if (!data.repositoryName) {
				addIssue('repositoryName', m.select_a_repository_name());
			} else if (registry && !registry.repositoryNames?.includes(data.repositoryName)) {
				addIssue('repositoryName', m.repository_name_not_configured());
			}
			if (!data.pushTag) addIssue('pushTag', m.tag_required());
		} else if (parseList(data.tags).length === 0) {
			addIssue('tags', m.image_tags_required());
		}

		const unsupported = unsupportedProviderFields(provider, data);
		const fields = unsupported.join(', ');
		for (const field of unsupported) {
			addIssue(
				field,
				provider === 'local'
					? m.build_provider_unsupported_local({ fields })
					: m.build_provider_unsupported_depot({ fields })
			);
		}
	});
}

function parseKeyValueLines(raw: string): Record<string, string> {
	const result: Record<string, string> = {};
	for (const line of raw.split('\n')) {
		const trimmed = line.trim();
		if (!trimmed) continue;
		const idx = trimmed.indexOf('=');
		if (idx === -1) continue;
		const key = trimmed.slice(0, idx).trim();
		if (!key) continue;
		result[key] = trimmed.slice(idx + 1).trim();
	}
	return result;
}

function unsupportedProviderFields(provider: BuildProvider, data: BuildFormValues) {
	const present: Partial<Record<keyof BuildFormValues, boolean>> =
		provider === 'local'
			? {
					cacheTo: parseList(data.cacheTo).length > 0,
					entitlements: parseList(data.entitlements).length > 0,
					privileged: data.privileged,
					platforms: parseList(data.platforms).length > 1
				}
			: {
					network: Boolean(data.network),
					isolation: Boolean(data.isolation),
					shmSize: Number(data.shmSize) > 0,
					ulimits: Object.keys(parseKeyValueLines(data.ulimits)).length > 0,
					extraHosts: parseList(data.extraHosts).length > 0
				};
	return (Object.keys(present) as (keyof BuildFormValues)[]).filter((field) => present[field]).sort();
}

export function createBuildRequest(
	data: BuildFormValues,
	options: { contextDir: string; provider: BuildProvider; imageReference: string }
): ImageBuildRequest {
	const push = options.provider === 'depot' || data.push;
	return {
		contextDir: options.contextDir,
		dockerfile: data.dockerfile || undefined,
		tags: push ? [options.imageReference] : parseList(data.tags),
		target: data.target || undefined,
		buildArgs: parseKeyValueLines(data.buildArgs),
		labels: parseKeyValueLines(data.labels),
		cacheFrom: parseList(data.cacheFrom),
		cacheTo: parseList(data.cacheTo),
		noCache: data.noCache,
		pull: data.pull,
		network: data.network || undefined,
		isolation: data.isolation || undefined,
		shmSize: Number(data.shmSize) || undefined,
		ulimits: parseKeyValueLines(data.ulimits),
		entitlements: parseList(data.entitlements),
		privileged: data.privileged,
		extraHosts: parseList(data.extraHosts),
		platforms: parseList(data.platforms),
		provider: options.provider,
		push,
		load: options.provider === 'depot' ? false : data.load
	};
}
