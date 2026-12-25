<script lang="ts">
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { containerService } from '#lib/services/container-service.js';
	import { activityToastOptions, extractActivityId } from '#lib/utils/activity-toast.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { createForm } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	type Props = {
		containerId: string;
		containerName: string;
		environmentId: string;
		onClose?: () => void;
		onComplete?: () => void | Promise<void>;
	};

	let { containerId, containerName, environmentId, onClose, onComplete }: Props = $props();

	const signalSchema = z.enum(['SIGKILL', 'SIGTERM', 'SIGINT', 'SIGHUP', 'SIGQUIT']);
	const form = createForm(z.object({ signal: signalSchema }), { signal: 'SIGKILL' });
	let open = $state(true);
	let isSubmitting = $state(false);

	async function handleConfirm() {
		const data = form.validate();
		if (!data || !containerId) return;
		isSubmitting = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(containerService.killContainer(containerId, data.signal, environmentId)),
			message: m.containers_kill_failed({ name: containerName }),
			setLoadingState: (value) => {
				isSubmitting = value;
			},
			async onSuccess(data) {
				toast.success(
					m.containers_kill_success({ name: containerName }),
					activityToastOptions(extractActivityId(data))
				);
				open = false;
				await onComplete?.();
			}
		});
	}
</script>

<ResponsiveDialog.Root
	bind:open
	onOpenChange={(value) => {
		if (!value) onClose?.();
	}}
	title={m.containers_kill_title({ name: containerName })}
	description={m.containers_kill_description()}
>
	<div class="space-y-2 py-4">
		<Label for="kill-signal">{m.containers_kill_signal_label()}</Label>
		<Select.Root type="single" bind:value={form.inputs.signal.value}>
			<Select.Trigger id="kill-signal" class="w-full" aria-invalid={!!form.inputs.signal.error}>
				<span class="truncate">{form.inputs.signal.value}</span>
			</Select.Trigger>
			<Select.Content>
				{#each signalSchema.options as sig (sig)}
					<Select.Item value={sig}>{sig}</Select.Item>
				{/each}
			</Select.Content>
		</Select.Root>
		{#if form.inputs.signal.error}
			<p class="text-xs text-destructive">{form.inputs.signal.error}</p>
		{/if}
	</div>

	{#snippet footer()}
		<ArcaneButton action="cancel" onclick={() => (open = false)} disabled={isSubmitting} />
		<ArcaneButton
			action="base"
			tone="outline-destructive"
			customLabel={m.containers_kill_confirm()}
			onclick={handleConfirm}
			loading={isSubmitting}
			disabled={isSubmitting}
		/>
	{/snippet}
</ResponsiveDialog.Root>
