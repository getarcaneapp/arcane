<script lang="ts">
	import { page } from '$app/state';
	import type { ManagerDatabaseRequest, ManagersOverview } from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as ResponsiveDialog from '@getarcaneapp/ui/responsive-dialog';
	import { Spinner } from '@getarcaneapp/ui/spinner';
	import { createMutation, useQueryClient } from '@tanstack/svelte-query';
	import { untrack } from 'svelte';
	import { z } from 'zod/v4';

	import AgentCommandBlock from '#lib/components/agent-command-block.svelte';
	import FormInput from '#lib/components/form/form-input.svelte';
	import { AlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { managersQuery } from '#lib/query/managers.js';
	import { managerService } from '#lib/services/manager-service.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';

	let { open = $bindable(), overview }: { open: boolean; overview: ManagersOverview } = $props();

	const queryClient = useQueryClient();
	const isSqlite = $derived(overview.database === 'sqlite');
	const form = createForm(
		z.object({
			databaseUrl: z
				.string()
				.trim()
				.refine((value) => !isSqlite || value !== '', m.manager_database_url_required()),
			url: z.url({ protocol: /^https?$/, error: m.manager_address_invalid() })
		}),
		{ databaseUrl: '', url: page.url.origin }
	);
	let inputs = $derived(form.inputs);

	const tokenMutation = createMutation(() => ({
		mutationFn: () => managerService.createToken()
	}));

	const setupMutation = createMutation(() => ({
		mutationFn: async (request: ManagerDatabaseRequest) => {
			await managerService.prepare(request);
			await queryClient.fetchQuery({
				...managersQuery(),
				staleTime: 0,
				queryFn: async () => {
					const current = await managerService.getOverview();
					if (current.managers.length === 0) throw new Error(m.manager_setup_failed());
					return current;
				},
				retry: 90,
				retryDelay: 1000
			});
		},
		onSuccess: () => tokenMutation.mutate()
	}));

	if (untrack(() => overview.managers.length) > 0) tokenMutation.mutate();

	const failure = $derived(setupMutation.error ?? tokenMutation.error);

	function handleSubmit() {
		const data = form.validate();
		if (data) setupMutation.mutate(data);
	}
</script>

<ResponsiveDialog.Root
	bind:open
	variant="sheet"
	title={m.common_add_button({ resource: m.manager() })}
	contentClass="sm:max-w-2xl"
>
	<div class="space-y-6 px-6 py-6">
		{#if failure}
			<Alert.Root variant="destructive" size="sm" icon={AlertIcon} description={extractApiErrorMessage(failure)} />
		{/if}

		{#if tokenMutation.data}
			<div class="space-y-4">
				<p class="text-sm text-muted-foreground">{m.manager_join_help()}</p>
				<AgentCommandBlock
					dockerRunLabel={m.docker_run_command()}
					dockerRun={tokenMutation.data.dockerRun}
					dockerComposeLabel={m.common_docker_compose()}
					dockerCompose={tokenMutation.data.dockerCompose}
				/>
				<ArcaneButton action="base" class="w-full" onclick={() => (open = false)} customLabel={m.common_done()} />
			</div>
		{:else if setupMutation.isPending || tokenMutation.isPending}
			<div class="flex flex-col items-center gap-3 py-8 text-sm text-muted-foreground">
				<Spinner class="size-6" />
				{#if setupMutation.isPending}
					{m.manager_moving()}
				{/if}
			</div>
		{:else if overview.managers.length > 0}
			<ArcaneButton
				action="base"
				class="w-full"
				onclick={() => tokenMutation.mutate()}
				customLabel={m.common_retry()}
			/>
		{:else}
			<form onsubmit={preventDefault(handleSubmit)} class="space-y-4">
				{#if isSqlite}
					<FormInput
						label={m.manager_database_url()}
						helpText={m.manager_database_url_help()}
						placeholder="postgres://arcane:password@10.0.0.5:5432/arcane"
						bind:input={inputs.databaseUrl}
					/>
				{/if}
				<FormInput
					label={m.manager_address()}
					helpText={m.manager_address_help()}
					placeholder="http://10.0.0.1:3552"
					bind:input={inputs.url}
				/>
				<ArcaneButton action="confirm" type="submit" class="w-full" customLabel={m.common_continue()} />
			</form>
		{/if}
	</div>
</ResponsiveDialog.Root>
