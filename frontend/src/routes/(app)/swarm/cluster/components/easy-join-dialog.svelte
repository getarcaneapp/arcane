<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { onDestroy } from 'svelte';
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { swarmJoinCandidatesQuery } from '#lib/query/swarm.js';
	import { swarmService } from '#lib/services/swarm-service.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import type { SwarmJoinCandidate, SwarmJoinEnvironmentResult, SwarmJoinEnvironmentTarget } from '#lib/types/swarm.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { parseList } from '#lib/utils/form-parsers.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	type Props = {
		open: boolean;
		managerEnvironmentId?: string;
		targetEnvironmentId?: string;
		onComplete?: () => void | Promise<void>;
	};

	let { open = $bindable(false), managerEnvironmentId, targetEnvironmentId, onComplete }: Props = $props();
	const candidatesQuery = createQuery(() => {
		const environmentId = managerEnvironmentId;
		return {
			...swarmJoinCandidatesQuery(environmentId, userStore.current),
			enabled: open && !!environmentId && hasPermission('swarm:join', environmentId)
		};
	});
	const candidates = $derived(
		(candidatesQuery.data ?? []).filter(
			(candidate) => !targetEnvironmentId || candidate.environmentId === targetEnvironmentId
		)
	);
	let managerAddressesInput = $state('');
	let targetDraft = $state.raw<Record<string, SwarmJoinEnvironmentTarget> | null>(null);
	const targets = $derived.by(() => {
		if (targetDraft) return targetDraft;
		if (!targetEnvironmentId || !candidates[0]) return {};
		const candidate = candidates[0];
		return {
			[candidate.environmentId]: {
				environmentId: candidate.environmentId,
				role: 'worker' as const,
				availability: 'active' as const
			}
		};
	});
	const joinSchema = z.object({
		remoteAddrs: z.string().transform(parseList),
		targets: z
			.array(
				z.object({
					environmentId: z.string(),
					role: z.enum(['worker', 'manager']),
					availability: z.enum(['active', 'pause', 'drain']).optional(),
					listenAddr: z.string().trim().optional(),
					advertiseAddr: z.string().trim().optional(),
					dataPathAddr: z.string().trim().optional()
				})
			)
			.min(1, { error: () => m.swarm_easy_join_targets_required() })
	});
	const validation = $derived(
		joinSchema.safeParse({ remoteAddrs: managerAddressesInput, targets: Object.values(targets) })
	);
	let results = $state.raw<SwarmJoinEnvironmentResult[]>([]);
	let mutationError = $state('');
	const errorMessage = $derived.by(() => {
		if (mutationError) return mutationError;
		if (candidatesQuery.error) return extractApiErrorMessage(candidatesQuery.error);
		return '';
	});
	let isJoining = $state(false);
	const isLoading = $derived(candidatesQuery.isFetching || isJoining);
	let destroyed = false;
	onDestroy(() => {
		destroyed = true;
	});

	function toggleCandidate(candidate: SwarmJoinCandidate, selected: boolean) {
		if (selected) {
			targetDraft = {
				...targets,
				[candidate.environmentId]: {
					environmentId: candidate.environmentId,
					role: 'worker',
					availability: 'active'
				}
			};
			return;
		}
		const next = { ...targets };
		delete next[candidate.environmentId];
		targetDraft = next;
	}

	function updateTarget(environmentId: string, update: Partial<SwarmJoinEnvironmentTarget>) {
		const current = targets[environmentId];
		if (!current) return;
		targetDraft = { ...targets, [environmentId]: { ...current, ...update } };
	}

	async function joinSelected() {
		const environmentId = managerEnvironmentId;
		if (!environmentId || !validation.success) return;
		isJoining = true;
		mutationError = '';
		results = [];
		const result = await tryCatch(swarmService.joinEnvironments(validation.data, environmentId));
		if (destroyed || environmentId !== managerEnvironmentId) {
			isJoining = false;
			return;
		}
		await handleApiResultWithCallbacks({
			result,
			message: m.swarm_cluster_join_failed(),
			setLoadingState: (value) => (isJoining = value),
			onSuccess: async (response) => {
				results = response.results;
				await onComplete?.();
			},
			onError: (error) => {
				mutationError = extractApiErrorMessage(error);
			}
		});
	}

	function resultLabel(result: SwarmJoinEnvironmentResult): string {
		switch (result.state) {
			case 'joined':
				return m.swarm_easy_join_result_joined();
			case 'already_member':
				return m.swarm_easy_join_result_already_member();
			case 'joined_unverified':
				return m.swarm_easy_join_result_joined_unverified();
			case 'failed':
			default:
				return m.common_failed();
		}
	}
</script>

<ResponsiveDialog
	bind:open
	title={m.swarm_easy_join_title()}
	description={m.swarm_easy_join_description()}
	contentClass="sm:max-w-3xl"
>
	<div class="space-y-5 py-4">
		{#if errorMessage}
			<Alert.Root variant="destructive">
				<Alert.Title>{m.common_action_failed()}</Alert.Title>
				<Alert.Description>{errorMessage}</Alert.Description>
			</Alert.Root>
		{/if}

		{#if isLoading && candidates.length === 0}
			<div class="flex justify-center py-10"><Spinner class="size-6" /></div>
		{:else if candidates.length === 0}
			<div class="rounded-lg border border-dashed p-6 text-center text-sm text-muted-foreground">
				{m.swarm_easy_join_no_candidates()}
			</div>
		{:else}
			<div class="space-y-1.5">
				<label for="easy-join-manager-addresses" class="text-sm font-medium">
					{m.swarm_cluster_manager_addresses_label()}
				</label>
				<Input
					id="easy-join-manager-addresses"
					placeholder={m.swarm_cluster_join_remote_addrs_placeholder()}
					bind:value={managerAddressesInput}
					disabled={isJoining}
				/>
				<p class="text-xs text-muted-foreground">{m.swarm_easy_join_manager_addresses_help()}</p>
			</div>
			<div class="space-y-3">
				{#each candidates as candidate (candidate.environmentId)}
					{const target = $derived(targets[candidate.environmentId])}
					<div class="rounded-lg border p-4">
						<label class="flex items-start gap-3">
							<Checkbox
								class="mt-0.5"
								checked={!!target}
								disabled={isJoining}
								onCheckedChange={(checked) => toggleCandidate(candidate, checked)}
							/>
							<span>
								<span class="block text-sm font-medium">{candidate.environmentName}</span>
								<span class="text-xs text-muted-foreground">{candidate.environmentType} · {candidate.status}</span>
							</span>
						</label>

						{#if target}
							<div class="mt-4 space-y-3 border-t pt-4">
								<div class="grid gap-3 sm:grid-cols-2">
									<SelectWithLabel
										id={`easy-join-role-${candidate.environmentId}`}
										label={m.common_role()}
										value={target.role}
										disabled={isJoining}
										options={[
											{ value: 'worker', label: m.worker() },
											{ value: 'manager', label: m.manager() }
										]}
										onValueChange={(value) =>
											updateTarget(candidate.environmentId, {
												role: value as 'worker' | 'manager'
											})
										}
									/>
									<SelectWithLabel
										id={`easy-join-availability-${candidate.environmentId}`}
										label={m.swarm_availability()}
										value={target.availability ?? 'active'}
										disabled={isJoining}
										options={[
											{ value: 'active', label: m.common_active() },
											{ value: 'pause', label: m.common_pause() },
											{ value: 'drain', label: m.drain() }
										]}
										onValueChange={(value) =>
											updateTarget(candidate.environmentId, {
												availability: value as 'active' | 'pause' | 'drain'
											})
										}
									/>
								</div>
								<div class="grid gap-3 sm:grid-cols-3">
									<Input
										placeholder={m.swarm_cluster_listen_addr_placeholder()}
										value={target.listenAddr ?? ''}
										disabled={isJoining}
										oninput={(event) =>
											updateTarget(candidate.environmentId, { listenAddr: event.currentTarget.value })
										}
									/>
									<Input
										placeholder={m.swarm_cluster_advertise_addr_placeholder()}
										value={target.advertiseAddr ?? ''}
										disabled={isJoining}
										oninput={(event) =>
											updateTarget(candidate.environmentId, { advertiseAddr: event.currentTarget.value })
										}
									/>
									<Input
										placeholder={m.swarm_easy_join_data_path_placeholder()}
										value={target.dataPathAddr ?? ''}
										disabled={isJoining}
										oninput={(event) =>
											updateTarget(candidate.environmentId, { dataPathAddr: event.currentTarget.value })
										}
									/>
								</div>
							</div>
						{/if}
					</div>
				{/each}
			</div>
		{/if}

		{#if results.length > 0}
			<div class="space-y-2 rounded-lg border p-4">
				<div class="font-medium">{m.swarm_easy_join_results_title()}</div>
				{#each results as result (result.environmentId)}
					<div class="flex items-start justify-between gap-4 text-sm">
						<span>
							{candidates.find((candidate) => candidate.environmentId === result.environmentId)?.environmentName ??
								result.environmentId}
						</span>
						<span
							class={
								result.state === 'failed'
									? 'min-w-0 text-right break-words text-destructive'
									: 'min-w-0 text-right break-words text-muted-foreground'
							}
						>
							{resultLabel(result)}{result.error ? `: ${result.error}` : ''}
						</span>
					</div>
				{/each}
			</div>
		{/if}

		<div class="flex justify-end gap-2 border-t pt-4">
			<ArcaneButton action="base" tone="outline" customLabel={m.common_cancel()} onclick={() => (open = false)} />
			<ArcaneButton
				action="create"
				customLabel={m.swarm_easy_join_action()}
				onclick={joinSelected}
				loading={isLoading}
				disabled={isLoading || !validation.success}
			/>
		</div>
	</div>
</ResponsiveDialog>
