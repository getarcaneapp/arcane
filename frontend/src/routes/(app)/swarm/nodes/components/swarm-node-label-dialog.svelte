<script lang="ts">
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { extractApiErrorMessage } from '#lib/utils/api.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	type SwarmNodeLabelDialogProps = {
		open: boolean;
		onAdd: (key: string, value: string) => void | Promise<void>;
	};

	let { open = $bindable(false), onAdd }: SwarmNodeLabelDialogProps = $props();

	let key = $state('');
	let value = $state('');
	let isSubmitting = $state(false);

	const reservedPrefixes = ['engine.labels', 'com.docker.swarm'];
	const labelSchema = z.object({
		key: z
			.string()
			.trim()
			.min(1, { error: () => m.common_field_required({ field: m.swarm_node_label_key() }) })
			.refine((key) => !reservedPrefixes.some((prefix) => key.startsWith(prefix)), {
				error: () => m.swarm_node_label_reserved_prefixes()
			}),
		value: z.string().trim()
	});
	const validation = $derived(labelSchema.safeParse({ key, value }));
	// The empty key only keeps the button disabled, so opening the dialog does not start with an error.
	const keyError = $derived(key.trim() && validation.error ? validation.error.issues[0]?.message : undefined);

	async function addLabel(label: z.infer<typeof labelSchema>) {
		await onAdd(label.key, label.value);
		handleCancel();
	}

	async function handleSubmit(e?: Event) {
		e?.preventDefault();
		if (!validation.success) return;
		isSubmitting = true;
		try {
			const added = await tryCatch(addLabel(validation.data));
			if (added.error !== null) {
				toast.error(
					m.common_update_failed({ resource: m.common_labels() }) + ': ' + extractApiErrorMessage(added.error)
				);
			}
		} finally {
			isSubmitting = false;
		}
	}

	function handleCancel() {
		open = false;
		key = '';
		value = '';
	}
</script>

<ResponsiveDialog.Root
	bind:open
	title={m.add_label()}
	description={m.common_labels_description({ resource: m.swarm_node() })}
>
	<form onsubmit={handleSubmit} class="space-y-4 py-4">
		<div class="space-y-2">
			<Label for="label-key" variant={keyError ? 'destructive' : 'default'}>{m.swarm_node_label_key()}</Label>
			<Input
				id="label-key"
				bind:value={key}
				placeholder={m.swarm_service_form_key_placeholder()}
				required
				aria-invalid={!!keyError}
			/>
			{#if keyError}
				<p class="text-2xs font-medium text-destructive">{keyError}</p>
			{/if}
		</div>
		<div class="space-y-2">
			<Label for="label-value">{m.swarm_node_label_value()}</Label>
			<Input id="label-value" bind:value placeholder={m.value_placeholder()} />
		</div>
		<button type="submit" class="hidden" aria-label={m.add_label()}></button>
	</form>

	{#snippet footer()}
		<ArcaneButton action="cancel" onclick={handleCancel} disabled={isSubmitting} />
		<ArcaneButton
			action="base"
			customLabel={m.common_add_button({ resource: m.common_labels() })}
			onclick={handleSubmit}
			loading={isSubmitting}
			disabled={!validation.success || isSubmitting}
		/>
	{/snippet}
</ResponsiveDialog.Root>
