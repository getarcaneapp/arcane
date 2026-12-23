import { toast } from 'svelte-sonner';

import type { PluginResource } from '#lib/hooks/use-plugins.svelte.js';
import { m } from '#lib/paraglide/messages.js';
import { pluginService } from '#lib/services/plugin-service.js';
import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';
import { activityToastOptions } from '#lib/utils/activity-toast.js';
import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
import { hasPermission } from '#lib/utils/auth.js';
import { readEachEnvironment, throwIfAllFailed, type EnvironmentFailure } from '#lib/utils/environments.js';
import { tryCatch } from '#lib/utils/try-catch.js';

interface ResourceAction {
	title: string;
	action: string;
	envId: string;
	pluginId: string;
	resource: PluginResource;
	id: string;
}

function pluginReplyError(data: Record<string, unknown>, method: string): string | undefined {
	if (method !== '$api') return typeof data['error'] === 'string' ? data['error'] : undefined;
	if (Number(data['status']) < 400) return undefined;
	const body = data['body'] as { detail?: string; message?: string } | null | undefined;
	return body?.detail || body?.message || String(data['status']);
}

export async function callPlugin(
	environments: EnvironmentRef[],
	pluginId: string,
	method: string,
	params: Record<string, unknown>
) {
	const permitted = environments.filter(({ id }) => hasPermission('plugins:execute', id));
	const failedEnvironments: EnvironmentFailure[] = environments
		.filter((environment) => !permitted.includes(environment))
		.map((environment) => ({ environment, message: m.plugin_run_not_permitted() }));
	const result = await readEachEnvironment<Record<string, unknown>>(
		permitted,
		(scope, config) => pluginService.call(scope, pluginId, method, params, config),
		{}
	);
	failedEnvironments.push(...result.failedEnvironments);
	const byEnvironment: { environment: EnvironmentRef; data: unknown }[] = [];
	for (const { environment, data } of result.byEnvironment) {
		const message = pluginReplyError(data, method);
		if (message) failedEnvironments.push({ environment, message });
		else byEnvironment.push({ environment, data: method === '$api' ? data['body'] : data });
	}
	throwIfAllFailed(failedEnvironments, environments.length);
	return { byEnvironment, failedEnvironments };
}

export function showPluginReply(response: Record<string, unknown>, errorTitle: string, envId: string): boolean {
	if (typeof response['error'] === 'string') {
		toast.error(errorTitle, { description: response['error'] });
		return true;
	}
	if (typeof response['activityId'] === 'string') {
		toast.info(m.activity_started(), activityToastOptions(response['activityId'], false, envId));
		return true;
	}
	return false;
}

export async function runPluginAction(
	{ title, action, envId, pluginId, resource, id }: ResourceAction,
	refresh?: () => Promise<void>
) {
	const result = await tryCatch(pluginService.call(envId, pluginId, action, { [`${resource}Id`]: id }));
	await handleApiResultWithCallbacks({
		result,
		message: m.common_action_failed(),
		onSuccess: async (response) => {
			if (showPluginReply(response, title, envId)) return;
			toast.success(title);
			await refresh?.();
		}
	});
}
