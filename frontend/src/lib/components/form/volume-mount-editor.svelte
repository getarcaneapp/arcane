<script module lang="ts">
	export type VolumeMountRow = {
		kind: 'bind' | 'volume' | 'mount';
		source: string;
		target: string;
		readOnly: boolean;
		// raw bind options beyond ro/rw (e.g. z, cached) preserved verbatim
		rawOptions?: string;
		// original mount type for kind === 'mount' rows (bind/volume/tmpfs/...)
		mountType?: string;
	};
</script>

<script lang="ts">
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import SearchableSelect from '#lib/components/form/searchable-select.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { AddIcon, CloseIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		rows = $bindable([]),
		volumes = [],
		allowNewVolumes = false,
		disabled = false
	}: {
		rows?: VolumeMountRow[];
		volumes?: string[];
		allowNewVolumes?: boolean;
		disabled?: boolean;
	} = $props();

	const volumeItems = $derived(volumes.map((name) => ({ value: name, label: name })));

	function addRow(kind: 'bind' | 'volume') {
		rows.push({ kind, source: '', target: '', readOnly: false });
	}

	function removeRow(index: number) {
		rows.splice(index, 1);
	}
</script>

<div class="space-y-3">
	{#each rows as row, index (row)}
		<div class="space-y-2 rounded-lg border border-border/50 p-3">
			<div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:gap-3">
				<Badge variant="outline" class="w-fit shrink-0">
					{#if row.kind === 'mount'}
						{row.mountType ?? m.common_mount()}
					{:else if row.kind === 'bind'}
						{m.containers_mount_type_bind()}
					{:else}
						{m.containers_mount_type_volume()}
					{/if}
				</Badge>
				{#if row.kind === 'volume'}
					<SearchableSelect
						items={volumeItems}
						bind:value={row.source}
						allowCustomValue={allowNewVolumes}
						selectText={allowNewVolumes ? m.select_or_enter_volume_name() : m.common_select_option()}
						{disabled}
						class="min-w-0 flex-1"
					/>
				{:else}
					<Input
						type="text"
						placeholder={m.container_source_path_or_volume()}
						bind:value={row.source}
						disabled={disabled || row.kind === 'mount'}
						mono
						class="flex-1"
					/>
				{/if}
				<span class="hidden text-muted-foreground sm:inline">:</span>
				<Input
					type="text"
					placeholder={m.container_path()}
					bind:value={row.target}
					disabled={disabled || row.kind === 'mount'}
					mono
					class="flex-1"
				/>
				<ArcaneButton
					action="remove"
					tone="ghost"
					size="icon"
					onclick={() => removeRow(index)}
					{disabled}
					class="shrink-0 text-destructive hover:text-destructive"
					icon={CloseIcon}
				/>
			</div>
			<div class="flex items-center gap-4">
				<div class="flex items-center space-x-2">
					<Checkbox bind:checked={row.readOnly} {disabled} />
					<Label weight="normal">{m.read_only_label()}</Label>
				</div>
				{#if row.rawOptions}
					<Badge variant="secondary" title={m.mount_options_note()}>
						{row.rawOptions}
					</Badge>
				{/if}
			</div>
		</div>
	{/each}
	<div class="flex flex-wrap gap-2">
		<ArcaneButton
			action="base"
			tone="outline"
			onclick={() => addRow('bind')}
			{disabled}
			class="w-fit"
			icon={AddIcon}
			customLabel={m.add_bind_mount_button()}
		/>
		<ArcaneButton
			action="base"
			tone="outline"
			onclick={() => addRow('volume')}
			{disabled}
			class="w-fit"
			icon={AddIcon}
			customLabel={m.add_volume_mount_button()}
		/>
	</div>
</div>
