<script lang="ts" generics="T">
	import type { Snippet } from 'svelte';

	import ArcaneTablePagination from '#lib/components/arcane-table/arcane-table-pagination.svelte';
	import SearchInput from '#lib/components/form/search-input.svelte';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import { EmptyState } from '#lib/components/states/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { FolderXIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		items,
		placeholder,
		searchText,
		filters,
		selected,
		selectable,
		toggle,
		row
	}: {
		items: T[];
		placeholder: string;
		searchText: (item: T) => string;
		filters: { value: string; label: string; matches: (item: T) => boolean }[];
		selected: (item: T) => boolean;
		selectable: (item: T) => boolean;
		toggle: (items: T[], checked: boolean) => void;
		row: Snippet<[T, string]>;
	} = $props();
	const pageSize = 10;

	const uid = $props.id();
	let search = $state('');
	let filter = $state('all');
	let page = $state(1);
	const query = $derived(search.trim().toLowerCase());
	const active = $derived(filters.find((option) => option.value === filter));
	const matches = $derived(
		items.filter((item) => (!active || active.matches(item)) && searchText(item).toLowerCase().includes(query))
	);
	const editable = $derived(matches.filter(selectable));
	const checkedCount = $derived(editable.filter(selected).length);
	const totalPages = $derived(Math.ceil(matches.length / pageSize));
	const currentPage = $derived(Math.min(page, Math.max(1, totalPages)));
	const visible = $derived(matches.slice((currentPage - 1) * pageSize, currentPage * pageSize));
</script>

<div class="space-y-2">
	<div class="flex flex-wrap gap-2">
		<div class="min-w-40 flex-1">
			<SearchInput
				{placeholder}
				aria-label={placeholder}
				bind:value={search}
				oninput={() => (page = 1)}
				onClear={() => {
					search = '';
					page = 1;
				}}
			/>
		</div>
		<SelectWithLabel
			id="{uid}-filter"
			label={m.filter_results()}
			hideLabel
			bind:value={filter}
			onValueChange={() => (page = 1)}
			options={[{ value: 'all', label: m.common_all() }, ...filters]}
		/>
	</div>
	<div class="flex flex-wrap items-center justify-between gap-2 px-2 py-1">
		<div class="flex items-center gap-2">
			<Checkbox
				id="{uid}-all"
				disabled={!editable.length}
				checked={checkedCount > 0 && checkedCount === editable.length}
				indeterminate={checkedCount > 0 && checkedCount < editable.length}
				onCheckedChange={(checked) => toggle(editable, checked)}
			/>
			<Label for="{uid}-all" size="xs">{m.select_matches({ count: editable.length })}</Label>
		</div>
		{#if visible.length}
			<ArcaneTablePagination
				shown={visible.length}
				{currentPage}
				{totalPages}
				totalItems={matches.length}
				{pageSize}
				canPrev={currentPage > 1}
				canNext={currentPage < totalPages}
				setPage={(next) => (page = next)}
			/>
		{/if}
	</div>
	<div class="divide-y rounded-xl border">
		{#each visible as item, index (item)}
			{const id = $derived(`${uid}-${index}`)}
			<div
				class="flex min-h-11 min-w-0 items-center gap-3 px-3 py-2 hover:bg-muted/40 has-[[data-state=checked]]:bg-primary/5"
			>
				<Checkbox
					{id}
					checked={selected(item)}
					disabled={!selectable(item)}
					onCheckedChange={(checked) => toggle([item], checked)}
				/>
				{@render row(item, id)}
			</div>
		{:else}
			<EmptyState icon={FolderXIcon} title={m.common_no_results_found()} />
		{/each}
	</div>
</div>
