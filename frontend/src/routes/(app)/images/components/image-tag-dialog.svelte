<script lang="ts">
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import RepoTagFields from '#lib/components/form/repo-tag-fields.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { imageService } from '#lib/services/image-service.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	type Props = {
		open: boolean;
		imageId: string;
		environmentId: string;
		defaultRepository?: string;
		onOpenChange?: (open: boolean) => void;
		onTagged?: () => Promise<void> | void;
	};

	let {
		open = $bindable(false),
		imageId,
		environmentId,
		defaultRepository = '',
		onOpenChange,
		onTagged
	}: Props = $props();

	const schema = z.object({
		repository: z.string().trim().min(1, m.images_tag_repository_required()),
		tag: z.string().trim()
	});

	const form = createForm(schema, {
		repository: untrack(() => defaultRepository) || '',
		tag: 'latest'
	});
	let isTagging = $state(false);

	function handleOpenChange(nextOpen: boolean) {
		if (!nextOpen && isTagging) return;
		open = nextOpen;
		onOpenChange?.(nextOpen);
	}

	async function submitTag(repository: string, tag: string | undefined) {
		await imageService.tagImage(imageId, { repository, tag }, environmentId);
		toast.success(m.images_tag_success());
		await onTagged?.();
		handleOpenChange(false);
	}

	async function handleSubmit() {
		const data = form.validate();
		if (!data || isTagging) return;

		isTagging = true;
		try {
			// Docker applies "latest" when the tag is left out, and a tag typed into the repository field still counts.
			const tagged = await tryCatch(submitTag(data.repository, data.tag || undefined));
			if (tagged.error !== null) {
				console.error('Failed to tag image:', tagged.error);
				toast.error(m.images_tag_failed(), { description: extractApiErrorMessage(tagged.error) });
			}
		} finally {
			isTagging = false;
		}
	}
</script>

<ResponsiveDialog.Root
	{open}
	onOpenChange={handleOpenChange}
	title={m.images_tag_image()}
	description={m.images_tag_dialog_description()}
	contentClass="sm:max-w-130"
>
	<form onsubmit={preventDefault(handleSubmit)} class="grid gap-4 py-4">
		<RepoTagFields bind:repository={form.inputs.repository} bind:tag={form.inputs.tag} />
	</form>

	{#snippet footer()}
		<SheetFooterActions
			onCancel={() => handleOpenChange(false)}
			submitAction="base"
			submitLabel={m.images_tag_image()}
			submitLoading={isTagging}
			submitDisabled={isTagging}
			onSubmit={handleSubmit}
		/>
	{/snippet}
</ResponsiveDialog.Root>
