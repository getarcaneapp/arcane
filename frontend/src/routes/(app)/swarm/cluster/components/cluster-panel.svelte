<script lang="ts">
	import type { SwarmInitRequest, SwarmJoinRequest, SwarmUpdateRequest } from '@getarcaneapp/types';
	import * as Accordion from '@getarcaneapp/ui/accordion';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { CopyButton } from '@getarcaneapp/ui/copy-button';
	import * as InputGroup from '@getarcaneapp/ui/input-group';
	import { Label } from '@getarcaneapp/ui/label';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';
	import { Separator } from '@getarcaneapp/ui/separator';
	import * as Tabs from '@getarcaneapp/ui/tabs';
	import { Textarea } from '@getarcaneapp/ui/textarea';
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import type { Snippet } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import SwitchWithLabel from '#lib/components/form/labeled-switch.svelte';
	import TextInputWithLabel from '#lib/components/form/text-input-with-label.svelte';
	import { EyeOffIcon, EyeOnIcon, UnlockIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { swarmInfoQuery, swarmJoinTokensQuery, swarmUnlockKeyQuery } from '#lib/query/swarm.js';
	import { swarmService } from '#lib/services/swarm-service.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { parseList } from '#lib/utils/form-parsers.js';
	import { formatOptionalDateTime } from '#lib/utils/formatting.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		environmentId,
		locked,
		onChanged
	}: { environmentId: string; locked: boolean; onChanged?: () => void | Promise<void> } = $props();

	const queryClient = useQueryClient();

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
	const revealed = $state({ manager: false, worker: false, unlockKey: false });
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
	let initSection = $state('');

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
		Object.assign(revealed, { manager: false, worker: false, unlockKey: false });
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
			initSection = 'advanced';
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

	function handleLeave(force: boolean) {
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
							for (const queryKey of [
								queryKeys.swarm.info(environmentId),
								queryKeys.swarm.joinTokens(environmentId),
								queryKeys.swarm.unlockKey(environmentId)
							]) {
								void queryClient.resetQueries({ queryKey });
							}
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
		<p class="text-xs font-medium text-destructive">{error}</p>
	{/if}
{/snippet}

{#snippet sectionHeading(title: string, description: string, actions?: Snippet)}
	<div class="flex flex-wrap items-start justify-between gap-3">
		<div class="min-w-0 flex-1 basis-60">
			<h3 class="text-sm font-medium">{title}</h3>
			<p class="text-xs text-muted-foreground">{description}</p>
		</div>
		{#if actions}
			<div class="flex flex-wrap gap-2">{@render actions()}</div>
		{/if}
	</div>
{/snippet}

{#snippet refreshButton()}
	<ArcaneButton
		action="refresh"
		customLabel={m.common_refresh()}
		onclick={refresh}
		loading={isLoading.refresh}
		disabled={isLoading.refresh}
	/>
{/snippet}

{#snippet secretField(name: keyof typeof revealed, label: string, value: string)}
	<div class="grid gap-2.5">
		<Label for="swarm-secret-{name}">{label}</Label>
		<div class="flex items-center gap-2">
			<InputGroup.Root class="flex-1">
				<InputGroup.Input
					id="swarm-secret-{name}"
					type={revealed[name] ? 'text' : 'password'}
					{value}
					readonly
					mono
					size="sm"
				/>
				<InputGroup.Addon align="inline-end">
					<InputGroup.Button
						type="button"
						size="icon-xs"
						onclick={() => (revealed[name] = !revealed[name])}
						disabled={!value}
						aria-label={revealed[name] ? m.common_hide() : m.common_show()}
					>
						{#if revealed[name]}
							<EyeOffIcon />
						{:else}
							<EyeOnIcon />
						{/if}
					</InputGroup.Button>
				</InputGroup.Addon>
			</InputGroup.Root>
			{#if value}
				<CopyButton text={value} />
			{/if}
		</div>
	</div>
{/snippet}

{#snippet unlockFields()}
	<form novalidate onsubmit={preventDefault(handleUnlock)} class="grid gap-4">
		<TextInputWithLabel
			id="swarm-unlock-key"
			label={m.swarm_cluster_unlock_key_placeholder()}
			bind:value={unlockForm.inputs.key.value}
			error={unlockForm.inputs.key.error}
			mono
		/>
		<ArcaneButton
			action="save"
			type="submit"
			icon={UnlockIcon}
			class="w-fit"
			customLabel={m.swarm_cluster_unlock_action()}
			disabled={!hasPermission('swarm:unlock', environmentId) || isLoading.unlock}
			loading={isLoading.unlock}
		/>
	</form>
{/snippet}

{#snippet statusActions()}
	{@render refreshButton()}
	<ArcaneButton
		action="inspect"
		customLabel={m.common_actions()}
		onclick={() => (securityDialogOpen = true)}
		disabled={!hasPermission('swarm:unlock', environmentId)}
	/>
{/snippet}

{#snippet tokenActions()}
	<ArcaneButton
		action="restart"
		customLabel={m.swarm_cluster_rotate_tokens()}
		onclick={handleRotateTokens}
		disabled={!hasPermission('swarm:unlock', environmentId) || isLoading.rotateTokens}
		loading={isLoading.rotateTokens}
	/>
{/snippet}

<div class="grid gap-6">
	{#if locked}
		{@render sectionHeading(m.swarm_cluster_locked_title(), m.swarm_cluster_locked_description(), refreshButton)}
		{@render unlockFields()}

		<Separator />

		{@render sectionHeading(m.swarm_cluster_leave_action(), m.swarm_cluster_locked_leave_description())}
		<ArcaneButton
			action="remove"
			class="w-fit"
			customLabel={m.swarm_cluster_force_leave()}
			onclick={() => handleLeave(true)}
			disabled={!hasPermission('swarm:leave', environmentId) || isLoading.leave}
			loading={isLoading.leave}
		/>
	{:else if isSwarmInitialized}
		{@render sectionHeading(m.swarm_cluster_status_title(), m.swarm_cluster_status_subtitle(), statusActions)}
		<dl class="grid gap-x-4 gap-y-1 text-sm sm:grid-cols-aside-35 sm:gap-y-3">
			<dt class="text-muted-foreground">{m.swarm_cluster_id_label()}</dt>
			<dd class="mb-2 font-mono break-all sm:mb-0">{swarmInfo?.id}</dd>
			<dt class="text-muted-foreground">{m.common_created()}</dt>
			<dd class="mb-2 break-all sm:mb-0">{formatOptionalDateTime(swarmInfo?.createdAt, m.common_na())}</dd>
			<dt class="text-muted-foreground">{m.common_updated()}</dt>
			<dd class="break-all">{formatOptionalDateTime(swarmInfo?.updatedAt, m.common_na())}</dd>
		</dl>

		<Separator />

		{@render sectionHeading(m.swarm_cluster_join_tokens_title(), m.swarm_cluster_join_tokens_subtitle(), tokenActions)}
		<div class="grid gap-4">
			{@render secretField('manager', m.manager(), joinTokens?.manager ?? '')}
			{@render secretField('worker', m.worker(), joinTokens?.worker ?? '')}
		</div>

		<Separator />

		{@render sectionHeading(m.swarm_cluster_update_spec_title(), m.swarm_cluster_update_spec_subtitle())}
		<div class="grid gap-4">
			<SwitchWithLabel
				id="rotate-worker-token"
				label={m.swarm_cluster_rotate_worker_token()}
				bind:checked={updateForm.inputs.rotateWorkerToken.value}
			/>
			<SwitchWithLabel
				id="rotate-manager-token"
				label={m.swarm_cluster_rotate_manager_token()}
				bind:checked={updateForm.inputs.rotateManagerToken.value}
			/>
			<SwitchWithLabel
				id="rotate-unlock-key"
				label={m.swarm_cluster_rotate_unlock_key()}
				bind:checked={updateForm.inputs.rotateManagerUnlockKey.value}
			/>
			<ArcaneButton
				action="inspect"
				class="w-fit"
				customLabel={m.swarm_cluster_load_current_spec()}
				onclick={loadCurrentSpec}
			/>
			<TextInputWithLabel
				id="swarm-spec-version"
				label={m.swarm_cluster_version_placeholder()}
				bind:value={updateForm.inputs.version.value}
				error={updateForm.inputs.version.error}
			/>
			<div class="grid gap-2.5">
				<Label for="swarm-spec">{m.swarm_cluster_spec_label()}</Label>
				<Textarea
					id="swarm-spec"
					rows={22}
					placeholder={m.swarm_cluster_spec_placeholder()}
					bind:value={() => updateForm.inputs.spec.value ?? liveSpecText, (value) => updateForm.setValue('spec', value)}
					aria-invalid={!!updateForm.inputs.spec.error}
					mono
					size="sm"
					class="min-h-136"
				/>
				{@render fieldError(updateForm.inputs.spec.error)}
			</div>
			<ArcaneButton
				action="save"
				class="w-fit"
				customLabel={m.swarm_cluster_update_spec_action()}
				onclick={handleUpdateSpec}
				disabled={!hasPermission('swarm:update', environmentId) || isLoading.updateSpec}
				loading={isLoading.updateSpec}
			/>
		</div>
	{:else}
		{@render sectionHeading(m.swarm_cluster_setup_title(), m.swarm_cluster_setup_description(), refreshButton)}
		<Tabs.Root value="initialize">
			<Tabs.List class="w-full sm:w-fit" aria-label={m.swarm_cluster_setup_title()}>
				<Tabs.Trigger value="initialize" class="flex-1 sm:flex-none">{m.swarm_cluster_initialize_title()}</Tabs.Trigger>
				<Tabs.Trigger value="join" class="flex-1 sm:flex-none">{m.swarm_cluster_join_title()}</Tabs.Trigger>
			</Tabs.List>

			<Tabs.Content value="initialize" class="mt-4">
				<div class="grid gap-4">
					<div class="space-y-1 text-sm text-muted-foreground">
						<p>{m.swarm_cluster_initialize_description()}</p>
						<p>{m.swarm_cluster_initialize_hint()}</p>
					</div>
					<Accordion.Root type="single" bind:value={initSection}>
						<Accordion.Item value="advanced">
							<Accordion.Trigger>{m.swarm_cluster_advanced_settings()}</Accordion.Trigger>
							<Accordion.Content>
								<div class="space-y-4 pt-4">
									<TextInputWithLabel
										id="swarm-init-listen-addr"
										label={m.swarm_cluster_listen_addr_placeholder()}
										bind:value={initForm.inputs.listenAddr.value}
									/>
									<TextInputWithLabel
										id="swarm-init-advertise-addr"
										label={m.swarm_cluster_advertise_addr_placeholder()}
										bind:value={initForm.inputs.advertiseAddr.value}
									/>
									<div class="grid gap-2.5">
										<Label for="swarm-init-spec">{m.swarm_cluster_init_spec_label()}</Label>
										<Textarea
											id="swarm-init-spec"
											rows={5}
											placeholder={m.swarm_cluster_spec_placeholder()}
											bind:value={initForm.inputs.spec.value}
											aria-invalid={!!initForm.inputs.spec.error}
											mono
											size="sm"
										/>
										{@render fieldError(initForm.inputs.spec.error)}
									</div>
									<SwitchWithLabel
										id="swarm-init-auto-lock"
										label={m.swarm_cluster_auto_lock_managers()}
										bind:checked={initForm.inputs.autoLockManagers.value}
									/>
									<SwitchWithLabel
										id="swarm-init-force-new"
										label={m.swarm_cluster_force_new_cluster()}
										bind:checked={initForm.inputs.forceNewCluster.value}
									/>
								</div>
							</Accordion.Content>
						</Accordion.Item>
					</Accordion.Root>
					<ArcaneButton
						action="create"
						class="w-fit"
						customLabel={m.swarm_cluster_initialize_action()}
						onclick={handleInit}
						disabled={!hasPermission('swarm:init', environmentId) || isLoading.init}
						loading={isLoading.init}
					/>
				</div>
			</Tabs.Content>

			<Tabs.Content value="join" class="mt-4">
				<div class="grid gap-4">
					<p class="text-sm text-muted-foreground">{m.swarm_cluster_join_description()}</p>
					<TextInputWithLabel
						id="swarm-join-remote-addrs"
						label={m.swarm_cluster_manager_addresses_label()}
						placeholder={m.swarm_cluster_join_remote_addrs_placeholder()}
						bind:value={joinForm.inputs.remoteAddrs.value}
						error={joinForm.inputs.remoteAddrs.error}
					/>
					<TextInputWithLabel
						id="swarm-join-token"
						label={m.swarm_cluster_join_token_placeholder()}
						bind:value={joinForm.inputs.joinToken.value}
						error={joinForm.inputs.joinToken.error}
						mono
					/>
					<Accordion.Root type="single">
						<Accordion.Item value="advanced">
							<Accordion.Trigger>{m.swarm_cluster_advanced_settings()}</Accordion.Trigger>
							<Accordion.Content>
								<div class="space-y-4 pt-4">
									<TextInputWithLabel
										id="swarm-join-listen-addr"
										label={m.swarm_cluster_listen_addr_placeholder()}
										bind:value={joinForm.inputs.listenAddr.value}
									/>
									<TextInputWithLabel
										id="swarm-join-advertise-addr"
										label={m.swarm_cluster_advertise_addr_placeholder()}
										bind:value={joinForm.inputs.advertiseAddr.value}
									/>
								</div>
							</Accordion.Content>
						</Accordion.Item>
					</Accordion.Root>
					<ArcaneButton
						action="create"
						class="w-fit"
						customLabel={m.swarm_cluster_join_action()}
						onclick={handleJoin}
						disabled={!hasPermission('swarm:join', environmentId) || isLoading.join}
						loading={isLoading.join}
					/>
				</div>
			</Tabs.Content>
		</Tabs.Root>
	{/if}
</div>

<ResponsiveDialog
	bind:open={securityDialogOpen}
	title={m.swarm_cluster_unlock_leave_title()}
	description={m.swarm_cluster_unlock_leave_subtitle()}
	contentClass="sm:max-w-lg"
>
	<div class="grid gap-4 py-4">
		{#if unlockKey}
			{@render secretField('unlockKey', m.swarm_cluster_current_unlock_key(), unlockKey)}
		{/if}
		{@render unlockFields()}

		<Separator />

		<SwitchWithLabel id="swarm-force-leave" label={m.swarm_cluster_force_leave()} bind:checked={leaveForce} />
		<ArcaneButton
			action="remove"
			class="w-fit"
			customLabel={m.swarm_cluster_leave_action()}
			onclick={() => handleLeave(leaveForce)}
			disabled={!hasPermission('swarm:leave', environmentId) || isLoading.leave}
			loading={isLoading.leave}
		/>
	</div>
</ResponsiveDialog>
