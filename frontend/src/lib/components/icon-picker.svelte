<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import SearchableSelect from '#lib/components/form/searchable-select.svelte';
	import IconImage from '#lib/components/icon-image.svelte';
	import { CloseIcon, UploadIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import type { IconCatalog } from '#lib/types/user.js';
	import { resolveIconPreviewUrl } from '#lib/utils/well-known-labels.js';

	// Uploads are stored inline as data URLs in labels or compose files, so keep them small.
	const MAX_UPLOAD_BYTES = 64 * 1024;
	const MAX_RESULTS = 100;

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
	const slugsQuery = createQuery(() => ({
		queryKey: ['icon-catalog', catalog],
		queryFn: () => loadCatalogSlugs(catalog),
		staleTime: Infinity
	}));

	let fileInput = $state<HTMLInputElement | null>(null);
	const isUpload = $derived(value.toLowerCase().startsWith('data:'));
	const items = $derived((slugsQuery.data ?? []).map((slug) => ({ value: slug, label: slug })));

	async function loadCatalogSlugs(selected: IconCatalog): Promise<string[]> {
		if (selected === 'dashboard-icons') {
			const tree = await fetchJson<{ svg?: string[] }>('https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/tree.json');
			return (tree.svg ?? []).map((file) => file.replace(/\.svg$/, ''));
		}
		const index = await fetchJson<{ Reference: string; SVG: string }[]>(
			'https://cdn.jsdelivr.net/gh/selfhst/icons@main/index.json'
		);
		return index.filter((icon) => icon.SVG === 'Yes').map((icon) => icon.Reference);
	}

	async function fetchJson<T>(url: string): Promise<T> {
		const res = await fetch(url);
		if (!res.ok) throw new Error(`${res.status} ${res.statusText}`);
		return (await res.json()) as T;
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

<div class="flex min-w-0 items-center gap-2">
	<IconImage src={resolveIconPreviewUrl(value, '', catalog)} alt="" class="size-5" containerClass="size-8 shrink-0" />
	<SearchableSelect
		{triggerId}
		{items}
		{value}
		{disabled}
		displayText={isUpload ? m.uploaded() : undefined}
		selectText={m.choose_icon()}
		emptyText={slugsQuery.isError ? m.icon_catalog_unavailable() : undefined}
		isLoading={slugsQuery.isPending}
		allowCustomValue
		showCheckboxes={false}
		limit={MAX_RESULTS}
		onSelect={onValueChange}
		class="min-w-0 flex-1"
	/>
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
