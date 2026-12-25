<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import CodePanel from '#lib/components/code-panel.svelte';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import { ArrowLeftIcon, ArrowRightIcon, ResetIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { projectRevisionQuery, projectRevisionsQuery } from '#lib/query/projects.js';
	import type { Project, ProjectRevision, ProjectRevisionDetail } from '#lib/types/project.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { formatDateTimeShort } from '#lib/utils/formatting.js';

	let {
		open = $bindable(false),
		environmentId,
		project,
		canRestore,
		onRestore
	}: {
		open: boolean;
		environmentId: string;
		project: Project;
		canRestore: boolean;
		onRestore: (revision: ProjectRevisionDetail) => void;
	} = $props();

	let page = $state(1);
	let selectedId = $state('');
	const history = createQuery(() => ({
		...projectRevisionsQuery(environmentId, project.id, page),
		enabled: open
	}));
	const revision = createQuery(() => ({
		...projectRevisionQuery(environmentId, project.id, selectedId),
		enabled: open && !!selectedId
	}));
	const sources = $derived({
		manual: m.manual(),
		image_update: m.notifications_email_test_image_update(),
		restore: m.workspace_restore()
	});
</script>

{#snippet metadata(entry: ProjectRevision)}
	<span class="flex min-w-0 flex-col gap-1 text-left text-sm">
		<time datetime={entry.createdAt} class="font-medium">{formatDateTimeShort(entry.createdAt)}</time>
		<span class="text-xs break-words text-muted-foreground">
			{m.replaced_by({ actor: entry.createdBy, source: sources[entry.source] })}
		</span>
	</span>
{/snippet}

{#snippet comparison(tab: string, title: string, originalValue: string, value: string)}
	<Tabs.Content value={tab}>
		<div class="flex h-120 max-h-screen-60 flex-col">
			<CodePanel variant="plain" {title} language="yaml" readOnly enableDiff diffOpen {originalValue} {value} />
		</div>
	</Tabs.Content>
{/snippet}

<ResponsiveDialog.Root
	variant="sheet"
	bind:open
	title={m.version_history()}
	description={m.version_history_description()}
	contentClass={selectedId ? 'w-full sm:max-w-4xl' : 'w-full sm:max-w-md'}
>
	{#if selectedId}
		<ArcaneButton
			action="base"
			tone="ghost"
			icon={ArrowLeftIcon}
			customLabel={m.common_back()}
			onclick={() => (selectedId = '')}
		/>
		{#if revision.isError}
			<p role="alert" class="text-sm text-destructive">{extractApiErrorMessage(revision.error)}</p>
		{:else if revision.data}
			{const detail = $derived(revision.data)}
			{const overrideName = $derived(detail.overrideFileName ?? project.overrideFileName)}
			<div class="my-3">{@render metadata(detail)}</div>
			{#if canRestore && !detail.restoreSupported}
				<p class="mb-3 text-sm text-warning">{m.incompatible_compose_files()}</p>
			{:else if canRestore && !detail.overrideFileName && project.overrideFileName}
				<p class="mb-3 text-sm text-warning">{m.override_removal_pending({ filename: project.overrideFileName })}</p>
			{/if}
			<Tabs.Root value="compose">
				<Tabs.List class="max-w-full overflow-x-auto">
					<Tabs.Trigger value="compose">{detail.composeFileName}</Tabs.Trigger>
					{#if overrideName}<Tabs.Trigger value="override">{overrideName}</Tabs.Trigger>{/if}
				</Tabs.List>
				{@render comparison('compose', detail.composeFileName, project.composeContent ?? '', detail.composeContent)}
				{#if overrideName}
					{@render comparison('override', overrideName, project.overrideContent ?? '', detail.overrideContent ?? '')}
				{/if}
			</Tabs.Root>
		{:else}
			<p role="status">{m.common_loading()}</p>
		{/if}
	{:else}
		<div class="mb-3 text-sm">
			<p class="font-medium">{m.current_configuration()}</p>
			<p class="text-xs text-muted-foreground">
				{project.composeFileName}{#if project.overrideFileName}, {project.overrideFileName}{/if}
			</p>
		</div>
		{#if history.isError}
			<p role="alert" class="text-sm text-destructive">{extractApiErrorMessage(history.error)}</p>
		{:else if history.data}
			{const total = $derived(history.data.pagination.totalPages)}
			<ul class="divide-y border-y">
				{#each history.data.data as entry (entry.id)}
					<li>
						<button
							type="button"
							class="flex w-full items-center justify-between gap-3 px-2 py-3 hover:bg-muted/40 focus-visible:outline-ring"
							onclick={() => (selectedId = entry.id)}
						>
							{@render metadata(entry)}
							<ArrowRightIcon class="size-4 shrink-0 text-muted-foreground" />
						</button>
					</li>
				{:else}
					<li class="py-4 text-sm text-muted-foreground">{m.no_previous_versions()}</li>
				{/each}
			</ul>
			{#if total > 1 || page > 1}
				<div class="flex items-center justify-between py-2 text-xs">
					<ArcaneButton
						action="base"
						tone="ghost"
						icon={ArrowLeftIcon}
						customLabel={m.common_previous()}
						disabled={page === 1}
						onclick={() => page--}
					/>
					{m.common_page_of({ page, total })}
					<ArcaneButton
						action="base"
						tone="ghost"
						icon={ArrowRightIcon}
						customLabel={m.common_next()}
						disabled={page >= total}
						onclick={() => page++}
					/>
				</div>
			{/if}
		{:else}
			<p role="status">{m.common_loading()}</p>
		{/if}
		<p class="py-3 text-xs text-muted-foreground">
			{project.composeHistoryLimit
				? m.versions_retained({ count: project.composeHistoryLimit })
				: m.version_history_paused()}
		</p>
	{/if}
	{#snippet footer()}
		<ArcaneButton action="cancel" onclick={() => (open = false)} />
		{#if canRestore && selectedId && revision.data?.restoreSupported && !revision.isError}
			{const detail = $derived(revision.data)}
			<ArcaneButton
				action="base"
				tone="outline-primary"
				icon={ResetIcon}
				customLabel={m.restore_to_editor()}
				onclick={() => onRestore(detail)}
			/>
		{/if}
	{/snippet}
</ResponsiveDialog.Root>
