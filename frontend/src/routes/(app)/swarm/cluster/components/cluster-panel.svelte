<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as Card from '@getarcaneapp/ui/card';
	import { CopyButton } from '@getarcaneapp/ui/copy-button';
	import { Input } from '@getarcaneapp/ui/input';
	import * as InputGroup from '@getarcaneapp/ui/input-group';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';
	import { Switch } from '@getarcaneapp/ui/switch';
	import { Textarea } from '@getarcaneapp/ui/textarea';
	import { createQuery } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import { EyeOffIcon, EyeOnIcon, LockIcon, SettingsIcon, UsersIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { swarmInfoQuery, swarmJoinTokensQuery, swarmUnlockKeyQuery } from '#lib/query/swarm.js';
	import { swarmService } from '#lib/services/swarm-service.js';
	import type { SwarmInitRequest, SwarmJoinRequest, SwarmUpdateRequest } from '#lib/types/api.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { parseList } from '#lib/utils/form-parsers.js';
	import { createForm } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		environmentId,
		locked,
		onChanged
	}: { environmentId: string; locked: boolean; onChanged?: () => void | Promise<void> } = $props();

	const infoQuery = createQuery(() => {
		const requestedEnvironmentId = environmentId;
		return {
			...swarmInfoQuery(requestedEnvironmentId),
			enabled: hasPermission('swarm:read', requestedEnvironmentId),
			retry: false
		};
	});
	const joinTokensQuery = createQuery(() => {
		const requestedEnvironmentId = environmentId;
		return {
			...swarmJoinTokensQuery(requestedEnvironmentId),
			enabled: hasPermission('swarm:unlock', requestedEnvironmentId),
			retry: false
		};
	});
	const unlockKeyQuery = createQuery(() => {
		const requestedEnvironmentId = environmentId;
		return {
			...swarmUnlockKeyQuery(requestedEnvironmentId),
			enabled: hasPermission('swarm:unlock', requestedEnvironmentId),
			retry: false
		};
	});
	const swarmInfo = $derived(infoQuery.data ?? null);
	const joinTokens = $derived(joinTokensQuery.data ?? null);
	const unlockKey = $derived(unlockKeyQuery.data?.unlockKey ?? '');
	let showManagerToken = $state(false);
	let showWorkerToken = $state(false);
	let securityDialogOpen = $state(false);
	const isSwarmInitialized = $derived(!!swarmInfo?.id);

	function jsonObjectText(label: () => string) {
		return z
			.string()
			.trim()
			.superRefine((text, ctx) => {
				try {
					if (z.record(z.string(), z.unknown()).safeParse(parseSpec(text)).success) return;
					ctx.addIssue({ code: 'custom', message: m.swarm_cluster_json_object_error({ label: label() }) });
				} catch {
					ctx.addIssue({ code: 'custom', message: m.swarm_cluster_json_invalid_error({ label: label() }) });
				}
			});
	}

	function parseSpec(text: string): Record<string, unknown> {
		return JSON.parse(text || '{}');
	}

	const initSchema = z.object({
		listenAddr: z.string().trim(),
		advertiseAddr: z.string().trim(),
		spec: jsonObjectText(m.swarm_cluster_init_spec_label),
		autoLockManagers: z.boolean(),
		forceNewCluster: z.boolean()
	});
	const initForm = createForm(initSchema, {
		listenAddr: '',
		advertiseAddr: '',
		spec: '{}',
		autoLockManagers: false,
		forceNewCluster: false
	});
	let initAdvancedOpen = $state(false);

	const joinSchema = z.object({
		remoteAddrs: z.string().refine((text) => parseList(text).length > 0, { error: () => m.common_required() }),
		joinToken: z
			.string()
			.trim()
			.min(1, { error: () => m.common_field_required({ field: m.swarm_cluster_join_token_placeholder() }) }),
		listenAddr: z.string().trim(),
		advertiseAddr: z.string().trim()
	});
	const joinForm = createForm(joinSchema, { remoteAddrs: '', joinToken: '', listenAddr: '', advertiseAddr: '' });

	const unlockSchema = z.object({
		key: z
			.string()
			.trim()
			.min(1, { error: () => m.swarm_cluster_unlock_key_required() })
	});
	const unlockForm = createForm(unlockSchema, { key: '' });

	const updateSchema = z.object({
		version: z
			.string()
			.trim()
			.regex(/^\d*$/, { error: () => m.non_negative_integer() }),
		// null until edited, so the editor follows the live spec.
		spec: jsonObjectText(m.swarm_cluster_spec_label).nullable(),
		rotateWorkerToken: z.boolean(),
		rotateManagerToken: z.boolean(),
		rotateManagerUnlockKey: z.boolean()
	});
	const updateForm = createForm(updateSchema, {
		version: '',
		spec: null,
		rotateWorkerToken: false,
		rotateManagerToken: false,
		rotateManagerUnlockKey: false
	});
	const liveSpec = $derived(swarmInfo?.spec ?? {});
	const liveSpecText = $derived(JSON.stringify(liveSpec, null, 2));

	let leaveForce = $state(false);

	const isLoading = $state({
		refresh: false,
		init: false,
		join: false,
		leave: false,
		unlock: false,
		rotateTokens: false,
		updateSpec: false
	});

	function loadCurrentSpec() {
		updateForm.setValue('spec', liveSpecText);
	}

	async function refresh() {
		isLoading.refresh = true;
		showManagerToken = false;
		showWorkerToken = false;
		try {
			const requests: Promise<unknown>[] = [];
			if (hasPermission('swarm:read', environmentId)) requests.push(infoQuery.refetch());
			if (hasPermission('swarm:unlock', environmentId))
				requests.push(joinTokensQuery.refetch(), unlockKeyQuery.refetch());
			await Promise.all(requests);
			await onChanged?.();
		} finally {
			isLoading.refresh = false;
		}
	}

	async function handleInit() {
		const values = initForm.validate();
		if (!values) {
			initAdvancedOpen = true;
			return;
		}

		const request: SwarmInitRequest = {
			spec: parseSpec(values.spec),
			listenAddr: values.listenAddr || undefined,
			advertiseAddr: values.advertiseAddr || undefined,
			autoLockManagers: values.autoLockManagers,
			forceNewCluster: values.forceNewCluster
		};

		isLoading.init = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(swarmService.initSwarm(request, environmentId)),
			message: m.swarm_cluster_init_failed(),
			setLoadingState: (value) => (isLoading.init = value),
			onSuccess: async () => {
				toast.success(m.swarm_cluster_init_success());
				await refresh();
			}
		});
	}

	async function handleJoin() {
		const values = joinForm.validate();
		if (!values) return;

		const request: SwarmJoinRequest = {
			remoteAddrs: parseList(values.remoteAddrs),
			joinToken: values.joinToken,
			listenAddr: values.listenAddr || undefined,
			advertiseAddr: values.advertiseAddr || undefined
		};

		isLoading.join = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(swarmService.joinSwarm(request, environmentId)),
			message: m.swarm_cluster_join_failed(),
			setLoadingState: (value) => (isLoading.join = value),
			onSuccess: async () => {
				toast.success(m.swarm_cluster_join_success());
				await refresh();
			}
		});
	}

	function handleLeave() {
		const force = leaveForce;
		openConfirmDialog({
			title: m.swarm_cluster_leave_action(),
			message: force ? m.leave_swarm_force_confirm_message() : m.leave_swarm_confirm_message(),
			confirm: {
				label: m.swarm_cluster_leave_action(),
				destructive: true,
				button: 'confirm',
				action: async () => {
					isLoading.leave = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(swarmService.leaveSwarm({ force }, environmentId)),
						message: m.swarm_cluster_leave_failed(),
						setLoadingState: (value) => (isLoading.leave = value),
						onSuccess: async () => {
							toast.success(m.swarm_cluster_leave_success());
							securityDialogOpen = false;
							await refresh();
						}
					});
				}
			}
		});
	}

	async function handleUnlock() {
		const values = unlockForm.validate();
		if (!values) return;

		isLoading.unlock = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(swarmService.unlockSwarm(values, environmentId)),
			message: m.swarm_cluster_unlock_failed(),
			setLoadingState: (value) => (isLoading.unlock = value),
			onSuccess: async () => {
				toast.success(m.swarm_cluster_unlock_success());
				unlockForm.reset();
				securityDialogOpen = false;
				await refresh();
			}
		});
	}

	function handleRotateTokens() {
		openConfirmDialog({
			title: m.swarm_cluster_rotate_tokens(),
			message: m.rotate_join_tokens_confirm_message(),
			confirm: {
				label: m.swarm_cluster_rotate_tokens(),
				destructive: true,
				button: 'confirm',
				action: async () => {
					isLoading.rotateTokens = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(
							swarmService.rotateSwarmJoinTokens(
								{
									rotateManagerToken: true,
									rotateWorkerToken: true
								},
								environmentId
							)
						),
						message: m.swarm_cluster_rotate_tokens_failed(),
						setLoadingState: (value) => (isLoading.rotateTokens = value),
						onSuccess: async () => {
							toast.success(m.swarm_cluster_rotate_tokens_success());
							await refresh();
						}
					});
				}
			}
		});
	}

	async function handleUpdateSpec() {
		const values = updateForm.validate();
		if (!values) return;

		const request: SwarmUpdateRequest = {
			// The backend uses the current version when none is sent.
			version: Number(values.version) || undefined,
			spec: values.spec === null ? liveSpec : parseSpec(values.spec),
			rotateWorkerToken: values.rotateWorkerToken,
			rotateManagerToken: values.rotateManagerToken,
			rotateManagerUnlockKey: values.rotateManagerUnlockKey
		};

		isLoading.updateSpec = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(swarmService.updateSwarmSpec(request, environmentId)),
			message: m.swarm_cluster_update_spec_failed(),
			setLoadingState: (value) => (isLoading.updateSpec = value),
			onSuccess: async () => {
				toast.success(m.swarm_cluster_update_spec_success());
				await refresh();
			}
		});
	}
</script>

{#snippet fieldError(error: string | null)}
	{#if error}
		<p class="mt-1 text-xs font-medium text-destructive">{error}</p>
	{/if}
{/snippet}

{#snippet unlockAndLeave()}
	<div class="space-y-3">
		{#if unlockKey}
			<div
				class="flex items-center justify-between gap-3 rounded-lg border border-border/60 bg-muted/15 px-3 py-2 text-sm"
			>
				<span class="text-muted-foreground">{m.swarm_cluster_stat_unlock_key()}</span>
				<CopyButton text={unlockKey} />
			</div>
		{/if}
		<div>
			<Input
				placeholder={m.swarm_cluster_unlock_key_placeholder()}
				bind:value={unlockForm.inputs.key.value}
				aria-invalid={!!unlockForm.inputs.key.error}
				mono
				size="sm"
			/>
			{@render fieldError(unlockForm.inputs.key.error)}
		</div>
		<div class="flex items-center gap-2">
			<ArcaneButton
				action="save"
				customLabel={m.swarm_cluster_unlock_action()}
				onclick={handleUnlock}
				disabled={!hasPermission('swarm:unlock', environmentId) || isLoading.unlock}
				loading={isLoading.unlock}
			/>
		</div>
	</div>

	<div class="space-y-3 border-t pt-4">
		<label class="flex items-center gap-2 text-sm">
			<Switch bind:checked={leaveForce} />
			{m.swarm_cluster_force_leave()}
		</label>
		<ArcaneButton
			action="remove"
			customLabel={m.swarm_cluster_leave_action()}
			onclick={handleLeave}
			disabled={!hasPermission('swarm:leave', environmentId) || isLoading.leave}
			loading={isLoading.leave}
		/>
	</div>
{/snippet}

<div class="space-y-6">
	<div class="flex justify-end">
		<ArcaneButton
			action="refresh"
			customLabel={m.common_refresh()}
			onclick={refresh}
			loading={isLoading.refresh}
			disabled={isLoading.refresh}
		/>
	</div>
	<div class="space-y-6 pb-6">
		{#if locked}
			<Card.Root>
				<Card.Header icon={LockIcon} iconVariant="amber">
					<div class="min-w-0">
						<Card.Title>{m.swarm_cluster_locked_title()}</Card.Title>
						<Card.Description class="mt-1">{m.swarm_cluster_locked_description()}</Card.Description>
					</div>
				</Card.Header>
				<Card.Content>
					<div class="space-y-6">
						{@render unlockAndLeave()}
					</div>
				</Card.Content>
			</Card.Root>
		{:else if isSwarmInitialized}
			<div class="grid gap-6 xl:grid-cols-2">
				<Card.Root>
					<Card.Header>
						<Card.Title>{m.swarm_cluster_status_title()}</Card.Title>
						<Card.Description>{m.swarm_cluster_status_subtitle()}</Card.Description>
						<Card.Action>
							<ArcaneButton
								action="inspect"
								customLabel={m.common_actions()}
								onclick={() => (securityDialogOpen = true)}
								disabled={!hasPermission('swarm:unlock', environmentId)}
							/>
						</Card.Action>
					</Card.Header>
					<Card.Content>
						<div class="divide-y divide-border/60 text-sm">
							<div class="grid gap-1 py-3 sm:grid-cols-aside-35 sm:gap-4">
								<span class="text-muted-foreground">{m.swarm_cluster_id_label()}</span>
								<span class="font-mono break-all sm:text-right">
									{swarmInfo?.id ?? m.swarm_cluster_not_initialized()}
								</span>
							</div>
							<div class="grid gap-1 py-3 sm:grid-cols-aside-35 sm:gap-4">
								<span class="text-muted-foreground">{m.common_created()}</span>
								<span class="sm:text-right">{swarmInfo?.createdAt ?? m.common_na()}</span>
							</div>
							<div class="grid gap-1 pt-3 sm:grid-cols-aside-35 sm:gap-4">
								<span class="text-muted-foreground">{m.common_updated()}</span>
								<span class="sm:text-right">{swarmInfo?.updatedAt ?? m.common_na()}</span>
							</div>
						</div>
					</Card.Content>
				</Card.Root>

				<Card.Root>
					<Card.Header>
						<Card.Title>{m.swarm_cluster_join_tokens_title()}</Card.Title>
						<Card.Description>{m.swarm_cluster_join_tokens_subtitle()}</Card.Description>
						<Card.Action>
							<ArcaneButton
								action="restart"
								customLabel={m.swarm_cluster_rotate_tokens()}
								onclick={handleRotateTokens}
								disabled={
									!hasPermission('swarm:unlock', environmentId) || !isSwarmInitialized || isLoading.rotateTokens
								}
								loading={isLoading.rotateTokens}
							/>
						</Card.Action>
					</Card.Header>
					<Card.Content>
						<div class="flex flex-col gap-4">
							<div class="space-y-2">
								<div class="text-xs font-medium text-muted-foreground">{m.manager()}</div>
								<div class="flex items-center gap-2">
									<InputGroup.Root class="flex-1">
										<InputGroup.Input
											type={showManagerToken ? 'text' : 'password'}
											value={joinTokens?.manager ?? ''}
											readonly
											mono
											size="sm"
										/>
										<InputGroup.Addon align="inline-end">
											<InputGroup.Button
												type="button"
												size="icon-xs"
												onclick={() => (showManagerToken = !showManagerToken)}
												disabled={!joinTokens?.manager}
												aria-label={showManagerToken ? m.common_hide() : m.common_show()}
											>
												{#if showManagerToken}
													<EyeOffIcon />
												{:else}
													<EyeOnIcon />
												{/if}
											</InputGroup.Button>
										</InputGroup.Addon>
									</InputGroup.Root>
									{#if joinTokens?.manager}
										<CopyButton text={joinTokens.manager} />
									{/if}
								</div>
							</div>
							<div class="space-y-2">
								<div class="text-xs font-medium text-muted-foreground">{m.worker()}</div>
								<div class="flex items-center gap-2">
									<InputGroup.Root class="flex-1">
										<InputGroup.Input
											type={showWorkerToken ? 'text' : 'password'}
											value={joinTokens?.worker ?? ''}
											readonly
											mono
											size="sm"
										/>
										<InputGroup.Addon align="inline-end">
											<InputGroup.Button
												type="button"
												size="icon-xs"
												onclick={() => (showWorkerToken = !showWorkerToken)}
												disabled={!joinTokens?.worker}
												aria-label={showWorkerToken ? m.common_hide() : m.common_show()}
											>
												{#if showWorkerToken}
													<EyeOffIcon />
												{:else}
													<EyeOnIcon />
												{/if}
											</InputGroup.Button>
										</InputGroup.Addon>
									</InputGroup.Root>
									{#if joinTokens?.worker}
										<CopyButton text={joinTokens.worker} />
									{/if}
								</div>
							</div>
						</div>
					</Card.Content>
				</Card.Root>
			</div>

			<Card.Root>
				<Card.Header>
					<Card.Title>{m.swarm_cluster_update_spec_title()}</Card.Title>
					<Card.Description>{m.swarm_cluster_update_spec_subtitle()}</Card.Description>
				</Card.Header>
				<Card.Content>
					<div class="flex flex-col gap-4">
						<div class="flex flex-wrap items-center gap-4">
							<label class="flex items-center gap-2 text-sm whitespace-nowrap">
								<Switch id="rotate-worker-token" bind:checked={updateForm.inputs.rotateWorkerToken.value} />
								<span>{m.swarm_cluster_rotate_worker_token()}</span>
							</label>
							<label class="flex items-center gap-2 text-sm whitespace-nowrap">
								<Switch id="rotate-manager-token" bind:checked={updateForm.inputs.rotateManagerToken.value} />
								<span>{m.swarm_cluster_rotate_manager_token()}</span>
							</label>
							<label class="flex items-center gap-2 text-sm whitespace-nowrap">
								<Switch id="rotate-unlock-key" bind:checked={updateForm.inputs.rotateManagerUnlockKey.value} />
								<span>{m.swarm_cluster_rotate_unlock_key()}</span>
							</label>
							<ArcaneButton
								action="inspect"
								customLabel={m.swarm_cluster_load_current_spec()}
								onclick={loadCurrentSpec}
							/>
						</div>
						<div>
							<Input
								placeholder={m.swarm_cluster_version_placeholder()}
								bind:value={updateForm.inputs.version.value}
								aria-invalid={!!updateForm.inputs.version.error}
								class="max-w-sm"
							/>
							{@render fieldError(updateForm.inputs.version.error)}
						</div>
						<div>
							<Textarea
								rows={22}
								placeholder={m.swarm_cluster_spec_placeholder()}
								bind:value={
									() => updateForm.inputs.spec.value ?? liveSpecText, (value) => updateForm.setValue('spec', value)
								}
								aria-invalid={!!updateForm.inputs.spec.error}
								mono
								size="sm"
								class="min-h-136"
							/>
							{@render fieldError(updateForm.inputs.spec.error)}
						</div>
						<div class="flex justify-end border-t pt-4">
							<ArcaneButton
								action="save"
								customLabel={m.swarm_cluster_update_spec_action()}
								onclick={handleUpdateSpec}
								disabled={!hasPermission('swarm:update', environmentId) || isLoading.updateSpec}
								loading={isLoading.updateSpec}
							/>
						</div>
					</div>
				</Card.Content>
			</Card.Root>
		{:else}
			<div class="mx-auto w-full max-w-5xl space-y-5 pt-2">
				<div class="rounded-xl border border-border/60 bg-muted/20 px-5 py-4 sm:px-6">
					<p class="font-medium">{m.swarm_cluster_setup_title()}</p>
					<p class="mt-1 max-w-3xl text-sm leading-relaxed text-muted-foreground">
						{m.swarm_cluster_setup_description()}
					</p>
				</div>

				<div class="grid items-stretch gap-5 lg:grid-cols-2">
					<Card.Root class="flex h-full flex-col">
						<Card.Header icon={SettingsIcon} iconVariant="primary">
							<div class="min-w-0">
								<Card.Title>{m.swarm_cluster_initialize_title()}</Card.Title>
								<Card.Description class="mt-1">{m.swarm_cluster_initialize_description()}</Card.Description>
							</div>
						</Card.Header>
						<Card.Content class="flex-1">
							<div class="flex flex-1 flex-col gap-5">
								<p class="text-sm leading-relaxed text-muted-foreground">{m.swarm_cluster_initialize_hint()}</p>

								<details bind:open={initAdvancedOpen} class="rounded-lg border border-border/60 bg-muted/15">
									<summary class="cursor-pointer px-4 py-3 text-sm font-medium select-none">
										{m.swarm_cluster_advanced_settings()}
									</summary>
									<div class="space-y-4 border-t px-4 py-4">
										<div class="grid gap-3 sm:grid-cols-2">
											<Input
												placeholder={m.swarm_cluster_listen_addr_placeholder()}
												bind:value={initForm.inputs.listenAddr.value}
											/>
											<Input
												placeholder={m.swarm_cluster_advertise_addr_placeholder()}
												bind:value={initForm.inputs.advertiseAddr.value}
											/>
										</div>
										<div>
											<Textarea
												rows={5}
												placeholder={m.swarm_cluster_spec_placeholder()}
												bind:value={initForm.inputs.spec.value}
												aria-invalid={!!initForm.inputs.spec.error}
												mono
												size="sm"
											/>
											{@render fieldError(initForm.inputs.spec.error)}
										</div>
										<div class="grid gap-3 sm:grid-cols-2">
											<label class="flex items-center gap-2 text-sm">
												<Switch bind:checked={initForm.inputs.autoLockManagers.value} />
												{m.swarm_cluster_auto_lock_managers()}
											</label>
											<label class="flex items-center gap-2 text-sm">
												<Switch bind:checked={initForm.inputs.forceNewCluster.value} />
												{m.swarm_cluster_force_new_cluster()}
											</label>
										</div>
									</div>
								</details>

								<div class="mt-auto border-t pt-5">
									<ArcaneButton
										action="create"
										customLabel={m.swarm_cluster_initialize_action()}
										onclick={handleInit}
										disabled={!hasPermission('swarm:init', environmentId) || isLoading.init}
										loading={isLoading.init}
									/>
								</div>
							</div>
						</Card.Content>
					</Card.Root>

					<Card.Root class="flex h-full flex-col">
						<Card.Header icon={UsersIcon} iconVariant="emerald">
							<div class="min-w-0">
								<Card.Title>{m.swarm_cluster_join_title()}</Card.Title>
								<Card.Description class="mt-1">{m.swarm_cluster_join_description()}</Card.Description>
							</div>
						</Card.Header>
						<Card.Content class="flex-1">
							<div class="flex flex-1 flex-col gap-4">
								<label class="space-y-2">
									<span class="text-sm font-medium">{m.swarm_cluster_manager_addresses_label()}</span>
									<Input
										placeholder={m.swarm_cluster_join_remote_addrs_placeholder()}
										bind:value={joinForm.inputs.remoteAddrs.value}
										aria-invalid={!!joinForm.inputs.remoteAddrs.error}
									/>
									{@render fieldError(joinForm.inputs.remoteAddrs.error)}
								</label>
								<label class="space-y-2">
									<span class="text-sm font-medium">{m.swarm_cluster_join_token_placeholder()}</span>
									<Input
										placeholder={m.swarm_cluster_join_token_placeholder()}
										bind:value={joinForm.inputs.joinToken.value}
										aria-invalid={!!joinForm.inputs.joinToken.error}
										mono
										size="sm"
									/>
									{@render fieldError(joinForm.inputs.joinToken.error)}
								</label>

								<details class="rounded-lg border border-border/60 bg-muted/15">
									<summary class="cursor-pointer px-4 py-3 text-sm font-medium select-none">
										{m.swarm_cluster_advanced_settings()}
									</summary>
									<div class="grid gap-3 border-t px-4 py-4 sm:grid-cols-2">
										<Input
											placeholder={m.swarm_cluster_listen_addr_placeholder()}
											bind:value={joinForm.inputs.listenAddr.value}
										/>
										<Input
											placeholder={m.swarm_cluster_advertise_addr_placeholder()}
											bind:value={joinForm.inputs.advertiseAddr.value}
										/>
									</div>
								</details>

								<div class="mt-auto border-t pt-5">
									<ArcaneButton
										action="create"
										customLabel={m.swarm_cluster_join_action()}
										onclick={handleJoin}
										disabled={!hasPermission('swarm:join', environmentId) || isLoading.join}
										loading={isLoading.join}
									/>
								</div>
							</div>
						</Card.Content>
					</Card.Root>
				</div>
			</div>
		{/if}
	</div>

	<ResponsiveDialog
		bind:open={securityDialogOpen}
		title={m.swarm_cluster_unlock_leave_title()}
		description={m.swarm_cluster_unlock_leave_subtitle()}
		contentClass="sm:max-w-lg"
	>
		<div class="space-y-6 py-4">
			{@render unlockAndLeave()}
		</div>
	</ResponsiveDialog>
</div>
