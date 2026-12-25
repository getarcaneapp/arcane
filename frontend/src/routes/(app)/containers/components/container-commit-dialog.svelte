<script lang="ts">
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import FormInput from '#lib/components/form/form-input.svelte';
	import RepoTagFields from '#lib/components/form/repo-tag-fields.svelte';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { InfoIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { containerService } from '#lib/services/container-service.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	type Props = {
		open: boolean;
		containerId: string;
		containerName: string;
		environmentId: string;
		onOpenChange?: (open: boolean) => void;
		onCommitted?: () => Promise<void> | void;
	};

	let {
		open = $bindable(false),
		containerId,
		containerName,
		environmentId,
		onOpenChange,
		onCommitted
	}: Props = $props();

	const schema = z.object({
		repository: z.string().optional().default(''),
		tag: z.string().optional().default('latest'),
		comment: z.string().optional().default(''),
		author: z.string().optional().default(''),
		noPause: z.boolean().optional().default(false)
	});

	const form = createForm<typeof schema>(schema, {
		repository: '',
		tag: 'latest',
		comment: '',
		author: '',
		noPause: false
	});
	let isCommitting = $state(false);

	function handleOpenChange(nextOpen: boolean) {
		if (!nextOpen && isCommitting) return;
		open = nextOpen;
		onOpenChange?.(nextOpen);
	}

	async function handleSubmit() {
		const data = form.validate();
		if (!data || isCommitting) return;

		isCommitting = true;
		let didCommit = false;
		try {
			const committed = await tryCatch(
				containerService.commitContainer(
					containerId,
					{
						repository: data.repository.trim() || undefined,
						tag: data.tag?.trim() || undefined,
						comment: data.comment.trim() || undefined,
						author: data.author.trim() || undefined,
						noPause: data.noPause
					},
					environmentId
				)
			);
			if (committed.error !== null) {
				console.error('Failed to commit container:', committed.error);
				toast.error(m.containers_commit_failed({ name: containerName }), {
					description: extractApiErrorMessage(committed.error)
				});
			} else {
				toast.success(m.containers_commit_success({ imageId: committed.data.id }));
				didCommit = true;
				open = false;
				onOpenChange?.(false);
			}
		} finally {
			isCommitting = false;
		}

		if (didCommit) {
			await onCommitted?.();
		}
	}
</script>

<ResponsiveDialog.Root
	{open}
	onOpenChange={handleOpenChange}
	title={m.containers_commit_title({ name: containerName })}
	description={m.containers_commit_description()}
	contentClass="sm:max-w-140"
>
	<form onsubmit={preventDefault(handleSubmit)} class="grid gap-4 py-4">
		<Alert.Root variant="info">
			<InfoIcon class="size-4" />
			<Alert.Description>{m.containers_commit_registry_note()}</Alert.Description>
		</Alert.Root>
		<RepoTagFields bind:repository={form.inputs.repository} bind:tag={form.inputs.tag} />
		<FormInput
			label={m.common_description()}
			placeholder={m.containers_commit_comment_placeholder()}
			bind:input={form.inputs.comment}
		/>
		<FormInput label={m.common_author()} placeholder={m.arcane_placeholder()} bind:input={form.inputs.author} />
		<div class="flex items-center gap-2">
			<Checkbox id="commit-no-pause" bind:checked={form.inputs.noPause.value} />
			<Label for="commit-no-pause" weight="normal">{m.containers_commit_no_pause()}</Label>
		</div>
	</form>

	{#snippet footer()}
		<SheetFooterActions
			onCancel={() => handleOpenChange(false)}
			submitAction="commit"
			submitTone="outline-primary"
			submitLoading={isCommitting}
			submitDisabled={isCommitting}
			onSubmit={handleSubmit}
		/>
	{/snippet}
</ResponsiveDialog.Root>
