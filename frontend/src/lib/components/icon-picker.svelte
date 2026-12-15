<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import IconImage from '#lib/components/icon-image.svelte';
	import * as Command from '#lib/components/ui/command/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { ArrowDownIcon, CloseIcon, UploadIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import type { IconCatalog } from '#lib/types/user.js';
	import { cn } from '#lib/utils.js';
	import { resolveIconPreviewUrl } from '#lib/utils/well-known-labels.js';
	import { debounced } from '#lib/utils/ws.js';

	type IconEntry = { name: string; reference: string; tags: string; searchName: string; searchReference: string };

	// Uploads are stored inline as data URLs in labels or compose files, so keep them small.
	const MAX_UPLOAD_BYTES = 64 * 1024;
	const MAX_RESULTS = 30;
	const COLUMNS = 5;

	let {
		value,
		onValueChange,
		disabled = false,
		triggerId
	}: {
		value: string;
		onValueChange: (value: string) => void;
		disabled?: boolean;
		triggerId?: string;
	} = $props();

	const catalog = $derived<IconCatalog>(userStore.current?.preferences?.iconCatalog ?? 'selfhst');
	const catalogQuery = createQuery(() => ({
		queryKey: ['icon-catalog', catalog],
		queryFn: () => loadCatalog(catalog),
		staleTime: Infinity
	}));

	let open = $state(false);
	let search = $state('');
	let query = $state('');
	let fileInput = $state<HTMLInputElement | null>(null);
	// Skip a queued update once the input has moved on, e.g. after the popover reopened.
	const setQuery = debounced((next: string) => {
		if (next === search) query = next;
	}, 150);
	const isUpload = $derived(value.toLowerCase().startsWith('data:'));
	const imageUrl = $derived(parseHttpUrl(search));
	const results = $derived(rankIcons(catalogQuery.data ?? [], query, MAX_RESULTS));

	function normalize(text: string): string {
		return text.toLowerCase().replace(/[^a-z0-9]+/g, '');
	}

	function toEntry(name: string, reference: string, tags: string): IconEntry {
		return { name, reference, tags: tags.toLowerCase(), searchName: normalize(name), searchReference: normalize(reference) };
	}

	// 0 exact, 1 prefix, 2 substring on name or reference, 3 tag substring, -1 no match.
	function matchRank(icon: IconEntry, normalizedQuery: string, tagQuery: string): number {
		const keys = [icon.searchName, icon.searchReference];
		if (!normalizedQuery || keys.includes(normalizedQuery)) return 0;
		if (keys.some((key) => key.startsWith(normalizedQuery))) return 1;
		if (keys.some((key) => key.includes(normalizedQuery))) return 2;
		if (tagQuery && icon.tags.includes(tagQuery)) return 3;
		return -1;
	}

	function rankIcons(icons: IconEntry[], text: string, limit: number): IconEntry[] {
		const normalizedQuery = normalize(text);
		const tagQuery = text.trim().toLowerCase();
		return icons
			.map((icon) => ({ icon, rank: matchRank(icon, normalizedQuery, tagQuery) }))
			.filter((match) => match.rank >= 0)
			.sort((a, b) => a.rank - b.rank || a.icon.searchName.localeCompare(b.icon.searchName))
			.slice(0, limit)
			.map((match) => match.icon);
	}

	async function loadCatalog(selected: IconCatalog): Promise<IconEntry[]> {
		if (selected === 'dashboard-icons') {
			const metadata = await fetchJson<Record<string, { base: string; aliases: string[]; categories: string[] }>>(
				'https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/metadata.json'
			);
			return Object.entries(metadata)
				.filter(([, icon]) => icon.base === 'svg')
				.map(([slug, icon]) => toEntry(slug, slug, [...icon.aliases, ...icon.categories].join(', ')));
		}
		const index = await fetchJson<{ Name: string; Reference: string; Tags: string; SVG: string }[]>(
			'https://cdn.jsdelivr.net/gh/selfhst/icons@main/index.json'
		);
		return index.filter((icon) => icon.SVG === 'Yes').map((icon) => toEntry(icon.Name, icon.Reference, icon.Tags));
	}

	async function fetchJson<T>(url: string): Promise<T> {
		const res = await fetch(url);
		if (!res.ok) throw new Error(`${res.status} ${res.statusText}`);
		return (await res.json()) as T;
	}

	function parseHttpUrl(text: string): string | null {
		try {
			const url = new URL(text.trim());
			return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : null;
		} catch {
			return null;
		}
	}

	function select(icon: string) {
		open = false;
		onValueChange(icon);
	}

	function handleOpenChange(isOpen: boolean) {
		if (!isOpen) return;
		search = '';
		query = '';
	}

	function handleUpload(event: Event & { currentTarget: HTMLInputElement }) {
		const file = event.currentTarget.files?.[0];
		event.currentTarget.value = '';
		if (!file) return;
		if (!file.type.startsWith('image/') || file.size > MAX_UPLOAD_BYTES) {
			toast.error(m.icon_upload_limit());
			return;
		}
		const reader = new FileReader();
		reader.onload = () => onValueChange(String(reader.result));
		reader.onerror = () => toast.error(m.images_upload_failed(), { description: reader.error?.message });
		reader.readAsDataURL(file);
	}
</script>

{#snippet tile(label: string, src: string | null, icon: string)}
	<Command.Item value={icon} aria-label={label} title={label} onSelect={() => select(icon)} class="aspect-square justify-center">
		<IconImage {src} class="size-7" containerClass="size-full bg-transparent ring-0" />
	</Command.Item>
{/snippet}

<div class="flex min-w-0 items-center gap-2">
	<IconImage src={resolveIconPreviewUrl(value, '', catalog)} alt="" class="size-5" containerClass="size-8 shrink-0" />
	<Popover.Root bind:open onOpenChange={handleOpenChange}>
		<Popover.Trigger>
			{#snippet child({ props })}
				<ArcaneButton
					action="base"
					tone="outline"
					size="sm"
					{...props}
					id={triggerId}
					{disabled}
					class={cn(
						'h-8 min-w-0 flex-1 px-2.5 text-sm [&>span]:flex [&>span]:w-full [&>span]:items-center',
						!value && 'text-muted-foreground'
					)}
				>
					<span class="min-w-0 flex-1 truncate text-left">{isUpload ? m.uploaded() : value || m.choose_icon()}</span>
					<ArrowDownIcon class="ml-2 size-3 shrink-0 opacity-50" />
				</ArcaneButton>
			{/snippet}
		</Popover.Trigger>
		<Popover.Content align="start" class="w-80">
			<Command.Root shouldFilter={false} columns={COLUMNS}>
				<Command.Input
					placeholder={m.search_icons_or_paste_url()}
					aria-label={m.search_icons_or_paste_url()}
					bind:value={search}
					oninput={(e) => setQuery(e.currentTarget.value)}
				/>
				<Command.List class="h-72">
					{#if imageUrl}
						<div class="grid grid-cols-5 gap-2 p-2">
							{@render tile(m.use_image_url(), imageUrl, imageUrl)}
						</div>
					{:else if catalogQuery.isPending}
						<div class="flex justify-center py-6"><Spinner class="size-4" /></div>
					{:else if catalogQuery.isError}
						<p class="px-3 py-6 text-center text-sm text-muted-foreground">{m.icon_catalog_unavailable()}</p>
					{:else if results.length === 0}
						<p class="px-3 py-6 text-center text-sm text-muted-foreground">{m.no_matches_for_query({ query: query.trim() })}</p>
					{:else}
						<div class="grid grid-cols-5 gap-2 p-2">
							{#each results as icon (icon.reference)}
								{@render tile(icon.name, resolveIconPreviewUrl(icon.reference, '', catalog), icon.reference)}
							{/each}
						</div>
					{/if}
				</Command.List>
			</Command.Root>
			{#if catalog === 'selfhst' && !imageUrl && results.length > 0}
				<a
					href="https://selfh.st/icons"
					target="_blank"
					rel="noopener noreferrer"
					class="block border-t px-3 py-2 text-xs text-muted-foreground hover:underline"
				>
					{m.icons_by_selfhst()}
				</a>
			{/if}
		</Popover.Content>
	</Popover.Root>
	<input bind:this={fileInput} type="file" accept="image/*" class="hidden" onchange={handleUpload} />
	<ArcaneButton
		action="base"
		tone="outline"
		size="icon"
		icon={UploadIcon}
		showLabel={false}
		customLabel={m.upload()}
		{disabled}
		onclick={() => fileInput?.click()}
	/>
	{#if value}
		<ArcaneButton
			action="base"
			tone="ghost"
			size="icon"
			icon={CloseIcon}
			showLabel={false}
			customLabel={m.common_clear()}
			{disabled}
			onclick={() => onValueChange('')}
		/>
	{/if}
</div>
