import { toast } from 'svelte-sonner';

import { m } from '#lib/paraglide/messages.js';
import { providerService } from '#lib/services/provider-service.js';
import type { EnvironmentSyncStatus } from '#lib/types/env.js';
import type { Provider } from '#lib/types/provider.js';
import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
import { tryCatch } from '#lib/utils/try-catch.js';

export function reportSyncResults(results?: EnvironmentSyncStatus[]) {
	const failed = results?.filter((result) => result.status === 'error') ?? [];
	if (failed.length > 0) {
		toast.warning(
			m.sync_failed_environments({
				envs: failed.map((result) => result.environmentName || result.environmentId).join(', ')
			})
		);
	}
}

export async function refreshProvider(provider: Provider, refreshingIds: Record<string, boolean>) {
	if (refreshingIds[provider.id]) return;
	refreshingIds[provider.id] = true;
	const result = await tryCatch(providerService.refresh(provider.id));
	refreshingIds[provider.id] = false;
	await handleApiResultWithCallbacks({
		result,
		message: m.common_refresh_failed({ resource: provider.name }),
		onSuccess: (response) => {
			toast.success(m.common_refresh_success({ resource: provider.name }));
			reportSyncResults(response.syncResults);
		}
	});
}
