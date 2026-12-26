<script lang="ts">
	import * as Accordion from '#lib/components/ui/accordion/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { PermissionsManifest, PermissionResource, PermissionAction, PermissionPreset } from '#lib/types/role.js';
	import { normalizePermissionSelection, removePermissionSelection } from '#lib/utils/permissions.js';

	type Props = {
		manifest: PermissionsManifest;
		selected: string[];
		disabled?: boolean;
		showSearch?: boolean;
	};

	let { manifest, selected = $bindable([]), disabled = false, showSearch = true }: Props = $props();

	let query = $state('');

	const normalizedQuery = $derived(query.trim().toLowerCase());

	type FilteredResource = {
		resource: PermissionResource;
		actions: PermissionAction[];
	};

	const filteredGroups: FilteredResource[] = $derived(
		manifest.resources
			.map((resource) => {
				if (!normalizedQuery) {
					return { resource, actions: resource.actions };
				}
				const actions = resource.actions.filter(
					(action) =>
						action.label.toLowerCase().includes(normalizedQuery) ||
						action.permission.toLowerCase().includes(normalizedQuery) ||
						!!action.description?.toLowerCase().includes(normalizedQuery)
				);
				return { resource, actions };
			})
			.filter((g) => g.actions.length > 0)
	);

	const selectedSet = $derived(new Set(selected));
	const presets = $derived(manifest.presets ?? []);

	const openValues: string[] = $derived(normalizedQuery ? filteredGroups.map((g) => g.resource.key) : []);

	function replaceSelected(next: string[]) {
		selected = normalizePermissionSelection(manifest, next);
	}

	function removeSelected(removed: string[]) {
		selected = removePermissionSelection(manifest, selected, removed);
	}

	function countSelectedInGroup(resource: PermissionResource): number {
		let count = 0;
		for (const action of resource.actions) {
			if (selectedSet.has(action.permission)) count++;
		}
		return count;
	}

	function groupCheckState(resource: PermissionResource): boolean | 'indeterminate' {
		const count = countSelectedInGroup(resource);
		if (count === 0) return false;
		if (count === resource.actions.length) return true;
		return 'indeterminate';
	}

	function toggleGroup(resource: PermissionResource, checked: boolean) {
		if (disabled) return;
		const groupPerms = resource.actions.map((a) => a.permission);
		if (checked) {
			replaceSelected([...selected, ...groupPerms]);
		} else {
			removeSelected(groupPerms);
		}
	}

	function toggleAction(permission: string, checked: boolean) {
		if (disabled) return;
		if (checked) {
			if (!selected.includes(permission)) {
				replaceSelected([...selected, permission]);
			}
		} else {
			removeSelected([permission]);
		}
	}

	function presetLabel(preset: PermissionPreset): string {
		switch (preset.key) {
			case 'editor':
				return m.roles_preset_editor_label();
			case 'global-admin':
				return m.roles_preset_global_admin_label();
			default:
				return preset.label;
		}
	}

	function presetDescription(preset: PermissionPreset): string | undefined {
		switch (preset.key) {
			case 'editor':
				return m.roles_preset_editor_description();
			case 'global-admin':
				return m.roles_preset_global_admin_description();
			default:
				return preset.description;
		}
	}

	function isPresetSelected(preset: PermissionPreset): boolean {
		return preset.permissions.length > 0 && preset.permissions.every((permission) => selectedSet.has(permission));
	}

	function togglePreset(preset: PermissionPreset, checked: boolean) {
		if (disabled) return;
		if (checked) {
			replaceSelected([...selected, ...preset.permissions]);
		} else {
			removeSelected(preset.permissions);
		}
	}
</script>

<div class="space-y-4">
	{#if presets.length > 0}
		<div class="space-y-2 rounded-md border p-3">
			{#each presets as preset (preset.key)}
				<label class="flex cursor-pointer items-start gap-3 rounded-md p-2 hover:bg-accent/40">
					<Checkbox
						checked={isPresetSelected(preset)}
						{disabled}
						onCheckedChange={(checked) => togglePreset(preset, checked === true)}
					/>
					<div class="flex flex-col gap-0.5">
						<span class="text-sm leading-tight font-medium">{presetLabel(preset)}</span>
						{#if preset.description}
							<span class="text-xs text-muted-foreground">{presetDescription(preset)}</span>
						{/if}
					</div>
				</label>
			{/each}
		</div>
	{/if}

	{#if showSearch}
		<Input type="text" placeholder={m.permissions_search_placeholder()} bind:value={query} {disabled} />
	{/if}

	{#if filteredGroups.length === 0}
		<p class="py-6 text-center text-sm text-muted-foreground">{m.permissions_no_matches()}</p>
	{:else}
		<Accordion.Root type="multiple" value={openValues} class="w-full">
			{#each filteredGroups as group (group.resource.key)}
				{const checkState = $derived(groupCheckState(group.resource))}
				{const isAllChecked = $derived(checkState === true)}
				{const isIndeterminate = $derived(checkState === 'indeterminate')}
				<Accordion.Item value={group.resource.key}>
					<div class="flex w-full items-center gap-3 py-1">
						<Checkbox
							id={`group-${group.resource.key}`}
							checked={isAllChecked}
							indeterminate={isIndeterminate}
							{disabled}
							onCheckedChange={(checked) => toggleGroup(group.resource, checked === true)}
							aria-label={m.common_select_all()}
						/>
						<Accordion.Trigger size="sm" class="flex-1 text-left">
							<div class="flex flex-1 items-center justify-between gap-2 pr-2">
								<span>
									{m.permissions_group_label({
										resource: group.resource.label,
										selected: countSelectedInGroup(group.resource),
										total: group.resource.actions.length
									})}
								</span>
								<Badge variant={group.resource.scope === 'global' ? 'amber' : 'blue'} size="sm">
									{group.resource.scope === 'global' ? m.global() : m.permissions_scope_env()}
								</Badge>
							</div>
						</Accordion.Trigger>
					</div>
					<Accordion.Content>
						{#if group.resource.description}
							<p class="pt-1 pl-7 text-xs text-muted-foreground">{group.resource.description}</p>
						{/if}
						<div class="grid grid-cols-1 gap-3 pt-2 pl-7 sm:grid-cols-2">
							{#each group.actions as action (action.permission)}
								{const checked = $derived(selectedSet.has(action.permission))}
								<label
									for={`perm-${action.permission}`}
									class="flex cursor-pointer items-start gap-3 rounded-md p-2 hover:bg-accent/40"
								>
									<Checkbox
										id={`perm-${action.permission}`}
										{checked}
										{disabled}
										onCheckedChange={(c) => toggleAction(action.permission, c === true)}
										class="mt-0.5"
									/>
									<div class="flex flex-col gap-0.5">
										<span class="text-sm leading-tight font-medium">{action.label}</span>
										<code class="text-xs text-muted-foreground">{action.permission}</code>
										{#if action.description}
											<span class="text-xs text-muted-foreground">{action.description}</span>
										{/if}
										{#if action.requires?.length}
											<span class="text-xs text-muted-foreground">
												{m.permissions_requires({ permissions: action.requires.join(', ') })}
											</span>
										{/if}
									</div>
								</label>
							{/each}
						</div>
					</Accordion.Content>
				</Accordion.Item>
			{/each}
		</Accordion.Root>
	{/if}
</div>
