<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { z } from 'zod/v4';

	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import FormInput from '#lib/components/form/form-input.svelte';
	import SwitchWithLabel from '#lib/components/form/labeled-switch.svelte';
	import SearchableSelect from '#lib/components/form/searchable-select.svelte';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import TextInputWithLabel from '#lib/components/form/text-input-with-label.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import { Label } from '#lib/components/ui/label/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { containerService } from '#lib/services/container-service.js';
	import { gitRepositoryService } from '#lib/services/git-repository-service.js';
	import { gitOpsSyncService } from '#lib/services/gitops-sync-service.js';
	import { projectService } from '#lib/services/project-service.js';
	import { providerService } from '#lib/services/provider-service.js';
	import type { WebhookCreate } from '#lib/types/ui/webhook.js';
	import type { Webhook, WebhookActionType, WebhookTargetMode, WebhookTargetType } from '#lib/types/webhook.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { destinationEnvironmentId, type EnvironmentRow } from '#lib/utils/environments.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';

	type WebhookFormProps = {
		open: boolean;
		existing?: EnvironmentRow<Webhook>;
		onSubmit: (data: WebhookCreate, environmentId: string) => void;
		isLoading: boolean;
	};

	let { open = $bindable(false), existing, onSubmit, isLoading }: WebhookFormProps = $props();
	const initial = untrack(() => existing);

	const targetTypeOptions = $derived([
		{ value: 'container', label: m.container(), description: m.webhook_target_type_container_description() },
		{ value: 'project', label: m.project(), description: m.webhook_target_type_project_description() },
		{ value: 'updater', label: m.updater(), description: m.webhook_target_type_updater_description() },
		{ value: 'gitops', label: m.gitops(), description: m.webhook_target_type_gitops_description() },
		{ value: 'provider', label: m.provider(), description: m.refresh_provider_target_description() }
	]);

	function getDefaultActionType(targetType: WebhookTargetType): WebhookActionType {
		switch (targetType) {
			case 'container':
			case 'project':
				return 'update';
			case 'updater':
				return 'run';
			case 'gitops':
				return 'sync';
			case 'provider':
				return 'refresh';
			default:
				return 'update';
		}
	}

	function getActionTypeOptions(
		targetType: WebhookTargetType
	): { value: WebhookActionType; label: string; description: string }[] {
		switch (targetType) {
			case 'container':
				return [
					{ value: 'update', label: m.common_update(), description: m.webhook_action_type_update_description() },
					{ value: 'start', label: m.common_start(), description: m.webhook_action_type_start_description() },
					{ value: 'stop', label: m.common_stop(), description: m.webhook_action_type_stop_description() },
					{ value: 'restart', label: m.common_restart(), description: m.webhook_action_type_restart_description() },
					{
						value: 'redeploy',
						label: m.common_redeploy(),
						description: m.webhook_action_type_redeploy_description()
					}
				];
			case 'project':
				return [
					{ value: 'update', label: m.common_update(), description: m.webhook_action_type_update_description() },
					{ value: 'up', label: m.common_up(), description: m.webhook_action_type_up_description() },
					{ value: 'down', label: m.common_down(), description: m.webhook_action_type_down_description() },
					{ value: 'restart', label: m.common_restart(), description: m.webhook_action_type_restart_description() },
					{
						value: 'redeploy',
						label: m.common_redeploy(),
						description: m.webhook_action_type_redeploy_description()
					}
				];
			case 'updater':
				return [
					{ value: 'run', label: m.webhook_action_type_run(), description: m.webhook_action_type_run_description() }
				];
			case 'gitops':
				return [{ value: 'sync', label: m.resource_sync_cap(), description: m.webhook_action_type_sync_description() }];
			case 'provider':
				return [{ value: 'refresh', label: m.common_refresh(), description: m.refresh_provider_action_description() }];
			default:
				return [];
		}
	}

	let pickedEnvironmentId = $state('');
	const environmentId = $derived(
		existing?.environmentId ?? destinationEnvironmentId(pickedEnvironmentId, 'webhooks:create')
	);

	const targetFields = ['targetId', 'resourceIds', 'repositoryId'] as const;
	const formSchema = z
		.object({
			name: z
				.string()
				.trim()
				.min(1, m.common_field_required({ field: m.common_name() })),
			targetType: z.enum(['container', 'project', 'updater', 'gitops', 'provider']),
			actionType: z.enum(['update', 'start', 'stop', 'restart', 'redeploy', 'up', 'down', 'run', 'sync', 'refresh']),
			targetMode: z.enum(['selected', 'all', 'repository']),
			targetId: z.string(),
			resourceIds: z.array(z.string()),
			repositoryId: z.string(),
			branch: z.string().trim(),
			changedFilesOnly: z.boolean(),
			skipDisabled: z.boolean()
		})
		.superRefine((data, ctx) => {
			if (data.targetType === 'updater' || data.targetMode === 'all') return;
			const addTargetIssue = (field: (typeof targetFields)[number]) =>
				ctx.addIssue({ code: 'custom', path: [field], message: m.webhook_target_resource_placeholder() });

			if (data.targetMode === 'repository') {
				if (!targetIds.has(data.repositoryId)) addTargetIssue('repositoryId');
			} else if (multiTarget) {
				if (data.resourceIds.length === 0 || !data.resourceIds.every((id) => targetIds.has(id))) {
					addTargetIssue('resourceIds');
				}
			} else if (!targetIds.has(selectedTargetId)) {
				addTargetIssue('targetId');
			}
		});

	const form = createForm(formSchema, {
		name: initial?.name ?? '',
		targetType: initial?.targetType ?? 'container',
		actionType: initial?.actionType ?? 'update',
		targetMode: initial?.targetMode || 'selected',
		targetId: '',
		resourceIds: initial?.resourceIds?.length ? [...initial.resourceIds] : [initial?.targetId ?? ''].filter(Boolean),
		repositoryId: initial?.repositoryId ?? '',
		branch: initial?.branch ?? '',
		changedFilesOnly: initial?.changedFilesOnly ?? false,
		skipDisabled: initial?.skipDisabled ?? false
	});
	const inputs = form.inputs;
	const targetType = $derived(inputs.targetType.value);
	const targetMode = $derived(inputs.targetMode.value);
	const resourceIds = $derived(inputs.resourceIds.value);
	const multiTarget = $derived(targetType === 'project' || targetType === 'gitops');
	const modeOptions = $derived([
		{ value: 'selected', label: m.selected_resources() },
		{ value: 'all', label: m.all_on_this_agent() },
		...(targetType === 'gitops' ? [{ value: 'repository', label: m.resource_repository_cap() }] : [])
	]);
	const targetQuery = createQuery(() => ({
		queryKey: ['webhook-target-options', targetType, environmentId, targetMode],
		queryFn: () => fetchTargetOptions(targetType, environmentId, targetMode),
		enabled: open && targetType !== 'updater' && targetMode !== 'all'
	}));
	const targetOptions = $derived(targetQuery.data ?? []);
	const targetOptionsLoading = $derived(targetQuery.isLoading);
	const loadError = $derived(targetQuery.error ? extractApiErrorMessage(targetQuery.error) : '');
	// A single-target webhook defaults to the first resource until the user picks one.
	const selectedTargetId = $derived.by(() => {
		if (multiTarget) return '';
		if (targetOptions.some((option) => option.value === inputs.targetId.value)) return inputs.targetId.value;
		return targetOptions[0]?.value ?? '';
	});
	const resourceOptions = $derived(
		targetOptions.map((option) => ({ ...option, selected: resourceIds.includes(option.value) }))
	);
	const selectedNames = $derived(
		resourceIds.map((id) => targetOptions.find((option) => option.value === id)?.label ?? id)
	);
	const targetIds = $derived(new Set(loadError ? [] : targetOptions.map((option) => option.value)));
	const hasTarget = $derived(
		!form.schema
			.safeParse(form.data())
			.error?.issues.some((issue) => targetFields.some((field) => field === issue.path[0]))
	);
	let actionTypeOptions = $derived(getActionTypeOptions(targetType));
	const targetLabel = $derived.by(() => {
		if (targetType === 'container') return m.container();
		if (targetType === 'project') return m.projects_title();
		if (targetType === 'provider') return m.provider();
		return m.git_syncs_title();
	});

	async function fetchTargetOptions(type: WebhookTargetType, envId: string, mode: WebhookTargetMode) {
		const request = { pagination: { page: 1, limit: -1 } };
		if (mode === 'repository') {
			const res = await gitRepositoryService.getRepositories(request);
			return res.data.map((r) => ({ value: r.id, label: r.name }));
		}
		if (type === 'container') {
			const res = await containerService.getContainersForEnvironment(envId, request);
			return res.data.map((c) => ({ value: c.id, label: c.names[0] ?? c.id }));
		}
		if (type === 'project') {
			const res = await projectService.getProjectsForEnvironment(envId, request);
			return res.data.map((p) => ({ value: p.id, label: p.name }));
		}
		if (type === 'gitops') {
			const res = await gitOpsSyncService.getSyncs(envId, request);
			return res.data.map((s) => ({ value: s.id, label: s.name }));
		}
		if (type === 'provider' && envId === '0') {
			const providers = await providerService.list();
			return providers.map((p) => ({ value: p.id, label: p.name }));
		}
		return [];
	}

	function handleTargetTypeChange(value: string) {
		inputs.targetType.value = value as WebhookTargetType;
		inputs.actionType.value = getDefaultActionType(inputs.targetType.value);
		resetTarget();
	}

	function handleEnvironmentChange(value: string) {
		pickedEnvironmentId = value;
		resetTarget();
	}

	function resetTarget() {
		inputs.targetMode.value = 'selected';
		inputs.resourceIds.value = [];
		inputs.repositoryId.value = '';
		for (const field of targetFields) inputs[field].error = null;
	}

	function handleSubmit() {
		if (isLoading) return;
		const data = form.validate();
		if (!data) return;

		onSubmit(
			{
				name: data.name,
				targetType: data.targetType,
				actionType: data.actionType,
				targetId: selectedTargetId,
				...(multiTarget && {
					targetMode: data.targetMode,
					resourceIds: data.targetMode === 'selected' ? data.resourceIds : []
				}),
				...(data.targetType === 'gitops' && {
					repositoryId: data.targetMode === 'repository' ? data.repositoryId : '',
					branch: data.branch,
					changedFilesOnly: data.changedFilesOnly,
					skipDisabled: data.skipDisabled
				})
			},
			environmentId
		);
	}
</script>

<ResponsiveDialog.Root
	bind:open
	variant="sheet"
	title={existing ? m.edit_webhook_targets() : m.create_webhook()}
	description={existing ? `${existing.name} · ${existing.environmentName}` : m.webhook_create_description()}
	contentClass="sm:max-w-125"
>
	<form onsubmit={preventDefault(handleSubmit)} class="grid gap-4 py-6">
		{#if !existing}
			<EnvironmentDestinationSelect
				bind:value={() => environmentId, handleEnvironmentChange}
				permission="webhooks:create"
				variant="field"
			/>
			<FormInput
				label={m.common_name()}
				type="text"
				placeholder={m.webhook_name_placeholder()}
				description={m.webhook_name_description()}
				bind:input={inputs.name}
			/>

			<SelectWithLabel
				id="webhook-target-type"
				label={m.target_type()}
				description={m.webhook_target_type_description()}
				value={targetType}
				options={targetTypeOptions}
				onValueChange={handleTargetTypeChange}
			/>

			<SelectWithLabel
				id="webhook-action-type"
				label={m.webhook_action_type_label()}
				description={m.webhook_action_type_description()}
				value={inputs.actionType.value}
				options={actionTypeOptions}
				onValueChange={(value) => (inputs.actionType.value = value as WebhookActionType)}
				disabled={actionTypeOptions.length === 1}
			/>
		{/if}
		{#if multiTarget}
			<SelectWithLabel
				id="webhook-target-mode"
				label={m.target_mode()}
				value={targetMode}
				options={modeOptions}
				onValueChange={(mode) => (inputs.targetMode.value = mode as WebhookTargetMode)}
			/>
			{#if targetMode === 'selected'}
				<div class="grid min-w-0 gap-2">
					<Label for="webhook-resource-ids">{targetLabel}</Label>
					<SearchableSelect
						triggerId="webhook-resource-ids"
						items={resourceOptions}
						closeOnSelect={false}
						isLoading={targetOptionsLoading}
						selectText={m.webhook_target_resource_placeholder()}
						displayText={selectedNames.join(', ')}
						onSelect={(id) =>
							(inputs.resourceIds.value = resourceIds.includes(id)
								? resourceIds.filter((v) => v !== id)
								: [...resourceIds, id])
						}
					/>
					{#if inputs.resourceIds.error}
						<p class="text-xs font-medium text-destructive">{inputs.resourceIds.error}</p>
					{/if}
				</div>
			{:else if targetMode === 'repository'}
				<SelectWithLabel
					id="webhook-repository"
					label={m.resource_repository_cap()}
					bind:value={inputs.repositoryId.value}
					error={inputs.repositoryId.error}
					options={targetOptions}
					disabled={targetOptionsLoading || !targetOptions.length}
				/>
			{/if}
			{#if targetType === 'gitops'}
				<TextInputWithLabel
					id="webhook-branch"
					label={m.git_sync_branch()}
					bind:value={inputs.branch.value}
					placeholder={m.any_branch()}
				/>
				<SwitchWithLabel
					id="webhook-changed-files"
					label={m.changed_managed_files_only()}
					bind:checked={inputs.changedFilesOnly.value}
				/>
				<SwitchWithLabel
					id="webhook-skip-disabled"
					label={m.skip_disabled_syncs()}
					bind:checked={inputs.skipDisabled.value}
				/>
			{/if}
		{:else if targetType !== 'updater'}
			<SelectWithLabel
				id="webhook-target-id"
				label={targetLabel}
				description={m.webhook_target_resource_description()}
				value={selectedTargetId}
				error={inputs.targetId.error}
				onValueChange={(value) => (inputs.targetId.value = value)}
				options={targetOptions}
				disabled={targetOptionsLoading || targetOptions.length === 0}
				placeholder={
					targetOptionsLoading ? m.webhook_target_resource_loading() : m.webhook_target_resource_placeholder()
				}
			/>
		{/if}
		{#if loadError}<p role="alert" class="text-sm text-destructive">{loadError}</p>{/if}
	</form>

	{#snippet footer()}
		<SheetFooterActions
			bind:open
			cancelDisabled={isLoading}
			submitDisabled={isLoading || !hasTarget}
			editing={!!existing}
			submitLoading={isLoading}
			onSubmit={handleSubmit}
			submitLabel={existing ? m.common_save_changes() : m.create_webhook()}
		/>
	{/snippet}
</ResponsiveDialog.Root>
