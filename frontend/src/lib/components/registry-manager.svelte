<script lang="ts">
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import AddRegistrySheet from '#lib/components/sheets/add-registry-sheet.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Snippet } from '#lib/components/ui/snippet/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { RegistryIcon, CommunityIcon, ExternalLinkIcon, AlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		plugins = false,
		adding = $bindable(false),
		registries,
		isLoading,
		onAddRegistry,
		onUpdateRegistry,
		onRemoveRegistry
	}: {
		plugins?: boolean;
		adding?: boolean;
		registries: {
			id: string;
			url: string;
			name: string;
			enabled: boolean;
			description?: string;
			lastFetchError?: string;
		}[];
		isLoading: {
			updating: Record<string, boolean>;
			removing: Record<string, boolean>;
		};
		onAddRegistry: (input: { url: string; enabled: boolean }) => Promise<void>;
		onUpdateRegistry: (id: string, updates: { enabled?: boolean }) => void;
		onRemoveRegistry: (id: string) => void;
	} = $props();
	const communityUrl = $derived(plugins ? 'https://plugins.getarcane.app' : m.templates_registry_url_placeholder());
</script>

<div class="space-y-6">
	{#if !plugins}
		<div class="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
			<div>
				<h3 class="text-lg font-semibold">{m.templates_registries_section_title()}</h3>
				<p class="text-sm text-muted-foreground">{m.templates_registries_section_description()}</p>
			</div>
			<ArcaneButton
				action="create"
				onclick={() => (adding = true)}
				customLabel={m.common_add_button({ resource: m.common_registry() })}
				class="w-full sm:w-auto"
			/>
		</div>
	{/if}

	{#if plugins && !registries.length}
		<div class="space-y-2 text-sm">
			<h4 class="font-medium">{m.templates_community_registry_title()}</h4>
			<p class="text-muted-foreground">{m.community_plugin_registry_hint()}</p>
			<div class="max-w-118.75"><Snippet text={communityUrl} /></div>
		</div>
	{:else if registries.length === 0}
		<div class="space-y-4">
			<Alert.Root>
				<RegistryIcon class="size-4" />
				<Alert.Title>{m.templates_alert_remote_registries_title()}</Alert.Title>
				<Alert.Description>{m.templates_alert_remote_registries_description()}</Alert.Description>
			</Alert.Root>

			<Alert.Root variant="primary-subtle">
				<CommunityIcon class="size-4" />
				<Alert.Title>{m.templates_community_registry_title()}</Alert.Title>
				<Alert.Description>
					<div class="space-y-2">
						<p>{m.templates_community_registry_description()}</p>
						<div class="flex w-full max-w-118.75 flex-col gap-2">
							<Snippet text={communityUrl} />
						</div>
					</div>
				</Alert.Description>
			</Alert.Root>
		</div>
	{:else}
		<div class={plugins ? 'divide-y border-b' : 'space-y-3'}>
			{#each registries as registry (registry.id)}
				<div class={plugins ? 'py-4 first:pt-0' : 'rounded-xl border border-border/50 p-4'}>
					<div class="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
						<div class="min-w-0 flex-1">
							<div class="mb-1 flex flex-wrap items-center gap-2">
								<h4 class="font-medium">{registry.name || registry.url}</h4>
								<Badge variant={registry.enabled ? 'default' : 'secondary'}>
									{registry.enabled ? m.common_enabled() : m.common_disabled()}
								</Badge>
							</div>
							{#if registry.name}<p class="text-sm break-all text-muted-foreground">{registry.url}</p>{/if}
							{#if registry.description}
								<p class="mt-1 text-sm text-muted-foreground">{registry.description}</p>
							{/if}
							{#if plugins && registry.lastFetchError}
								<details class="mt-2 text-sm">
									<summary class="cursor-pointer text-destructive">{m.registry_unavailable()}</summary>
									<p class="mt-1 break-all text-muted-foreground">{registry.lastFetchError}</p>
								</details>
							{:else if registry.lastFetchError}
								<div
									class="mt-2 flex items-start gap-1.5 rounded-md border border-destructive/30 bg-destructive/10 px-2 py-1.5"
								>
									<AlertIcon class="mt-0.5 size-3.5 shrink-0 text-destructive" />
									<p class="text-xs break-all text-destructive">{registry.lastFetchError}</p>
								</div>
							{/if}
						</div>
						<div class="flex items-center gap-2 self-end sm:self-center">
							<Switch
								aria-label={registry.name || registry.url}
								checked={registry.enabled}
								onCheckedChange={(checked) => onUpdateRegistry(registry.id, { enabled: checked })}
								disabled={isLoading.updating[registry.id]}
							/>

							<ArcaneButton
								action="base"
								tone="outline"
								aria-label={m.open()}
								disabled={!/^https?:\/\//i.test(registry.url)}
								onclick={() => window.open(registry.url, '_blank', 'noopener,noreferrer')}
							>
								<ExternalLinkIcon class="size-4" />
							</ArcaneButton>

							<ArcaneButton
								action="remove"
								onclick={() => onRemoveRegistry(registry.id)}
								loading={isLoading.removing[registry.id]}
							/>
						</div>
					</div>
				</div>
			{/each}
		</div>
	{/if}
</div>

{#if adding}
	<AddRegistrySheet bind:open={adding} {plugins} {communityUrl} onSubmit={onAddRegistry} />
{/if}
