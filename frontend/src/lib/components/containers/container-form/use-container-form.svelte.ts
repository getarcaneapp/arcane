import { useUnsavedChangesGuard } from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
import { createForm } from '#lib/utils/settings.svelte.js';

import {
	containerFormSchema,
	hasContainerFormChanges,
	type ContainerFormRows,
	type ContainerFormValues
} from './container-form-state.js';

export function useContainerForm(initialValues: ContainerFormValues, initialRows: ContainerFormRows) {
	const form = createForm<typeof containerFormSchema>(containerFormSchema, initialValues);
	const initialRowsSnapshot = JSON.stringify(initialRows);
	let rows = $state(initialRows);
	const hasChanges = $derived(hasContainerFormChanges(form.inputs, initialValues, rows, initialRowsSnapshot));
	const leaveGuard = useUnsavedChangesGuard(() => hasChanges);

	return {
		form,
		leaveGuard,
		get rows() {
			return rows;
		},
		set rows(value) {
			rows = value;
		}
	};
}
