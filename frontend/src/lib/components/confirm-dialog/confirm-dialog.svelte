<script lang="ts">
	import * as Dialog from '@getarcaneapp/ui/dialog';

	import { AlertIcon } from '#lib/icons/index.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import { confirmDialogState } from './store.svelte.js';
	const dialog = $derived(confirmDialogState.current);
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Checkbox } from '@getarcaneapp/ui/checkbox';
	import { Label } from '@getarcaneapp/ui/label';
	import { toast } from 'svelte-sonner';

	import { m } from '#lib/paraglide/messages.js';
	import type { ConfirmDialogState } from '#lib/types/ui/confirmdialog.js';

	let settledDialog: ConfirmDialogState['current'] = null;

	function settle(target: ConfirmDialogState['current']): boolean {
		if (!target || settledDialog === target) return false;
		settledDialog = target;
		return true;
	}

	async function handleConfirm() {
		if (!dialog || !settle(dialog)) return;
		const action = dialog.confirm.action;
		const states = $state.snapshot(dialog.checkboxStates);
		dialog.open = false;
		// Keep synchronous action failures inside the promise boundary.
		const result = await tryCatch(Promise.resolve().then(() => action(states)));
		if (result.error !== null) {
			console.error('Confirm action failed:', result.error);
			toast.error(m.unexpected_error());
		}
	}

	function handleCancel() {
		if (!dialog || !settle(dialog)) return;
		const onCancel = dialog.onCancel;
		dialog.open = false;
		onCancel?.();
	}
</script>

{#if dialog}
	<Dialog.Root
		bind:open={dialog.open}
		onOpenChange={(open) => {
			if (!open) handleCancel();
		}}
	>
		<Dialog.Content
			class="z-(--arcane-z-critical-surface) w-full max-w-md sm:max-w-lg"
			overlayClass="z-(--arcane-z-critical-surface)"
		>
			<Dialog.Header>
				<div class="space-y-3">
					<Dialog.Title>
						<span class="flex items-start gap-3 pr-6 leading-tight">
							<AlertIcon class="mt-0.5 size-5 shrink-0 text-destructive" />
							<span class="min-w-0 text-left break-words">
								{dialog.title}
							</span>
						</span>
					</Dialog.Title>
				</div>
			</Dialog.Header>

			<div class="mt-4 min-w-0 text-sm leading-relaxed break-words whitespace-pre-wrap text-muted-foreground">
				{dialog.message}
			</div>

			{#if dialog.checkboxes && dialog.checkboxes.length > 0}
				<div class="mt-6 flex flex-col gap-4 border-t border-border pt-4">
					{#each dialog.checkboxes as checkbox (checkbox.id)}
						<div class="flex items-start space-x-3">
							{#if dialog.checkboxStates[checkbox.id] !== undefined}
								<Checkbox
									id={checkbox.id}
									bind:checked={dialog.checkboxStates[checkbox.id]}
									disabled={checkbox.disabled}
									aria-labelledby={`${checkbox.id}-label`}
									class="mt-0.5"
								/>
							{:else}
								<Checkbox
									id={checkbox.id}
									checked={false}
									disabled={checkbox.disabled}
									onchange={() => (dialog.checkboxStates[checkbox.id] = true)}
									aria-labelledby={`${checkbox.id}-label`}
									class="mt-0.5"
								/>
							{/if}

							<div class="min-w-0" class:opacity-50={checkbox.disabled}>
								<Label
									id={`${checkbox.id}-label`}
									for={checkbox.id}
									class="min-w-0 break-words peer-disabled:cursor-not-allowed"
								>
									<span class="leading-relaxed">
										{checkbox.label}
									</span>
								</Label>

								{#if checkbox.id === 'files' && dialog.checkboxStates[checkbox.id]}
									<div class="mt-1 text-xs leading-snug text-destructive">
										{m.confirm_remove_project_files_warning()}
									</div>
								{/if}
							</div>
						</div>
					{/each}
				</div>
			{/if}

			<Dialog.Footer class="mt-6">
				<div class="flex w-full flex-wrap justify-end gap-3">
					<ArcaneButton class="min-w-20" action="cancel" onclick={handleCancel} />
					<ArcaneButton
						class="min-w-20"
						action={dialog.confirm.button ?? (dialog.confirm.destructive ? 'remove' : 'confirm')}
						tone={dialog.confirm.destructive ? 'outline-destructive' : undefined}
						customLabel={dialog.confirm.label}
						onclick={handleConfirm}
					/>
				</div>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>
{/if}
