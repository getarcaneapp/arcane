import { parse } from 'yaml';

import { containerService } from '#lib/services/container-service.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { userHasPermission } from '#lib/utils/auth.js';
import { loadTemplateAuthoringData, loadTemplateContent } from '#lib/utils/template-load.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import type { PageLoad } from './$types';

async function generateFromContainers(ids: string[], environmentId: string) {
	const { data, error } = await tryCatch(containerService.generateCompose(ids, environmentId));
	if (error) throwPageLoadError(error, 'Failed to generate compose file from containers');

	const parsed = await tryCatch(Promise.resolve(data.composeContent).then(parse));
	return { composeContent: data.composeContent, name: Object.keys(parsed.data?.services ?? {})[0] ?? '' };
}

export const load: PageLoad = async ({ url, parent }) => {
	const { queryClient, user } = await parent();

	const templateId = url.searchParams.get('templateId');
	const sourceEnvironmentId = url.searchParams.get('fromEnv') ?? '';
	let sourceContainerIds: string[] = [];
	if (sourceEnvironmentId) {
		sourceContainerIds = url.searchParams.get('fromContainers')?.split(',').filter(Boolean) ?? [];
	}

	const [
		{ defaultTemplates, templates: allTemplates, globalVariables, permissions, loadErrors },
		generated,
		selectedTemplate
	] = await Promise.all([
		loadTemplateAuthoringData(parent),
		sourceContainerIds.length ? generateFromContainers(sourceContainerIds, sourceEnvironmentId) : null,
		templateId ? loadTemplateContent(queryClient, templateId, userHasPermission(user, 'templates:read')) : null
	]);

	return {
		composeTemplates: allTemplates,
		envTemplate: generated ? '' : selectedTemplate?.content?.envContent || '',
		defaultTemplate:
			generated?.composeContent || selectedTemplate?.content?.content || defaultTemplates.composeTemplate,
		selectedTemplate: selectedTemplate?.content?.template || null,
		selectedTemplateError: selectedTemplate?.error ?? null,
		selectedTemplateForbidden: selectedTemplate?.forbidden ?? false,
		templatePermissions: permissions,
		templateLoadErrors: loadErrors,
		sourceContainerIds,
		sourceEnvironmentId,
		sourceContainerName: generated?.name ?? '',
		globalVariables
	};
};
