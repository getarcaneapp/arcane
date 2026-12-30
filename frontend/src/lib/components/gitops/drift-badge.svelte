<script lang="ts">
	import type { GitOpsSync } from '@getarcaneapp/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Badge } from '@getarcaneapp/ui/badge';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import { confirmProjectRedeploy } from '#lib/components/deploy-split-button/confirm-redeploy.js';
	import { m } from '#lib/paraglide/messages.js';
	import { projectDetailQuery } from '#lib/query/projects.js';
	import { gitOpsSyncService } from '#lib/services/gitops-sync-service.js';
	import { projectService } from '#lib/services/project-service.js';
	import { deployOptionsStore } from '#lib/stores/deploy-options.store.svelte.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { formatDateTimeShort } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let {
		sync,
		onSync,
		onRefresh
	}: {
		sync: GitOpsSync;
		onSync?: () => Promise<void>;
		onRefresh: () => Promise<void>;
	} = $props();

	const queryClient = useQueryClient();
	let open = $state(false);
	let checking = $state(false);
	let loadingProject = $state(false);
	let drift = $derived(sync.drift);
	const status = $derived(drift?.status ?? 'unknown');
	const labels = $derived({
		unknown: m.common_unknown(),
		in_sync: m.in_sync(),
		configuration: m.configuration_drift(),
		runtime: m.runtime_drift(),
		both: m.both()
	});
	const variants = {
		unknown: 'gray',
		in_sync: 'green',
		configuration: 'amber',
		runtime: 'amber',
		both: 'red'
	} as const;

	async function check() {
		checking = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(gitOpsSyncService.checkDrift(sync.environmentId, sync.id)),
			message: m.drift_check_failed(),
			setLoadingState: (value) => (checking = value),
			onSuccess: async (data) => {
				drift = data.drift;
				await onRefresh();
			}
		});
	}

	async function redeploy() {
		const { projectId, environmentId } = sync;
		if (!projectId) return;
		const name = sync.projectName || sync.name;
		loadingProject = true;
		const project = await tryCatch(
			queryClient.fetchQuery({ ...projectDetailQuery(environmentId, projectId), staleTime: 0, retry: false })
		);
		loadingProject = false;
		if (!open) return;
		open = false;
		confirmProjectRedeploy(name, project.data ?? undefined, async (pullPolicy) => {
			const options = { ...deployOptionsStore.takeRequestOptions(), pullPolicy };
			await handleApiResultWithCallbacks({
				result: await tryCatch(projectService.deployProject(projectId, 'redeploy', options, environmentId)),
				message: m.redeploy_project_failed(),
				onSuccess: async () => {
					toast.success(m.compose_redeploy_success());
					await onRefresh();
				}
			});
		});
	}
</script>

<button type="button" class="rounded-full hover:underline" aria-haspopup="dialog" onclick={() => (open = true)}>
	<Badge variant={variants[status]}>{labels[status]}</Badge>
</button>

{#if open}
	<ResponsiveDialog bind:open title={m.drift()} description={sync.name}>
		<div class="space-y-4 pb-4 text-sm">
			<div class="flex flex-wrap items-center justify-between gap-2">
				<Badge variant={variants[status]}>{labels[status]}</Badge>
				{#if drift?.checkedAt}
					<span class="text-xs text-muted-foreground">
						{m.last_checked_at({ time: formatDateTimeShort(drift.checkedAt) })}
					</span>
				{/if}
			</div>
			{#if status === 'unknown'}<p class="text-muted-foreground">{m.drift_unknown_description()}</p>{/if}
			{#each
				[
					{ label: m.common_configuration(), items: drift?.configuration },
					{ label: m.runtime(), items: drift?.runtime }
				] as group (group.label)
			}
				{#if group.items?.length}
					<section>
						<h3 class="mb-1 font-medium">{group.label}</h3>
						<ul class="divide-y rounded-lg border px-3 font-mono text-xs">
							{#each group.items as item (item)}<li class="py-2 break-all">{item}</li>{/each}
						</ul>
					</section>
				{/if}
			{/each}
		</div>
		{#snippet footer()}
			<ArcaneButton action="base" tone="outline" customLabel={m.check_drift()} loading={checking} onclick={check} />
			{#if onSync}
				<ArcaneButton
					action="base"
					tone="outline-primary"
					customLabel={m.sync_now()}
					disabled={checking}
					onclick={() => {
						open = false;
						return onSync?.();
					}}
				/>
			{/if}
			{#if sync.projectId && hasPermission('projects:deploy', sync.environmentId)}
				<ArcaneButton
					action="base"
					tone="outline-primary"
					customLabel={m.common_redeploy()}
					disabled={checking}
					loading={loadingProject}
					onclick={redeploy}
				/>
			{/if}
		{/snippet}
	</ResponsiveDialog>
{/if}
