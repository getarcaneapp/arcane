import type { BulkAction } from '#lib/components/arcane-table/index.js';
import { TrashIcon } from '#lib/icons/index.js';
import { m } from '#lib/paraglide/messages.js';

export function removeSelectedAction(
	options: Pick<BulkAction, 'onclick' | 'loading' | 'disabled'> & { count: number }
): BulkAction {
	return {
		id: 'remove',
		label: m.common_remove_selected_count({ count: options.count }),
		action: 'remove',
		onclick: options.onclick,
		loading: options.loading,
		disabled: options.disabled,
		icon: TrashIcon
	};
}
