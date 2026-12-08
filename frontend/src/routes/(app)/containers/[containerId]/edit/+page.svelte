<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { createMutation, useQueryClient } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import {
		containerFormSchema,
		formValuesFromEditConfig,
		hasContainerFormChanges,
		rowsFromEditConfig,
		toEditRequest
	} from '#lib/components/containers/container-form/container-form-state.js';
	import ContainerForm from '#lib/components/containers/container-form/container-form.svelte';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import { useUnsavedChangesGuard } from '#lib/hooks/use-unsaved-changes-guard.svelte.js';
	import { ArrowLeftIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { containerService } from '#lib/services/container-service.js';
	import type { ContainerEdit } from '#lib/types/container.js';
	import { activityToastOptions, extractActivityId } from '#lib/utils/activity-toast.js';
	import { applyApiFieldError, extractApiErrorMessage } from '#lib/utils/api.js';
	import { environmentHref } from '#lib/utils/environments.js';
	import { createForm } from '#lib/utils/settings.svelte.js';

	let { data } = $props();

	const queryClient = useQueryClient();
	// The form is intentionally seeded once from the load-time snapshot.
	// svelte-ignore state_referenced_locally
	const initialValues = formValuesFromEditConfig(data.editConfig);
	const form = createForm<typeof containerFormSchema>(containerFormSchema, initialValues);
	const initialRows = untrack(() => rowsFromEditConfig(data.editConfig));
	const initialRowsSnapshot = JSON.stringify(initialRows);
	let rows = $state(initialRows);
	const hasChanges = $derived(hasContainerFormChanges(form.inputs, initialValues, rows, initialRowsSnapshot));
	const leaveGuard = useUnsavedChangesGuard(() => hasChanges);

	const editContainerMutation = createMutation(() => ({
		mutationFn: (request: ContainerEdit) => containerService.editContainer(data.containerId, request, data.envId),
		onSuccess: async (details) => {
			toast.success(m.edit_success(), activityToastOptions(extractActivityId(details)));
			await queryClient.invalidateQueries({ queryKey: queryKeys.containers.all });
			queryClient.removeQueries({ queryKey: queryKeys.containers.detail(data.envId, data.containerId) });
			queryClient.removeQueries({ queryKey: queryKeys.containers.editConfig(data.envId, data.containerId) });
			if (leaveGuard.allowLeave()) {
				goto(resolve(`/(app)/containers/[containerId]?env=${encodeURIComponent(data.envId)}`, { containerId: details.id }));
			}
		},
		onError: (error) => {
			applyApiFieldError(form.inputs, error);
			toast.error(m.edit_failed(), { description: extractApiErrorMessage(error) });
		}
	}));

	function handleSubmit() {
		const values = form.validate();
		if (!values) return;
		const request = toEditRequest(values, rows);
		openConfirmDialog({
			title: m.edit_confirm_title(),
			message: m.edit_confirm_message({ name: data.editConfig.name }),
			confirm: {
				label: m.common_save(),
				destructive: false,
				action: () => {
					editContainerMutation.mutate(request);
				}
			}
		});
	}
</script>

<div class="flex h-full min-h-0 flex-col">
	<div class="sticky top-0 mb-2 border-b">
		<div class="mx-auto flex h-16 max-w-full items-center gap-4 px-6">
			<ArcaneButton
				action="base"
				tone="ghost"
				href={environmentHref(`/containers/${data.containerId}`, data.envId)}
				class="gap-2 bg-transparent"
				icon={ArrowLeftIcon}
				customLabel={m.common_back()}
			/>
			<div class="hidden h-4 w-px bg-border sm:block"></div>
			<div class="flex min-w-0 items-center">
				<EnvironmentDestinationSelect value={data.envId} variant="prefix" readonly />
				<h1 class="truncate text-sm font-semibold">{m.common_edit()} · {data.editConfig.name}</h1>
			</div>
		</div>
	</div>

	<div class="mx-auto w-full max-w-full px-6 py-6">
		<div class="mb-6 rounded-lg border border-warning/40 bg-warning/10 px-4 py-3 text-sm text-warning">
			{m.edit_recreate_banner()}
		</div>
		<ContainerForm
			mode="edit"
			{form}
			bind:rows
			cancelHref={environmentHref(`/containers/${data.containerId}`, data.envId)}
			environmentId={data.envId}
			hostnamePlaceholder={data.editConfig.id.slice(0, 12)}
			submitting={editContainerMutation.isPending}
			onSubmit={handleSubmit}
		/>
	</div>
</div>
