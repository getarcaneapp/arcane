<script lang="ts">
	import { createMutation } from '@tanstack/svelte-query';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import SheetFooterActions from '#lib/components/sheets/sheet-footer-actions.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { extractApiErrorField, extractApiErrorMessage } from '#lib/utils/api.js';
	import { createForm } from '#lib/utils/settings.svelte.js';

	let {
		name,
		settingsKey,
		schedule,
		mixed = false,
		timezone,
		open = $bindable(false),
		save,
		onUpdate
	}: {
		name: string;
		settingsKey?: string;
		schedule: string;
		mixed?: boolean;
		timezone?: string;
		open?: boolean;
		save: (update: Record<string, string>) => Promise<unknown>;
		onUpdate?: () => void;
	} = $props();

	// The server checks the expression itself, and its error is shown at the same field.
	const form = createForm(z.object({ schedule: z.string().trim().min(1, m.jobs_cron_required()) }), { schedule: '' });
	const input = $derived(form.inputs.schedule);
	const saveMutation = createMutation(() => ({
		mutationFn: save,
		onSuccess: () => {
			toast.success(m.jobs_schedule_updated());
			onUpdate?.();
		},
		onError: (err) => {
			if (extractApiErrorField(err) === settingsKey) input.error = extractApiErrorMessage(err);
			else toast.error(m.jobs_schedule_update_failed(), { description: extractApiErrorMessage(err) });
		}
	}));
	const isLoading = $derived(saveMutation.isPending);

	const cronExamples = [
		{ label: m.jobs_cron_example_every_15min(), value: '*/15 * * * *' },
		{ label: m.jobs_cron_example_hourly(), value: '0 * * * *' },
		{ label: m.jobs_cron_example_every_6hours(), value: '0 */6 * * *' },
		{ label: m.jobs_cron_example_daily(), value: '0 0 * * *' }
	];

	function submit() {
		const data = form.validate();
		if (!data) return;

		if (!settingsKey) {
			toast.error(m.jobs_schedule_update_unavailable());
			return;
		}

		saveMutation.mutate({ [settingsKey]: data.schedule });
	}

	function handleOpenChange(isOpen: boolean) {
		if (isOpen) form.reset({ schedule });
	}

	handleOpenChange(open);
</script>

<ResponsiveDialog
	bind:open
	onOpenChange={handleOpenChange}
	title={m.jobs_edit_schedule()}
	description={name}
	variant="sheet"
	contentClass="sm:max-w-125"
>
	<div class="space-y-4 py-4">
		<div class="space-y-2">
			<Label for="schedule">{m.jobs_cron_expression()}</Label>
			<Input
				id="schedule"
				bind:value={input.value}
				placeholder={mixed ? m.mixed() : '*/15 * * * *'}
				aria-invalid={!!input.error}
			/>
			{#if input.error}
				<p class="text-sm text-destructive">{input.error}</p>
			{:else}
				<p class="text-sm text-muted-foreground">{m.jobs_cron_expression_help()}</p>
			{/if}
			{#if timezone}
				<p class="text-sm text-muted-foreground">{m.schedule_timezone({ timezone })}</p>
			{/if}
		</div>

		<div class="space-y-2">
			<Label>{m.examples()}</Label>
			<div class="grid grid-cols-2 gap-3 pt-2">
				{#each cronExamples as example (example.value)}
					<ArcaneButton
						action="base"
						onclick={() => form.reset({ schedule: example.value })}
						class="h-auto min-h-12 items-start justify-start whitespace-normal"
					>
						<div class="text-left">
							<div class="text-xs leading-4 font-medium">{example.label}</div>
							<div class="font-mono text-xs leading-4 text-muted-foreground">{example.value}</div>
						</div>
					</ArcaneButton>
				{/each}
			</div>
		</div>
	</div>

	{#snippet footer()}
		<SheetFooterActions bind:open editing loading={isLoading} onSubmit={submit} />
	{/snippet}
</ResponsiveDialog>
