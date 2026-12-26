<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';

	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { mergedSettingsQuery } from '#lib/query/settings.js';
	import type { GitOpsSync, GitOpsSyncMode } from '#lib/types/gitops.js';
	import type { GitOpsSyncCreate, GitOpsSyncUpdate } from '#lib/types/ui/gitops.js';

	import GitOpsSyncForm from './gitops-sync-form.svelte';

	type GitOpsSyncDialogProps = {
		open: boolean;
		syncToEdit: GitOpsSync | null;
		environmentId: string;
		targetType?: string;
		mode?: GitOpsSyncMode;
		projectId?: string;
		onSubmit: (detail: { sync: GitOpsSyncCreate | GitOpsSyncUpdate; isEditMode: boolean }) => void;
		isLoading: boolean;
	};

	let {
		open = $bindable(false),
		syncToEdit,
		environmentId = $bindable(),
		targetType,
		mode,
		projectId,
		onSubmit,
		isLoading
	}: GitOpsSyncDialogProps = $props();

	const isEditMode = $derived(!!syncToEdit);
	let selectedMode = $state<GitOpsSyncMode>(untrack(() => syncToEdit?.mode ?? mode ?? 'deploy'));
	const isBackupMode = $derived(selectedMode === 'backup');
	const submitLabel = $derived.by(() => {
		if (isEditMode) return isBackupMode ? m.common_save() : m.common_save_changes();
		return isBackupMode ? m.save_and_back_up() : m.common_add_button({ resource: m.resource_sync_cap() });
	});

	const settingsQuery = createQuery(() => {
		const requestEnvironmentId = environmentId;
		return {
			...mergedSettingsQuery(requestEnvironmentId),
			enabled: open
		};
	});
</script>

<ResponsiveDialog
	bind:open
	title={isEditMode ? m.git_sync_edit_title() : m.git_sync_add_title()}
	description={isEditMode ? m.common_edit_description() : m.git_sync_add_description()}
	contentClass="sm:max-w-3xl"
>
	{#if settingsQuery.data}
		{#key environmentId}
			<GitOpsSyncForm
				{open}
				{syncToEdit}
				bind:environmentId
				bind:mode={selectedMode}
				{targetType}
				{projectId}
				settings={settingsQuery.data}
				{onSubmit}
			/>
		{/key}
	{:else}
		<div class="flex items-center justify-center py-8">
			<Spinner class="size-6" />
		</div>
	{/if}

	{#snippet footer()}
		<SheetFooterActions bind:open editing={isEditMode} submitForm="sync-form" {submitLabel} loading={isLoading} />
	{/snippet}
</ResponsiveDialog>
