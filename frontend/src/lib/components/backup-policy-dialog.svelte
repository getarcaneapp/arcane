<script lang="ts" generics="TPolicy extends BackupPolicy, TUpdate extends { id?: string } = UpdateBackupPolicy">
	import type { RemoteDestination, UpdateBackupPolicy } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';
	import { createQuery } from '@tanstack/svelte-query';
	import { untrack, type Snippet } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import BackupPolicyFields from '#lib/components/backup-policy-fields.svelte';
	import * as m from '#lib/paraglide/messages.js';
	import { remoteDestinationAllQuery } from '#lib/query/backups.js';
	import type { BackupPolicy, BackupPolicyForm } from '#lib/types/ui/backup.js';
	import { GLOBAL_SCOPE } from '#lib/types/ui/role.js';
	import { extractApiErrorField, extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import {
		backupDestinationFromFlags,
		backupPolicyDestinationValues,
		backupPolicyUpdateFromPolicy
	} from '#lib/utils/backups.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		open = $bindable(),
		idPrefix,
		policies,
		policyId,
		description,
		enabledDescription,
		enabledError = null,
		defaultSchedule,
		defaultEnabled = true,
		showStopContainers = false,
		stopContainersDescription,
		retentionDescription,
		defaultStopContainers = false,
		destinations,
		beforeFields,
		afterFields,
		policyPayload = (policy) => backupPolicyUpdateFromPolicy(policy, showStopContainers) as unknown as TUpdate,
		extendUpdate = (update) => update as unknown as TUpdate,
		updatePolicies,
		messages,
		onSaved,
		contentClass = 'sm:max-w-180'
	}: {
		open: boolean;
		idPrefix: string;
		policies: TPolicy[];
		policyId?: string;
		description: string;
		enabledDescription: string;
		enabledError?: string | null;
		defaultSchedule: string;
		defaultEnabled?: boolean;
		showStopContainers?: boolean;
		stopContainersDescription?: string;
		retentionDescription?: string;
		defaultStopContainers?: boolean;
		destinations?: RemoteDestination[];
		beforeFields?: Snippet;
		afterFields?: Snippet;
		policyPayload?: (policy: TPolicy) => TUpdate;
		extendUpdate?: (update: UpdateBackupPolicy) => TUpdate;
		updatePolicies: (policies: TUpdate[]) => Promise<TPolicy[]>;
		messages: { saved: string; saveFailed: string; removed: string };
		onSaved: (policies: TPolicy[]) => void;
		contentClass?: 'sm:max-w-180' | 'sm:max-w-190';
	} = $props();

	let saving = $state(false);
	let deleting = $state(false);
	const canListDestinations = $derived(hasPermission('s3-destinations:list', GLOBAL_SCOPE));
	const destinationsAccessible = $derived(destinations !== undefined || canListDestinations);
	const destinationsQuery = createQuery(() => ({
		...remoteDestinationAllQuery(),
		enabled: !destinations && canListDestinations
	}));
	const loadedDestinations = $derived(destinationsQuery.data ?? []);
	const destinationsLoading = $derived(destinationsQuery.isLoading);
	const destinationsLoadError = $derived(
		destinationsQuery.error ? extractApiErrorMessage(destinationsQuery.error) : null
	);
	const initialPolicy = untrack(() => policies.find((item) => item.id === policyId));
	function initialForm(): BackupPolicyForm {
		if (!initialPolicy) return newPolicy();
		return {
			enabled: initialPolicy.enabled,
			schedule: initialPolicy.schedule,
			retentionCount: initialPolicy.retentionCount,
			stopContainers: initialPolicy.stopContainers ?? false,
			s3DestinationId: initialPolicy.s3DestinationId || '',
			destination: backupDestinationFromFlags(initialPolicy.localEnabled, initialPolicy.s3Enabled)
		};
	}
	let form = $state<BackupPolicyForm>(initialForm());
	let scheduleServerError = $state<string | null>(null);

	const destinationList = $derived(destinations ?? loadedDestinations);
	// 0 keeps every backup, so an empty field must not be read as 0.
	const retentionError = { error: () => m.volume_backup_retention_invalid() };
	const policySchema = z
		.object({
			enabled: z.boolean(),
			schedule: z
				.string()
				.trim()
				.min(1, { error: () => m.jobs_cron_required() }),
			retentionCount: z.int(retentionError).min(0, retentionError).max(3650, retentionError),
			stopContainers: z.boolean(),
			destination: z.enum(['local', 's3', 'local_s3']),
			s3DestinationId: z.string()
		})
		.superRefine((data, ctx) => {
			if (data.enabled && enabledError) ctx.addIssue({ code: 'custom', path: ['enabled'], message: enabledError });
			if (data.destination === 'local' || destinationsLoading) return;
			const addDestinationIssue = (message: string) =>
				ctx.addIssue({ code: 'custom', path: ['s3DestinationId'], message });
			if (!data.s3DestinationId) {
				addDestinationIssue(m.volume_backup_remote_destination_required());
				return;
			}
			// A destination that could not be enumerated is retained as configured.
			if (destinations || !destinationsAccessible || destinationsLoadError) return;
			if (!loadedDestinations.some((item) => item.id === data.s3DestinationId)) {
				addDestinationIssue(m.volume_backup_destination_unavailable());
			}
		});
	const validation = $derived(policySchema.safeParse(form));
	const errors = $derived(validation.error ? z.flattenError(validation.error).fieldErrors : {});
	const canSave = $derived(validation.success && !scheduleServerError);

	function newPolicy(): BackupPolicyForm {
		return {
			enabled: defaultEnabled,
			schedule: defaultSchedule,
			retentionCount: 7,
			stopContainers: defaultStopContainers,
			destination: 'local',
			s3DestinationId: ''
		};
	}

	function updateForm(values: Partial<BackupPolicyForm>) {
		form = { ...form, ...values };
		scheduleServerError = null;
	}

	async function savePolicies() {
		if (!validation.success || !canSave) return;
		const { enabled, schedule, retentionCount, stopContainers, destination, s3DestinationId } = validation.data;
		saving = true;
		try {
			const current = extendUpdate({
				id: initialPolicy?.id ?? '',
				enabled,
				schedule,
				retentionCount,
				...backupPolicyDestinationValues(destination, s3DestinationId),
				...(showStopContainers ? { stopContainers } : {})
			});
			const existing = policies.map(policyPayload);
			let next = [...existing, current];
			if (policyId) {
				next = existing.map((policy) => (policy.id === policyId ? current : policy));
			}
			const saved = await tryCatch(updatePolicies(next));
			if (saved.error !== null) {
				if (extractApiErrorField(saved.error) === 'schedule') scheduleServerError = extractApiErrorMessage(saved.error);
				else toast.error(messages.saveFailed, { description: extractApiErrorMessage(saved.error) });
				return;
			}
			onSaved(saved.data);
			open = false;
			toast.success(messages.saved);
		} finally {
			saving = false;
		}
	}

	async function deletePolicy() {
		if (!policyId) return;
		deleting = true;
		try {
			const removed = await tryCatch(
				updatePolicies(policies.filter((policy) => policy.id !== policyId).map(policyPayload))
			);
			if (removed.error !== null) {
				toast.error(removed.error instanceof Error ? removed.error.message : messages.saveFailed);
				return;
			}
			onSaved(removed.data);
			open = false;
			toast.success(messages.removed);
		} finally {
			deleting = false;
		}
	}
</script>

<ResponsiveDialog
	bind:open
	title={policyId ? m.jobs_edit_schedule() : m.system_backups_add_schedule()}
	{description}
	contentClass={contentClass === 'sm:max-w-190' ? 'sm:max-w-190' : 'sm:max-w-180'}
>
	<div class="space-y-4 py-2">
		{#if beforeFields}
			{@render beforeFields()}
		{/if}
		<BackupPolicyFields
			{idPrefix}
			{form}
			destinations={destinationList}
			scheduleError={errors.schedule?.[0] ?? scheduleServerError}
			retentionError={errors.retentionCount?.[0]}
			destinationError={errors.s3DestinationId?.[0]}
			enabledError={errors.enabled?.[0]}
			{enabledDescription}
			schedulePlaceholder={defaultSchedule}
			{showStopContainers}
			{stopContainersDescription}
			{retentionDescription}
			{destinationsLoading}
			destinationReadOnly={!destinationsAccessible}
			{destinationsLoadError}
			onChange={updateForm}
		/>
		{#if afterFields}
			{@render afterFields()}
		{/if}
	</div>
	{#snippet footer()}
		{#if policyId}
			<ArcaneButton
				action="remove"
				customLabel={m.backups_remove_schedule()}
				onclick={deletePolicy}
				loading={deleting}
				disabled={saving || deleting}
			/>
		{/if}
		<ArcaneButton action="cancel" onclick={() => (open = false)} />
		<ArcaneButton
			action={policyId ? 'save' : 'create'}
			customLabel={policyId ? m.common_save_changes() : undefined}
			onclick={savePolicies}
			loading={saving}
			disabled={saving || deleting || !canSave}
		/>
	{/snippet}
</ResponsiveDialog>
