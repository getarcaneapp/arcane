<script lang="ts">
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import type { Action, ArcaneButtonTone } from '#lib/components/arcane-button/variants.js';

	interface Props {
		open?: boolean;
		onCancel?: () => void;
		loading?: boolean;
		cancelDisabled?: boolean;
		showSubmit?: boolean;
		/** The sheet edits an existing item, so the submit button saves instead of creating. */
		editing?: boolean;
		submitAction?: Action;
		submitTone?: ArcaneButtonTone;
		submitLabel?: string;
		submitDisabled?: boolean;
		submitLoading?: boolean;
		submitForm?: string;
		onSubmit?: (e: MouseEvent & { currentTarget: EventTarget & HTMLButtonElement }) => void;
	}

	let {
		open = $bindable(),
		onCancel,
		loading = false,
		cancelDisabled = false,
		showSubmit = true,
		editing = false,
		submitAction,
		submitTone,
		submitLabel,
		submitDisabled = false,
		submitLoading = false,
		submitForm,
		onSubmit
	}: Props = $props();

	const action = $derived(submitAction ?? (editing ? 'save' : 'create'));

	function handleCancel() {
		if (onCancel) {
			onCancel();
		} else {
			open = false;
		}
	}
</script>

<div class="flex w-full flex-row flex-wrap gap-2">
	<ArcaneButton
		action="cancel"
		tone="outline"
		type="button"
		class="flex-1"
		onclick={handleCancel}
		disabled={cancelDisabled || loading}
	/>
	{#if showSubmit}
		<ArcaneButton
			{action}
			tone={submitTone}
			type="submit"
			form={submitForm}
			class="flex-1"
			disabled={submitDisabled || loading}
			loading={submitLoading || loading}
			onclick={onSubmit}
			customLabel={submitLabel}
		/>
	{/if}
</div>
