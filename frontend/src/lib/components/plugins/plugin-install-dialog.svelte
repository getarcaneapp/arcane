<script lang="ts" module>
	import type { EnvironmentSyncStatus, PluginInfo } from '@getarcaneapp/types';
	import type { Action, ArcaneButtonTone } from '@getarcaneapp/ui/arcane-button';

	import { m } from '#lib/paraglide/messages.js';

	export function installAction(plugin: PluginInfo): { action: Action; tone: ArcaneButtonTone; customLabel: string } {
		if (plugin.enabled && plugin.sha256) {
			return { action: 'update', tone: 'outline-success', customLabel: m.common_update() };
		}
		if (plugin.enabled && plugin.distributed) {
			return { action: 'sync', tone: 'outline-info', customLabel: m.sync_to_all_agents() };
		}
		return { action: 'pull', tone: 'outline-primary', customLabel: m.install() };
	}
</script>

<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Badge } from '@getarcaneapp/ui/badge';
	import { Checkbox } from '@getarcaneapp/ui/checkbox';
	import { ResponsiveDialog } from '@getarcaneapp/ui/responsive-dialog';
	import { toast } from 'svelte-sonner';

	import MarkdownContent from '#lib/components/markdown-content.svelte';
	import { CheckIcon } from '#lib/icons/index.js';
	import { pluginService } from '#lib/services/plugin-service.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	let { plugin, onClose, onInstalled }: { plugin: PluginInfo; onClose: () => void; onInstalled: () => Promise<void> } =
		$props();
	let saving = $state(false);
	let trustPlugin = $state(false);
	let allowRoles = $state(false);
	const activities = $derived(Object.values(plugin.activities ?? {}));
	const hooks = $derived(Object.keys(plugin.hooks ?? {}));
	const backgroundHooks = $derived(hooks.filter((name) => name !== 'auth.signIn' && !name.startsWith('ui.')));
	const updating = $derived(plugin.enabled && !!plugin.sha256);
	const granted = $derived(plugin.sha256 ? plugin.backgroundPermissions : undefined);
	let allowBackground = $derived(!!granted);
	let background = $derived((granted ?? []).filter((name) => plugin.backgroundChoices.includes(name)));
	let allowPublic = $derived(
		plugin.publicRoutes.length > 0 && plugin.publicRoutes.every((route) => plugin.approvedRoutes.includes(route))
	);
	let result = $state.raw<EnvironmentSyncStatus[]>();
	async function install() {
		if (!trustPlugin) return;
		saving = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(
				pluginService.install(plugin, {
					allowRoles,
					publicRoutes: allowPublic ? plugin.publicRoutes : [],
					backgroundPermissions: allowBackground ? background : undefined
				})
			),
			message: m.podman_quadlet_install_failed({ name: plugin.name }),
			setLoadingState: (loading) => (saving = loading),
			onSuccess: async (agents) => {
				result = agents;
				if (agents.every((agent) => agent.status === 'synced'))
					toast.success(m.podman_quadlet_install_success({ name: plugin.name }));
				await onInstalled();
			}
		});
	}
</script>

<ResponsiveDialog
	open
	description={result ? undefined : m.install_on_all_agents_description()}
	onOpenChange={(open) => {
		if (!open) onClose();
	}}
	dismissible={!saving}
	contentClass="sm:max-w-xl"
>
	{#snippet title()}
		<span class="flex flex-wrap items-center gap-2 pr-6">
			<span class="leading-snug wrap-anywhere">{plugin.name}</span>
			{#if plugin.version}
				<Badge variant="secondary" size="xs" class="max-w-full wrap-anywhere whitespace-normal">
					{plugin.version}
				</Badge>
			{/if}
		</span>
	{/snippet}
	<div class="space-y-4 text-sm wrap-anywhere">
		{#if result}
			<ul class="divide-y">
				{#each result as agent (agent.environmentId)}
					<li class="flex flex-wrap items-center justify-between gap-2 py-3">
						<span>{agent.environmentName || agent.environmentId}</span>
						{#if agent.status === 'synced'}
							<span class="flex items-center gap-1 text-success"><CheckIcon class="size-4" />{m.installed()}</span>
						{:else}
							<span class="text-destructive">{agent.error || m.common_error()}</span>
						{/if}
					</li>
				{/each}
			</ul>
			{#if result.some((agent) => agent.status === 'error')}
				<p class="text-muted-foreground">{m.retry_failed_installs()}</p>
			{/if}
		{:else}
			{#if plugin.description}
				<MarkdownContent markdown={plugin.description} />
			{/if}
			<dl class="grid grid-cols-aside-28 gap-x-4 gap-y-2 border-y py-3">
				<dt class="text-muted-foreground">{m.common_id()}</dt>
				<dd class="font-mono text-xs leading-5">{plugin.id}</dd>
				{#if plugin.author}
					<dt class="text-muted-foreground">{m.common_author()}</dt>
					<dd>{plugin.author}</dd>
				{/if}
				<dt class="text-muted-foreground">{m.source()}</dt>
				<dd>{plugin.registryUrl || m.local()}</dd>
				{#if activities.length}
					<dt class="text-muted-foreground">{m.activity_center_title()}</dt>
					<dd>{activities.join(' · ')}</dd>
				{/if}
				{#if plugin.hooks?.['auth.signIn']}
					<dt class="text-muted-foreground">{m.sign_in_provider()}</dt>
					<dd>{m.sign_in_provider_install_hint()}</dd>
				{/if}
				<dt class="text-muted-foreground">{m.permissions()}</dt>
				<dd class="space-y-2">
					{#if plugin.permissions.length}
						<div class="flex flex-wrap gap-1">
							{#each plugin.permissions as permission (permission)}
								<Badge
									variant={permission === '*' ? 'destructive' : 'outline'}
									size="xs"
									class="max-w-full whitespace-normal"
								>
									{permission === '*' ? m.all_permitted_operations() : permission}
								</Badge>
							{/each}
						</div>
						<p class="text-muted-foreground">{m.api_permissions_description()}</p>
					{:else}
						{m.no_api_permissions_requested()}
					{/if}
				</dd>
			</dl>
			{#if !plugin.enabled && plugin.roleNames.length}
				<label class="flex cursor-pointer items-start gap-2">
					<Checkbox class="mt-0.5" bind:checked={allowRoles} />
					<span>
						{m.create_unassigned_roles_on_the_manager()}
						<span class="block text-muted-foreground">{plugin.roleNames.join(', ')}</span>
					</span>
				</label>
			{/if}
			{#if
				(!plugin.enabled || updating) &&
				(backgroundHooks.length || ((plugin.worker || plugin.http) && plugin.backgroundChoices.length))
			}
				<div class="space-y-2">
					<label class="flex cursor-pointer items-start gap-2">
						<Checkbox class="mt-0.5" bind:checked={allowBackground} />
						<span>
							{m.allow_background_access_to_the_arcane_api()}
							<span class="block text-muted-foreground">
								{[
									...(plugin.worker ? [m.worker()] : []),
									...(plugin.http ? [m.http_routes()] : []),
									...backgroundHooks
								].join(', ')}
							</span>
						</span>
					</label>
					{#if backgroundHooks.some((name) => name.startsWith('action.before.'))}
						<p class="pl-6 text-warning">{m.action_hook_warning()}</p>
					{/if}
					{#if Object.values(plugin.hookOptions ?? {}).some((option) => option.body)}
						<p class="pl-6 text-warning">{m.action_body_warning()}</p>
					{/if}
					{#if allowBackground && plugin.backgroundChoices.length}
						<fieldset class="space-y-2 pl-6">
							<legend class="text-muted-foreground">{m.background_access()}</legend>
							{#each plugin.backgroundChoices as permission (permission)}
								<label class="flex cursor-pointer items-start gap-2">
									<Checkbox
										class="mt-0.5"
										checked={background.includes(permission)}
										onCheckedChange={(checked) =>
											(background = checked ? [...background, permission] : background.filter((p) => p !== permission))
										}
									/>
									{permission}
								</label>
							{/each}
						</fieldset>
					{/if}
				</div>
			{/if}
			{#if (!plugin.enabled || updating) && plugin.publicRoutes.length}
				<div class="space-y-2">
					<label class="flex cursor-pointer items-start gap-2">
						<Checkbox class="mt-0.5" bind:checked={allowPublic} />
						<span>
							{m.allow_access_without_an_arcane_login()}
							<span class="block font-mono text-xs text-muted-foreground">
								{plugin.publicRoutes.map((route) => `/api/plugins/${plugin.id}${route}`).join(', ')}
							</span>
						</span>
					</label>
					<p class="pl-6 text-warning">{m.public_routes_warning()}</p>
				</div>
			{/if}
			<label class="flex cursor-pointer items-center gap-2 py-1 font-medium">
				<Checkbox bind:checked={trustPlugin} disabled={saving} />{m.i_trust_this_plugin_and_its_author()}
			</label>
		{/if}
	</div>
	{#snippet footer()}
		{#if result}
			<ArcaneButton action="confirm" customLabel={m.common_done()} onclick={onClose} />
		{:else}
			<div class="flex flex-wrap justify-end gap-2">
				<ArcaneButton action="cancel" tone="outline" onclick={onClose} disabled={saving} />
				<ArcaneButton
					{...installAction(plugin)}
					loadingLabel={m.common_processing()}
					onclick={install}
					disabled={!trustPlugin}
					loading={saving}
				/>
			</div>
		{/if}
	{/snippet}
</ResponsiveDialog>
