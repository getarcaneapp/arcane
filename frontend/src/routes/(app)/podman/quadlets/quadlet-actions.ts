import type { PodmanQuadletActionAction } from '@getarcaneapp/types';
import { toast } from 'svelte-sonner';

import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
import { m } from '#lib/paraglide/messages.js';
import { podmanService } from '#lib/services/podman-service.js';
import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
import { tryCatch } from '#lib/utils/try-catch.js';

export function quadletStatusLabel(status: string) {
	switch (status.toLowerCase().split('/')[0]) {
		case 'active':
			return status.endsWith('/running') ? m.common_running() : m.common_active();
		case 'inactive':
			return m.common_stopped();
		case 'failed':
			return m.common_failed();
		case 'activating':
			return m.jobs_status_starting();
		default:
			return status || m.common_unknown();
	}
}

export const quadletActionLabels: Record<PodmanQuadletActionAction, () => string> = {
	start: m.common_start,
	stop: m.common_stop,
	restart: m.common_restart
};

export const quadletActions: PodmanQuadletActionAction[] = ['start', 'stop', 'restart'];

export const quadletActionPermissions: Record<PodmanQuadletActionAction, string> = {
	start: 'podman-quadlets:start',
	stop: 'podman-quadlets:stop',
	restart: 'podman-quadlets:restart'
};

export async function runQuadletAction(
	name: string,
	action: PodmanQuadletActionAction,
	environmentId: string,
	onDone: () => void | Promise<void>,
	setLoading: (loading: boolean) => void = () => {}
) {
	setLoading(true);
	await handleApiResultWithCallbacks({
		result: await tryCatch(podmanService.quadletAction(name, action, environmentId)),
		message: m.common_action_failed_with_type({ action: quadletActionLabels[action](), type: name }),
		setLoadingState: setLoading,
		onSuccess: async (unit) => {
			toast.success(m.podman_action_success({ action: quadletActionLabels[action](), name }), {
				description: `${unit.name}: ${unit.activeState} (${unit.subState})`
			});
			await onDone();
		}
	});
}

export function confirmRemoveQuadlet(name: string, environmentId: string, onDone: () => void | Promise<void>) {
	openConfirmDialog({
		title: m.common_remove_title({ resource: m.podman_quadlet() }),
		message: m.common_remove_confirm({ resource: name }),
		confirm: {
			label: m.common_remove(),
			destructive: true,
			action: async () => {
				await handleApiResultWithCallbacks({
					result: await tryCatch(podmanService.removeQuadlet(name, environmentId)),
					message: m.common_remove_failed({ resource: name }),
					onSuccess: async () => {
						toast.success(m.common_remove_success({ resource: name }));
						await onDone();
					}
				});
			}
		}
	});
}
