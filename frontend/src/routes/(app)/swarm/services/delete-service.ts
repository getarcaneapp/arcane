import { toast } from 'svelte-sonner';

import { m } from '#lib/paraglide/messages.js';
import { swarmService } from '#lib/services/swarm-service.js';
import { confirmAndRun } from '#lib/utils/bulk-actions.js';

export function confirmDeleteService(
	service: { id: string; environmentId: string; name: string },
	setLoading: (loading: boolean) => void,
	onDeleted: () => void | Promise<void>
): void {
	const resource = `${m.swarm_service()} "${service.name}"`;
	confirmAndRun({
		title: m.common_delete_title({ resource: m.swarm_service() }),
		message: m.common_delete_confirm({ resource: m.swarm_service() }),
		confirmLabel: m.common_delete(),
		destructive: true,
		setLoading,
		run: () => swarmService.removeService(service.id, service.environmentId),
		failureMessage: m.common_delete_failed({ resource }),
		onSuccess: async () => {
			toast.success(m.common_delete_success({ resource }));
			await onDeleted();
		}
	});
}
