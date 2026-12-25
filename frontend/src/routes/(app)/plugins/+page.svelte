<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { useQueryClient } from '@tanstack/svelte-query';
	import { PersistedState } from 'runed';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import PluginStore from '#lib/components/plugins/plugin-store.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { TabBar } from '#lib/components/tab-bar/index.js';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import { pluginIcon } from '#lib/config/navigation-config.js';
	import { useUrlTab } from '#lib/hooks/use-url-tab.svelte.js';
	import {
		ArrowDownIcon,
		ArrowRightIcon,
		DownloadIcon,
		RegistryIcon,
		ShieldAlertIcon,
		LayersIcon
	} from '#lib/icons/index.js';
	import { ResourcePageLayout, type ActionButton } from '#lib/layouts/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { queryKeys } from '#lib/query/query-keys.js';
	import { pluginService } from '#lib/services/plugin-service.js';
	import type { PluginInfo } from '#lib/types/plugin.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission, isGlobalAdmin } from '#lib/utils/auth.js';
	import { firstLine } from '#lib/utils/formatting.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import type { PageProps } from './$types';

	let { data }: PageProps = $props();
	const client = useQueryClient();
	const warningDismissed = new PersistedState('arcane-plugin-warning-dismissed', false);
	let saving = $state(false);
	const admin = $derived(isGlobalAdmin());
	const tab = useUrlTab({
		tabs: () => [
			{ value: 'installed', label: m.installed(), icon: LayersIcon },
			{ value: 'store', label: m.store(), icon: DownloadIcon, visible: admin },
			{ value: 'registries', label: m.templates_manage_registries(), icon: RegistryIcon, visible: admin }
		],
		defaultTab: () => 'installed'
	});
	let adding = $state(false);
	let selectedPlugin = $state('');
	const plugins = $derived.by(() => {
		const installed = data.values.flatMap(({ environment, data: list }) =>
			list.map((plugin) => ({ environment, plugin }))
		);
		return [...new Set(installed.map(({ plugin }) => plugin.id))].map((id) => {
			const copies = installed.filter(({ plugin }) => plugin.id === id);
			const manager = copies.find(({ environment }) => environment.id === '0')?.plugin;
			return {
				plugin: manager ?? copies[0]!.plugin,
				manager,
				copies,
				page: copies.some(
					({ environment, plugin }) =>
						plugin.enabled && plugin.available && plugin.frontend && hasPermission('plugins:read', environment.id)
				)
			};
		});
	});
	const managing = $derived(admin && tab.value === 'registries');
	const actionButtons: ActionButton[] = $derived(
		managing
			? [
					{
						id: 'add-registry',
						action: 'create',
						placement: 'primary',
						label: m.common_add_button({ resource: m.common_registry() }),
						onclick: () => (adding = true)
					}
				]
			: []
	);

	async function refresh() {
		await Promise.all(
			[['plugins'], ['roles'], queryKeys.auth.sessionBootstrap(), queryKeys.system.appVersion()].map((queryKey) =>
				client.invalidateQueries({ queryKey })
			)
		);
		await invalidateAll();
	}

	function uninstall(plugin: PluginInfo, environment: { id: string; name: string }) {
		const name = plugin.name;
		const everywhere = data.distributed.includes(plugin.id);
		const target = everywhere ? '0' : environment.id;
		let message: string = everywhere
			? m.uninstall_plugin_everywhere()
			: m.uninstall_plugin_local({ environment: environment.name });
		if (target === '0' && data.versionInformation.signInProvider === plugin.id) {
			message += ' ' + m.uninstall_sign_in_provider();
		}
		openConfirmDialog({
			title: m.uninstall_plugin({ name }),
			message,
			confirm: {
				label: everywhere ? m.uninstall_everywhere() : m.uninstall(),
				destructive: true,
				action: async () => {
					saving = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(pluginService.uninstall(plugin.id, target, everywhere)),
						message: m.common_remove_failed({ resource: name }),
						setLoadingState: (loading) => (saving = loading),
						onSuccess: async (results) => {
							await refresh();
							const failures = results.filter((agent) => agent.status === 'error');
							if (failures.length) {
								toast.warning(m.agents_still_need_to_sync(), {
									description: failures
										.map((agent) => [agent.environmentName || agent.environmentId, agent.error].join(' · '))
										.join(', ')
								});
							} else {
								toast.success(m.common_remove_success({ resource: name }));
							}
						}
					});
				}
			}
		});
	}

	function changeProvider(id: string, name: string, enabled: boolean) {
		openConfirmDialog({
			title: enabled ? m.use_for_sign_in({ name }) : m.stop_using_for_sign_in({ name }),
			message: enabled ? m.sign_in_provider_warning({ name }) : m.stop_plugin_sign_in_description(),
			confirm: {
				label: enabled ? m.common_enable() : m.common_disable(),
				destructive: enabled,
				button: 'confirm',
				action: async () => {
					saving = true;
					await handleApiResultWithCallbacks({
						result: await tryCatch(pluginService.setSignInProvider(enabled ? id : '')),
						message: m.could_not_update_sign_in_provider(),
						setLoadingState: (loading) => (saving = loading),
						onSuccess: async () => {
							await refresh();
							toast.success(m.sign_in_provider_updated());
						}
					});
				}
			}
		});
	}
</script>

<ResourcePageLayout title={m.plugins_preview()} {actionButtons}>
	{#snippet mainContent()}
		{#if !warningDismissed.current}
			<Alert.Root variant="warning" icon={ShieldAlertIcon} class="mb-4">
				<div class="flex items-start justify-between gap-3">
					<div>
						<Alert.Title>{m.only_install_plugins_you_trust()}</Alert.Title>
						<Alert.Description>{m.code_execution_warning()}</Alert.Description>
					</div>
					<ArcaneButton
						action="cancel"
						tone="ghost"
						size="icon"
						class="-mt-2 -mr-2 size-8"
						customLabel={m.common_dismiss()}
						onclick={() => (warningDismissed.current = true)}
					/>
				</div>
			</Alert.Root>
		{/if}
		<Tabs.Root value={tab.value}>
			{#if admin}
				<div class="pb-5">
					<TabBar
						items={tab.items}
						onValueChange={(value) => {
							selectedPlugin = '';
							tab.select(value);
						}}
					/>
				</div>
			{/if}
			{#if tab.value === 'installed'}
				<Tabs.Content value="installed">
					<div class="space-y-6">
						{#if data.versionInformation.buildables?.length}
							<p class="text-sm text-warning">
								{m.buildables_deprecated({ features: data.versionInformation.buildables.join(', ') })}
							</p>
						{/if}
						{#each data.failures as failure (failure.environment.id)}
							<p class="text-sm text-destructive">{failure.environment.name} · {failure.message}</p>
						{/each}
						{#if plugins.length}
							<ul class="divide-y border-y">
								{#each plugins as { plugin, manager, copies, page } (plugin.id)}
									{const Icon = $derived(pluginIcon(plugin))}
									{const distributed = $derived(data.distributed.includes(plugin.id))}
									<li class="flex flex-wrap items-center gap-4 py-4">
										<Icon class="size-5 shrink-0 text-muted-foreground" />
										<div class="min-w-0 flex-1 basis-64 space-y-1">
											<div class="flex flex-wrap items-center gap-2">
												<h3 class="font-medium wrap-anywhere">{plugin.name}</h3>
												{#if manager && data.versionInformation.signInProvider === plugin.id}
													<Badge variant="outline">{m.sign_in_provider()}</Badge>
												{/if}
											</div>
											{#if plugin.description}
												<p class="text-sm break-words text-muted-foreground">{firstLine(plugin.description)}</p>
											{/if}
											{#each copies as copy (copy.environment.id)}
												{#if copy.plugin.unsupportedPlatform}
													<p class="text-sm text-warning">
														{copy.environment.name} ·
														{m.unsupported_plugin_platform({
															platform: copy.plugin.unsupportedPlatform
														})}
													</p>
												{:else if !copy.plugin.available}
													<p class="text-sm text-muted-foreground">
														{copy.environment.name} · {m.check_plugin_files_and_permissions()}
													</p>
												{/if}
											{/each}
											<p class="text-xs break-words text-muted-foreground">
												{[
													plugin.id,
													[...new Set(copies.map((copy) => copy.plugin.version).filter(Boolean))].join(', '),
													plugin.author,
													copies.some((copy) => copy.plugin.frontend) && m.web_page()
												]
													.filter(Boolean)
													.join(' · ')}
											</p>
											{#if copies.some((copy) => copy.plugin.permissions.length)}
												<p class="text-xs wrap-anywhere text-muted-foreground">
													{m.permissions()} ·
													{[...new Set(copies.flatMap((copy) => copy.plugin.permissions))].join(', ')}
												</p>
											{/if}
											<div class="flex flex-wrap items-center gap-2 pt-1">
												<span class="text-xs text-muted-foreground">{m.installed_on()}</span>
												{#each copies as copy (copy.environment.id)}
													{const version = $derived(
														copies.some((other) => other.plugin.version !== copy.plugin.version) && copy.plugin.version
													)}
													{const label = $derived([copy.environment.name, version].filter(Boolean).join(' · '))}
													{#if !copy.plugin.available}
														<Badge variant="destructive">{label} · {m.common_unavailable()}</Badge>
													{:else if copy.plugin.enabled}
														<Badge>{label}</Badge>
													{:else}
														<Badge variant="secondary">{label} · {m.common_disabled()}</Badge>
													{/if}
												{/each}
											</div>
										</div>
										<div class="flex flex-wrap items-center gap-2 empty:hidden">
											{#if admin && manager?.enabled && manager.available && manager.hooks?.['auth.signIn']}
												{const active = $derived(data.versionInformation.signInProvider === plugin.id)}
												<ArcaneButton
													action="base"
													customLabel={
														active
															? m.stop_using_for_sign_in({ name: plugin.name })
															: m.use_for_sign_in({ name: plugin.name })
													}
													disabled={saving}
													onclick={() => changeProvider(plugin.id, plugin.name, !active)}
												/>
											{:else if admin && manager?.version && (!manager.enabled || !manager.available)}
												<ArcaneButton
													action="base"
													customLabel={m.view_in_store()}
													onclick={() => {
														selectedPlugin = plugin.id;
														tab.select('store');
													}}
												>
													<ArrowRightIcon class="size-4" />
												</ArcaneButton>
											{/if}
											{#if page}
												<ArcaneButton
													action="base"
													customLabel={m.open()}
													href={resolve('/(app)/plugins/[id]', { id: plugin.id })}
												>
													<ArrowRightIcon class="size-4" />
												</ArcaneButton>
											{/if}
											{#if admin && !distributed && copies.length > 1}
												<DropdownMenu.Root>
													<DropdownMenu.Trigger>
														{#snippet child({ props })}
															<ArcaneButton {...props} action="remove" customLabel={m.uninstall()} disabled={saving}>
																<ArrowDownIcon class="size-4" />
															</ArcaneButton>
														{/snippet}
													</DropdownMenu.Trigger>
													<DropdownMenu.Content align="end">
														{#each copies as copy (copy.environment.id)}
															<DropdownMenu.Item onclick={() => uninstall(copy.plugin, copy.environment)}>
																{copy.environment.name}
															</DropdownMenu.Item>
														{/each}
													</DropdownMenu.Content>
												</DropdownMenu.Root>
											{:else if admin}
												<ArcaneButton
													action="remove"
													customLabel={distributed ? m.uninstall_everywhere() : m.uninstall()}
													disabled={saving}
													onclick={() => uninstall(plugin, copies[0]!.environment)}
												/>
											{/if}
										</div>
									</li>
								{/each}
							</ul>
						{:else}
							<EmptyState
								icon={LayersIcon}
								title={data.values.length ? m.no_plugins_installed() : m.common_no_results_found()}
							/>
						{/if}
					</div>
				</Tabs.Content>
			{:else if admin}
				<Tabs.Content value={tab.value}>
					<PluginStore {selectedPlugin} {refresh} {managing} bind:adding onManage={() => tab.select('registries')} />
				</Tabs.Content>
			{/if}
		</Tabs.Root>
	{/snippet}
</ResourcePageLayout>
