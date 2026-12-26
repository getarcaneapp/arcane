<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { SvelteMap, SvelteSet } from 'svelte/reactivity';
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import ResourceList from '#lib/components/form/resource-list.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { imageListQuery } from '#lib/query/images.js';
	import { projectListQuery } from '#lib/query/projects.js';
	import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { parseAutomationList } from '#lib/utils/container-auto-update.js';
	import { trySync } from '#lib/utils/try-catch.js';

	type ContainerItem = { name: string; labelState?: { hint: string; selected: boolean } };
	let {
		kind,
		title,
		value = $bindable(),
		open = $bindable(false),
		environments,
		containers = [],
		loading = false,
		error,
		disabled,
		mixed,
		describedBy
	}: {
		kind: 'projects' | 'images' | 'containers';
		title: string;
		value: string;
		open?: boolean;
		environments: EnvironmentRef[];
		containers?: ContainerItem[];
		loading?: boolean;
		error?: unknown;
		disabled?: boolean;
		mixed?: boolean;
		describedBy?: string;
	} = $props();

	const policySchema = z.enum(['automatic', 'approval', 'disabled']);
	const overridesSchema = z.record(z.string(), policySchema);
	type Policy = z.infer<typeof policySchema>;
	const policies: Record<Policy, string> = {
		automatic: m.automatic(),
		approval: m.require_approval(),
		disabled: m.common_disabled()
	};
	const projects = $derived(kind === 'projects');
	const stored = $derived(trySync(() => overridesSchema.parse(JSON.parse(projects && value ? value : '{}'))));
	const listed = $derived(parseAutomationList(projects ? '' : value));
	const overrides = new SvelteMap<string, Policy>();
	const selection = new SvelteSet<string>();
	let references = $state('');
	const imageEnvironments = $derived(environments.filter(({ id }) => hasPermission('images:list', id)));
	const projectQuery = createQuery(() => ({
		...projectListQuery(environments.map(({ id }) => id).join(','), environments, {
			pagination: { page: 1, limit: -1 }
		}),
		enabled: open && projects && environments.length === 1 && hasPermission('projects:list', environments[0]!.id)
	}));
	const imageQuery = createQuery(() => ({
		...imageListQuery(imageEnvironments.map(({ id }) => id).join(','), imageEnvironments, {
			pagination: { page: 1, limit: -1 }
		}),
		enabled: open && kind === 'images' && imageEnvironments.length > 0
	}));
	const inventory = $derived.by(() => {
		if (projects) return projectQuery;
		if (kind === 'images') return imageQuery;
		return undefined;
	});
	const labels = $derived(new Map(containers.map(({ name, labelState }) => [name, labelState])));
	const sortNames = new Intl.Collator(undefined, { numeric: true });
	const names = $derived.by(() => {
		if (!open) return [];
		const names = new SvelteSet(listed);
		if (projects) {
			for (const name of Object.keys(stored.data ?? {})) names.add(name);
			for (const project of projectQuery.data?.data ?? []) names.add(project.composeName || project.name);
		} else if (kind === 'images') {
			for (const image of imageQuery.data?.data ?? []) {
				for (const tag of image.repoTags ?? []) if (tag && tag !== '<none>:<none>') names.add(tag);
			}
			for (const name of selection) names.add(name);
		} else {
			for (const name of labels.keys()) names.add(name);
		}
		return [...names].sort(sortNames.compare);
	});
	const summary = $derived.by(() => {
		if (mixed) return m.mixed();
		if (projects) {
			const count = Object.keys(stored.data ?? {}).length;
			return count ? m.project_overrides_count({ count }) : m.all_projects_inherit();
		}
		if (kind === 'images' && !listed.size) return m.all_eligible_images();
		return m.selected_count({ count: listed.size });
	});
	const actions = { projects: m.edit_policies(), images: m.choose_images(), containers: m.choose_containers() };
	const descriptions = { projects: m.project_policy_help(), images: m.image_selection_help(), containers: undefined };
	const search = { projects: m.search_projects(), images: m.search_images(), containers: m.jobs_search_containers() };
	const filters = $derived(
		projects
			? [
					{ value: 'selected', label: m.selected_only(), matches: (name: string) => selection.has(name) },
					{ value: 'overrides', label: m.overrides(), matches: (name: string) => overrides.has(name) },
					{ value: 'default', label: m.application_theme_default(), matches: (name: string) => !overrides.has(name) },
					...Object.entries(policies).map(([value, label]) => ({
						value,
						label,
						matches: (name: string) => overrides.get(name) === value
					}))
				]
			: [{ value: 'selected', label: m.selected_only(), matches: (name: string) => selection.has(name) }]
	);

	function edit() {
		selection.clear();
		for (const name of listed) selection.add(name);
		overrides.clear();
		for (const [name, policy] of Object.entries(stored.data ?? {})) overrides.set(name, policy);
		references = '';
		open = true;
	}

	function setPolicy(policy?: Policy) {
		for (const name of selection) {
			if (policy) overrides.set(name, policy);
			else overrides.delete(name);
		}
		selection.clear();
	}

	function apply() {
		if (projects) value = JSON.stringify(Object.fromEntries(overrides));
		else value = [...selection].join(',');
		open = false;
	}
</script>

{#if stored.error}
	<p class="text-sm text-destructive" role="alert">{m.invalid_patch_policies()}</p>
{:else}
	<div class="flex flex-wrap items-center gap-3 md:justify-end">
		<span class="text-sm text-muted-foreground">{summary}</span>
		<ArcaneButton
			action="base"
			customLabel={actions[kind]}
			{disabled}
			aria-label="{actions[kind]}: {title}"
			aria-describedby={describedBy}
			onclick={edit}
		/>
	</div>
{/if}

<ResponsiveDialog bind:open variant="sheet" {title} description={descriptions[kind]} contentClass="sm:max-w-xl">
	<div class="space-y-3 py-4">
		{#if kind === 'images'}
			<details class="text-sm">
				<summary class="cursor-pointer font-medium">{m.add_image_references()}</summary>
				<Textarea
					class="my-2"
					aria-label={m.add_image_references()}
					placeholder={m.paste_image_references()}
					bind:value={references}
				/>
				<ArcaneButton
					action="create"
					tone="outline"
					customLabel={m.common_add()}
					disabled={!references.trim()}
					onclick={() => {
						for (const ref of references.split(/[\s,]+/)) if (ref) selection.add(ref);
						references = '';
					}}
				/>
			</details>
		{/if}
		{#if error || inventory?.error}
			<p role="alert" class="text-sm text-destructive">{extractApiErrorMessage(error ?? inventory?.error)}</p>
		{/if}
		{#each inventory?.data?.failedEnvironments ?? [] as failure (failure.environment.id)}
			<p role="alert" class="text-sm text-destructive">{failure.environment.name}: {failure.message}</p>
		{/each}
		{#if loading || inventory?.isLoading}
			<Spinner class="mx-auto size-5" />
		{:else}
			<ResourceList
				items={names}
				placeholder={search[kind]}
				searchText={(name) => name}
				{filters}
				selected={(name) => selection.has(name) || !!labels.get(name)?.selected}
				selectable={(name) => !labels.get(name) || selection.has(name)}
				toggle={(names, checked) => {
					for (const name of names) {
						if (checked) selection.add(name);
						else selection.delete(name);
					}
				}}
			>
				{#snippet row(name, id)}
					{const policy = $derived(overrides.get(name))}
					<Label
						for={id}
						class="flex min-w-0 grow cursor-pointer flex-wrap items-center justify-between"
						weight="normal"
						leading="snug"
					>
						<span class={['mr-2 break-all', { 'font-mono': kind === 'images' }]}>{name}</span>
						{#if projects}
							{#if policy}
								<Badge size="sm" variant={policy === 'approval' ? 'amber' : 'secondary'}>{policies[policy]}</Badge>
							{:else}
								<span class="text-xs text-muted-foreground">{m.application_theme_default()}</span>
							{/if}
						{:else if labels.get(name)}
							<span class="text-xs text-muted-foreground">{labels.get(name)?.hint}</span>
						{/if}
					</Label>
				{/snippet}
			</ResourceList>
		{/if}
	</div>
	{#snippet footer()}
		<div class="w-full space-y-3">
			{#if !projects || selection.size}
				<div class="flex items-center justify-between gap-2 text-sm">
					<span aria-live="polite">
						{kind === 'images' && !selection.size
							? m.all_eligible_images()
							: m.selected_count({ count: selection.size })}
					</span>
					<ArcaneButton
						action="base"
						tone="ghost"
						customLabel={m.common_clear()}
						disabled={!selection.size}
						onclick={() => selection.clear()}
					/>
				</div>
			{/if}
			{#if projects && selection.size}
				<div class="grid grid-cols-2 gap-2 sm:flex sm:flex-wrap">
					{#each policySchema.options as policy (policy)}
						<ArcaneButton action="base" customLabel={policies[policy]} onclick={() => setPolicy(policy)} />
					{/each}
					<ArcaneButton action="base" customLabel={m.reset_to_default()} onclick={() => setPolicy()} />
				</div>
			{/if}
			<div class="flex items-center justify-end gap-2">
				{#if projects}
					<span class="mr-auto text-xs text-muted-foreground">
						{m.project_overrides_count({ count: overrides.size })}
					</span>
				{/if}
				<ArcaneButton action="cancel" tone="outline" onclick={() => (open = false)} />
				<ArcaneButton
					action="confirm"
					customLabel={m.apply()}
					disabled={disabled || (projects && !!selection.size) || !!references.trim()}
					onclick={apply}
				/>
			</div>
		</div>
	{/snippet}
</ResponsiveDialog>
