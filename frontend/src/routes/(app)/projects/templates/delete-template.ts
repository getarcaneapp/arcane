import { toast } from 'svelte-sonner';

import { m } from '#lib/paraglide/messages.js';
import { templateService } from '#lib/services/template-service.js';
import type { Template } from '#lib/types/template.js';
import { confirmAndRun } from '#lib/utils/bulk-actions.js';

export function confirmDeleteTemplate(
	template: Pick<Template, 'id' | 'name'>,
	setLoading: (loading: boolean) => void,
	onDeleted: () => void | Promise<void>
): void {
	const resource = `${m.resource_template()} "${template.name}"`;
	confirmAndRun({
		title: m.common_delete_title({ resource: m.resource_template() }),
		message: m.common_delete_confirm({ resource }),
		confirmLabel: m.templates_delete_template(),
		destructive: true,
		setLoading,
		run: () => templateService.deleteTemplate(template.id),
		failureMessage: m.common_delete_failed({ resource }),
		onSuccess: async () => {
			toast.success(m.common_delete_success({ resource }));
			await onDeleted();
		}
	});
}
