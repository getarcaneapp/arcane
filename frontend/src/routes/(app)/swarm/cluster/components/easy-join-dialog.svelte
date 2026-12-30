<script lang="ts">
	import type { SwarmJoinCandidate, SwarmJoinEnvironmentResult, SwarmJoinEnvironmentTarget } from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Checkbox } from '@getarcaneapp/ui/checkbox';
	import * as Empty from '@getarcaneapp/ui/empty';
	import { Label } from '@getarcaneapp/ui/label';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';
	import { Separator } from '@getarcaneapp/ui/separator';
	import { Spinner } from '@getarcaneapp/ui/spinner';
	import { createQuery } from '@tanstack/svelte-query';
	import { onDestroy } from 'svelte';
	import { z } from 'zod/v4';

	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import TextInputWithLabel from '#lib/components/form/text-input-with-label.svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { swarmJoinCandidatesQuery } from '#lib/query/swarm.js';
	import { swarmService } from '#lib/services/swarm-service.js';
	import userStore from '#lib/stores/user-store.svelte.js';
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
			<Empty.Root>
				<Empty.Header>
					<Empty.Description>{m.swarm_easy_join_no_candidates()}</Empty.Description>
				</Empty.Header>
			</Empty.Root>
		{:else}
			<TextInputWithLabel
				id="easy-join-manager-addresses"
				label={m.swarm_cluster_manager_addresses_label()}
				placeholder={m.swarm_cluster_join_remote_addrs_placeholder()}
				bind:value={managerAddressesInput}
				disabled={isJoining}
				helpText={m.swarm_easy_join_manager_addresses_help()}
			/>
			<div class="divide-y divide-border/50">
				{#each candidates as candidate (candidate.environmentId)}
					{const target = $derived(targets[candidate.environmentId])}
					<div class="py-4 first:pt-0 last:pb-0">
						<div class="flex items-start gap-3">
							<Checkbox
								id={`easy-join-agent-${candidate.environmentId}`}
								class="mt-0.5"
								checked={!!target}
								disabled={isJoining}
								onCheckedChange={(checked) => toggleCandidate(candidate, checked)}
							/>
							<Label for={`easy-join-agent-${candidate.environmentId}`} class="flex-1">
								<span class="block">{candidate.environmentName}</span>
								<span class="text-xs font-normal text-muted-foreground">
									{candidate.environmentType} · {candidate.status}
								</span>
							</Label>
						</div>

						{#if target}
							<div class="mt-4 grid gap-4">
								<div class="grid gap-4 sm:grid-cols-2">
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
								<div class="grid gap-4 sm:grid-cols-3">
									<TextInputWithLabel
										id={`easy-join-listen-${candidate.environmentId}`}
										label={m.swarm_cluster_listen_addr_placeholder()}
										value={target.listenAddr ?? ''}
										disabled={isJoining}
										onChange={(value) => updateTarget(candidate.environmentId, { listenAddr: value })}
									/>
									<TextInputWithLabel
										id={`easy-join-advertise-${candidate.environmentId}`}
										label={m.swarm_cluster_advertise_addr_placeholder()}
										value={target.advertiseAddr ?? ''}
										disabled={isJoining}
										onChange={(value) => updateTarget(candidate.environmentId, { advertiseAddr: value })}
									/>
									<TextInputWithLabel
										id={`easy-join-data-path-${candidate.environmentId}`}
										label={m.swarm_easy_join_data_path_placeholder()}
										value={target.dataPathAddr ?? ''}
										disabled={isJoining}
										onChange={(value) => updateTarget(candidate.environmentId, { dataPathAddr: value })}
									/>
								</div>
							</div>
						{/if}
					</div>
				{/each}
			</div>
		{/if}

		{#if results.length > 0}
			<Separator />
			<div class="space-y-2">
				<h3 class="text-sm font-medium">{m.swarm_easy_join_results_title()}</h3>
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

		<Separator />
		<div class="flex justify-end gap-2">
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
