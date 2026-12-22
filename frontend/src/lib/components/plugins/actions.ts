import { toast } from 'svelte-sonner';

import type { PluginResource } from '#lib/hooks/use-plugins.svelte.js';
import { m } from '#lib/paraglide/messages.js';
import { pluginService } from '#lib/services/plugin-service.js';
import { activityToastOptions } from '#lib/utils/activity-toast.js';
import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
import { tryCatch } from '#lib/utils/try-catch.js';

interface ResourceAction {
	title: string;
	action: string;
	envId: string;
	pluginId: string;
	resource: PluginResource;
	id: string;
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
