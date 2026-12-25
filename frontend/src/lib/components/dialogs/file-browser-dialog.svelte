<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import type { Snippet } from 'svelte';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import { ScrollArea } from '#lib/components/ui/scroll-area/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { FolderOpenIcon, FileTextIcon, ArrowRightIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { gitRepositoryFilesQuery } from '#lib/query/git-repositories.js';
	import type { FileTreeNode } from '#lib/types/gitops.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';

	type FileBrowserDialogProps = {
		open: boolean;
		repositoryId: string;
		branch: string;
		onSelect: (filePath: string) => void;
		title?: string;
		description?: string;
		rootPath?: string;
		fileFilter?: (file: FileTreeNode) => boolean;
		fileBadge?: Snippet<[FileTreeNode]>;
		footerHint?: Snippet;
	};

	let {
		open = $bindable(false),
		repositoryId,
		branch,
		onSelect,
		title = m.git_sync_browse_files_title(),
		description = m.git_sync_browse_files_description(),
		rootPath = '',
		fileFilter = () => true,
		fileBadge,
		footerHint
	}: FileBrowserDialogProps = $props();

	let userPath = $derived.by(() => {
		void [repositoryId, branch, rootPath];
		return '';
	});
	const currentPath = $derived(joinPath(rootPath, userPath));
	const pathSegments = $derived(userPath.split('/').filter(Boolean));
	const fileTreeQuery = createQuery(() => ({
		...gitRepositoryFilesQuery(repositoryId, branch, currentPath),
		enabled: open && !!repositoryId && !!branch
	}));
	const files = $derived(fileTreeQuery.data?.files ?? []);
	const loading = $derived(fileTreeQuery.isPending || fileTreeQuery.isFetching);
	const atRoot = $derived(userPath === '');

	function joinPath(a: string, b: string): string {
		if (!a) return b;
		if (!b) return a;
		return `${a}/${b}`;
	}

	function pathRelativeToRoot(absolutePath: string): string {
		if (!rootPath) return absolutePath;
		if (absolutePath === rootPath) return '';
		if (absolutePath.startsWith(rootPath + '/')) {
			return absolutePath.slice(rootPath.length + 1);
		}
		return absolutePath;
	}

	function handleFileClick(file: FileTreeNode) {
		if (file.type === 'directory') {
			userPath = pathRelativeToRoot(file.path);
			return;
		}
		if (fileFilter(file)) {
			onSelect(pathRelativeToRoot(file.path));
			open = false;
		}
	}

	function goToPath(index: number) {
		userPath = pathSegments.slice(0, index + 1).join('/');
	}

	function goBack() {
		userPath = pathSegments.slice(0, -1).join('/');
	}
</script>

<ResponsiveDialog
	bind:open
	onOpenChange={(isOpen) => {
		if (isOpen && repositoryId && branch) {
			userPath = '';
		}
	}}
	{title}
	{description}
	contentClass="max-w-2xl"
>
	<div class="space-y-4">
		<div class="flex items-center gap-2 text-sm">
			<ArcaneButton
				action="base"
				tone="ghost"
				icon={FolderOpenIcon}
				customLabel={rootPath || m.git_sync_browse_root()}
				onclick={() => (userPath = '')}
				disabled={atRoot}
			/>
			{#each pathSegments as segment, index (`${index}-${segment}`)}
				<ArrowRightIcon class="size-4 text-muted-foreground" />
				<ArcaneButton action="base" tone="ghost" customLabel={segment} onclick={() => goToPath(index)} />
			{/each}
		</div>

		<div class="h-96 overflow-hidden rounded-md border">
			<ScrollArea class="h-full">
				{#if loading}
					<div class="flex items-center justify-center py-8">
						<Spinner class="size-6" />
					</div>
				{:else if fileTreeQuery.isError && files.length === 0}
					<div class="p-6 text-center text-sm wrap-anywhere text-destructive">
						{extractApiErrorMessage(fileTreeQuery.error)}
					</div>
				{:else if files.length === 0}
					<div class="flex items-center justify-center py-8 text-sm text-muted-foreground">
						{m.git_sync_browse_no_files()}
					</div>
				{:else}
					<div class="space-y-1 p-2">
						{#if !atRoot}
							<button
								type="button"
								onclick={goBack}
								class="flex w-full items-center gap-2 rounded-md px-3 py-2 text-left transition-colors hover:bg-accent"
							>
								<FolderOpenIcon class="size-4 text-muted-foreground" />
								<span class="text-sm">..</span>
							</button>
						{/if}
						{#each files as file (file.path)}
							{const canSelect = $derived(file.type === 'directory' || fileFilter(file))}
							<button
								type="button"
								onclick={() => handleFileClick(file)}
								disabled={!canSelect}
								class="flex w-full items-center gap-2 rounded-md px-3 py-2 text-left transition-colors hover:bg-accent disabled:cursor-not-allowed disabled:opacity-50"
							>
								{#if file.type === 'directory'}
									<FolderOpenIcon class="size-4 text-info" />
								{:else}
									<FileTextIcon class="size-4 text-muted-foreground" />
								{/if}
								<span class="text-sm">{file.name}</span>
								{@render fileBadge?.(file)}
							</button>
						{/each}
					</div>
				{/if}
			</ScrollArea>
		</div>

		{@render footerHint?.()}
	</div>

	{#snippet footer()}
		<ArcaneButton action="cancel" tone="outline" onclick={() => (open = false)} />
	{/snippet}
</ResponsiveDialog>
