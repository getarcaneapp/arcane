import { useUnsavedChangesGuard } from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
import { createForm } from '#lib/utils/settings.svelte.js';

import {
	containerFormSchema,
	containerRowErrors,
	hasContainerFormChanges,
	type ContainerFormRows,
	type ContainerFormValues,
	type ContainerRowErrors
} from './container-form-state.js';

export function useContainerForm(initialValues: ContainerFormValues, initialRows: ContainerFormRows) {
	const form = createForm(containerFormSchema, initialValues);
	const initialRowsSnapshot = JSON.stringify(initialRows);
	const loadedRows = JSON.parse(initialRowsSnapshot) as ContainerFormRows;
	let rows = $state(initialRows);
	let rowErrors = $state.raw<ContainerRowErrors>({});
	const hasChanges = $derived(hasContainerFormChanges(form.inputs, initialValues, rows, initialRowsSnapshot));
	const leaveGuard = useUnsavedChangesGuard(() => hasChanges);

	function validate() {
		const values = form.validate();
		rowErrors = containerRowErrors(rows, loadedRows);
		return Object.keys(rowErrors).length === 0 ? values : null;
	}

	return {
		form,
		leaveGuard,
		validate,
		get rowErrors() {
			return rowErrors;
		},
		get rows() {
			return rows;
		},
		set rows(value) {
			rows = value;
		}
	};
}
