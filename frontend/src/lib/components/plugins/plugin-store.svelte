<script lang="ts">
	import { createQuery, useQueryClient } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import ArcaneTablePagination from '#lib/components/arcane-table/arcane-table-pagination.svelte';
	import { templateTypeFilters } from '#lib/components/arcane-table/data.js';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import RegistryManager from '#lib/components/registry-manager.svelte';
	import EmptyState from '#lib/components/states/empty-state.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as InputGroup from '#lib/components/ui/input-group/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { DownloadIcon, RegistryIcon, SearchIcon, RefreshIcon, UploadIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { pluginService } from '#lib/services/plugin-service.js';
	import type { PluginInfo } from '#lib/types/plugin.js';
	import { extractApiErrorMessage, handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { firstLine } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import PluginInstallDialog from './plugin-install-dialog.svelte';

	let {
		managing,
		selectedPlugin,
		adding = $bindable(),
		onManage,
		refresh
	}: {
		refresh: () => Promise<void>;
		managing: boolean;
		selectedPlugin: string;
		adding: boolean;
		onManage: () => void;
	} = $props();
	const client = useQueryClient();
	const key = queryKeys.plugins.store();
	const catalog = createQuery(() => ({ queryKey: key, queryFn: () => pluginService.store(), staleTime: 60000 }));
	const sources = $derived((catalog.data?.registries ?? []).map((r) => ({ ...r, id: r.url })));
	const failed = $derived(sources.some((r) => r.lastFetchError));
	const busy = $state({ updating: {} as Record<string, boolean>, removing: {} as Record<string, boolean> });
	let uploading = $state(false);
	let reviewing = $state<PluginInfo>();
	let search = $derived(selectedPlugin);
	let filter = $state('all');
	let page = $state(1);
	const limit = 20;
	const filtered = $derived.by(() => {
		const term = search.trim().toLowerCase();
		return (catalog.data?.plugins ?? []).filter((plugin) => {
			if (filter !== 'all' && filter !== String(!!plugin.registryUrl)) return false;
			if (selectedPlugin && search === selectedPlugin) return plugin.id === selectedPlugin;
			return [plugin.name, plugin.id, plugin.description, plugin.author, plugin.registryUrl]
				.join(' ')
				.toLowerCase()
				.includes(term);
		});
	});
	const pages = $derived(Math.max(1, Math.ceil(filtered.length / limit)));
	const current = $derived(Math.min(page, pages));
	const rows = $derived(filtered.slice((current - 1) * limit, current * limit));

	function reviewLabel(plugin: PluginInfo) {
		if (!plugin.enabled) return m.review_install();
		if (plugin.sha256) return m.review_update();
		return plugin.distributed ? m.sync_to_all_agents() : m.review_install();
	}
	async function addRegistry({ url, enabled }: { url: string; enabled: boolean }) {
		await pluginService.changeRegistry(url, 'add', enabled);
		const { data } = await catalog.refetch();
		const added = data?.plugins.filter((plugin) => plugin.registryUrl === url) ?? [];
		const [plugin] = added;
		if (added.length === 1 && plugin && !plugin.enabled && !plugin.unsupportedPlatform) {
			adding = false;
			reviewing = plugin;
		}
	}
	async function change(url: string, action: 'enable' | 'disable' | 'remove') {
		const pending = action === 'remove' ? busy.removing : busy.updating;
		pending[url] = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(pluginService.changeRegistry(url, action)),
			message: m.registries_save_failed(),
			setLoadingState: (loading) => (pending[url] = loading),
			onSuccess: async () => {
				await client.invalidateQueries({ queryKey: key });
			}
		});
	}
	function removeRegistry(url: string) {
		openConfirmDialog({
			title: m.common_remove_title({ resource: m.resource_registry() }),
			message: m.registries_remove_message({ url }),
			confirm: { label: m.common_remove(), destructive: true, action: () => change(url, 'remove') }
		});
	}
	async function upload(input: HTMLInputElement) {
		const file = input.files?.[0];
		if (!file) return;
		input.value = '';
		uploading = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(pluginService.upload(file)),
			message: m.failed_to_import_the_plugin(),
			setLoadingState: (loading) => (uploading = loading),
			onSuccess: async (plugin) => {
				if (!plugin.sha256) toast.success(m.added_to_store({ name: plugin.name }));
				reviewing = plugin;
				await refresh();
			}
		});
	}
</script>

{#if catalog.error}
	<p class="text-sm text-destructive">{extractApiErrorMessage(catalog.error)}</p>
	<Button variant="outline" onclick={() => catalog.refetch()}>{m.common_retry()}</Button>
{:else if managing}
	{#if catalog.isPending}
		<p class="text-sm text-muted-foreground">{m.common_loading()}</p>
	{:else}
		<RegistryManager
			plugins
			bind:adding
			registries={sources}
			isLoading={busy}
			onAddRegistry={addRegistry}
			onUpdateRegistry={(url, updates) => change(url, updates.enabled ? 'enable' : 'disable')}
			onRemoveRegistry={removeRegistry}
		/>
	{/if}
{:else}
	<div class="space-y-4">
		<div class="flex flex-wrap items-center gap-2">
			<InputGroup.Root class="basis-full md:w-64 md:basis-auto">
				<InputGroup.Addon><SearchIcon aria-hidden="true" /></InputGroup.Addon>
				<InputGroup.Input
					placeholder={m.search_plugins()}
					aria-label={m.search_plugins()}
					bind:value={search}
					oninput={() => (page = 1)}
				/>
			</InputGroup.Root>
			<Select.Root
				allowDeselect={false}
				type="single"
				value={filter}
				onValueChange={(value) => {
					filter = value;
					page = 1;
				}}
			>
				<Select.Trigger class="h-9 flex-1 md:w-35 md:flex-none" aria-label={m.source()}>
					{templateTypeFilters.find((item) => item.value === filter)?.label ?? m.common_all()}
				</Select.Trigger>
				<Select.Content>
					<Select.Item value="all">{m.common_all()}</Select.Item>
					{#each templateTypeFilters as option (String(option.value))}
						<Select.Item value={String(option.value)}>{option.label}</Select.Item>
					{/each}
				</Select.Content>
			</Select.Root>
			<label
				title={m.upload_zip_description()}
				class="ml-auto inline-flex h-9 cursor-pointer items-center gap-2 rounded-md border px-3 text-sm font-medium focus-within:ring-2 focus-within:ring-ring hover:bg-muted"
			>
				<UploadIcon class="size-4" />{m.upload_zip()}
				<input
					class="sr-only"
					type="file"
					accept=".zip,application/zip"
					disabled={uploading}
					onchange={(e) => upload(e.currentTarget)}
				/>
			</label>
			<Button
				variant="outline"
				size="icon"
				aria-label={m.common_refresh()}
				disabled={catalog.isFetching}
				onclick={() => catalog.refetch()}
			>
				<RefreshIcon class={catalog.isFetching ? 'size-4 animate-spin' : 'size-4'} />
			</Button>
		</div>
		{#if catalog.isPending}
			<p class="text-sm text-muted-foreground">{m.common_loading()}</p>
		{:else}
			{#if failed && filtered.length}
				<div class="flex flex-wrap items-center gap-2 text-sm text-muted-foreground" role="status">
					{m.registry_unavailable()}
					<Button variant="link" size="sm" onclick={onManage}>{m.templates_manage_registries()}</Button>
				</div>
			{/if}
			{#if rows.length}
				<ul class="divide-y border-y">
					{#each rows as plugin (plugin.id)}
						{const active = $derived(plugin.distributed && plugin.enabled && !plugin.sha256)}
						{const updating = $derived(plugin.enabled && !!plugin.sha256)}
						<li class="flex flex-wrap items-center gap-x-5 gap-y-2 py-4">
							<div class="min-w-0 flex-1 basis-64 space-y-1">
								<div class="flex flex-wrap items-center gap-2">
									<h3 class="font-medium break-words">{plugin.name}</h3>
									<span class="text-xs text-muted-foreground">{plugin.version}</span>
									{#if !plugin.available}
										<Badge variant="destructive">{m.common_unavailable()}</Badge>
									{:else if updating}
										<Badge variant="outline">{m.sidebar_update_available()}</Badge>
									{:else if active}
										<Badge variant="secondary">{m.installed()}</Badge>
									{/if}
								</div>
								{#if plugin.description}
									<p class="text-sm break-words text-muted-foreground">{firstLine(plugin.description)}</p>
								{/if}
								<p class="text-xs break-all text-muted-foreground">
									{[plugin.author, sources.find((r) => r.url === plugin.registryUrl)?.name || plugin.registryUrl || m.local()]
										.filter(Boolean)
										.join(' · ')}
								</p>
							</div>
							{#if plugin.unsupportedPlatform}
								<p class="text-sm text-warning">{m.unsupported_plugin_platform({ platform: plugin.unsupportedPlatform })}</p>
							{:else}
								<ArcaneButton
									action={active ? 'sync' : 'base'}
									tone={active ? 'outline-info' : 'outline-primary'}
									icon={active ? RefreshIcon : DownloadIcon}
									size="sm"
									class="min-w-40"
									customLabel={reviewLabel(plugin)}
									onclick={() => (reviewing = plugin)}
								/>
							{/if}
						</li>
					{/each}
				</ul>
				<div class="flex justify-end">
					<ArcaneTablePagination
						shown={rows.length}
						currentPage={current}
						totalPages={pages}
						totalItems={filtered.length}
						pageSize={limit}
						canPrev={current > 1}
						canNext={current < pages}
						setPage={(value) => (page = value)}
					/>
				</div>
			{:else if search.trim() || filter !== 'all'}
				<EmptyState icon={SearchIcon} title={m.common_no_results_found()} description={m.common_no_results_hint()} />
			{:else}
				<EmptyState
					icon={RegistryIcon}
					title={failed ? m.registry_unavailable() : m.no_plugins_available()}
					description={failed ? m.local_plugins_still_available() : m.add_registry_or_upload_zip()}
					actionLabel={m.templates_manage_registries()}
					onAction={onManage}
				/>
			{/if}
		{/if}
	</div>
{/if}
{#if reviewing}
	<PluginInstallDialog plugin={reviewing} onClose={() => (reviewing = undefined)} onInstalled={refresh} />
{/if}
