<script lang="ts" generics="TPolicy extends BackupPolicy, TUpdate extends { id: string } = UpdateBackupPolicy">
	import { createQuery } from '@tanstack/svelte-query';
	import { untrack, type Snippet } from 'svelte';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import BackupPolicyFields from '#lib/components/backup-policy-fields.svelte';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import * as m from '#lib/paraglide/messages.js';
	import { s3DestinationAllQuery } from '#lib/query/backups.js';
	import type { UpdateBackupPolicy, S3Destination } from '#lib/types/backup.js';
	import { GLOBAL_SCOPE } from '#lib/types/role.js';
	import type { BackupPolicy, BackupPolicyForm } from '#lib/types/ui/backup.js';
	import { extractApiErrorField, extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import {
		backupDestinationFromFlags,
		backupPolicyDestinationValues,
		backupPolicyUpdateFromPolicy
	} from '#lib/utils/backups.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	type PolicyForm = BackupPolicyForm & { id: string; serverError?: string };

	let {
		open = $bindable(),
		idPrefix,
		policies,
		policyId,
		addTitle,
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
		addTitle: string;
		description: string;
		enabledDescription: string;
		enabledError?: string | null;
		defaultSchedule: string;
		defaultEnabled?: boolean;
		showStopContainers?: boolean;
		stopContainersDescription?: string;
		retentionDescription?: string;
		defaultStopContainers?: boolean;
		destinations?: S3Destination[];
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
		...s3DestinationAllQuery(),
		enabled: !destinations && canListDestinations
	}));
	const loadedDestinations = $derived(destinationsQuery.data ?? []);
	const destinationsLoading = $derived(destinationsQuery.isLoading);
	const destinationsLoadError = $derived(
		destinationsQuery.error ? extractApiErrorMessage(destinationsQuery.error) : null
	);
	const initialPolicy = untrack(() => policies.find((item) => item.id === policyId));
	function initialForm(): PolicyForm {
		if (!initialPolicy) return newPolicy();
		return {
			id: initialPolicy.id,
			enabled: initialPolicy.enabled,
			schedule: initialPolicy.schedule,
			retentionCount: initialPolicy.retentionCount,
			stopContainers: initialPolicy.stopContainers ?? false,
			s3DestinationId: initialPolicy.s3DestinationId || '',
			destination: backupDestinationFromFlags(initialPolicy.localEnabled, initialPolicy.s3Enabled)
		};
	}
	let form = $state<PolicyForm>(initialForm());

	const destinationList = $derived(destinations ?? loadedDestinations);
	const scheduleError = $derived.by(() => {
		if (!form.schedule.trim()) return m.jobs_cron_required();
		return form.serverError ?? null;
	});
	const retentionError = $derived.by(() => {
		if (Number.isInteger(Number(form.retentionCount)) && form.retentionCount >= 0 && form.retentionCount <= 3650)
			return null;
		return m.volume_backup_retention_invalid();
	});
	const destinationError = $derived.by(() => {
		if (form.destination === 'local' || destinationsLoading) return null;
		if (!form.s3DestinationId) return m.volume_backup_s3_destination_required();
		// A destination that could not be enumerated is retained as configured.
		if (!destinationsAccessible || destinationsLoadError) return null;
		if (!destinations && !loadedDestinations.some((item) => item.id === form.s3DestinationId))
			return m.volume_backup_destination_unavailable();
		return null;
	});
	const activeEnabledError = $derived(form.enabled ? enabledError : null);
	const formInvalid = $derived(Boolean(scheduleError || retentionError || destinationError || activeEnabledError));

	function newPolicy(): PolicyForm {
		return {
			id: '',
			enabled: defaultEnabled,
			schedule: defaultSchedule,
			retentionCount: 7,
			stopContainers: defaultStopContainers,
			destination: 'local',
			s3DestinationId: ''
		};
	}

	function updateForm(values: Partial<BackupPolicyForm>) {
		form = { ...form, ...values, serverError: undefined };
	}

	async function savePolicies() {
		if (formInvalid) return;
		saving = true;
		try {
			const current = extendUpdate({
				id: form.id,
				enabled: form.enabled,
				schedule: form.schedule,
				retentionCount: Number(form.retentionCount),
				...backupPolicyDestinationValues(form.destination, form.s3DestinationId),
				...(showStopContainers ? { stopContainers: form.stopContainers ?? false } : {})
			});
			const existing = policies.map(policyPayload);
			let next = [...existing, current];
			if (policyId) {
				next = existing.map((policy) => (policy.id === policyId ? current : policy));
			}
			const saved = await tryCatch(updatePolicies(next));
			if (saved.error !== null) {
				if (extractApiErrorField(saved.error) === 'schedule')
					form = { ...form, serverError: extractApiErrorMessage(saved.error) };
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
	title={policyId ? m.jobs_edit_schedule() : addTitle}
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
			{scheduleError}
			{retentionError}
			{destinationError}
			enabledError={activeEnabledError}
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
		<ArcaneButton action="save" onclick={savePolicies} loading={saving} disabled={saving || deleting || formInvalid} />
	{/snippet}
</ResponsiveDialog>
