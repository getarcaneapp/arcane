<script lang="ts">
	import { tick } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import { CopyIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { systemService } from '#lib/services/system-service.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { createForm } from '#lib/utils/settings.svelte.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	type ConvertedDockerRun = {
		dockerCompose: string;
		envVars: string;
		serviceName: string;
	};

	let {
		open = $bindable(false),
		converting = $bindable(false),
		environmentId,
		onConverted
	}: {
		open: boolean;
		converting: boolean;
		environmentId: string;
		onConverted: (data: ConvertedDockerRun) => void;
	} = $props();

	const schema = z.object({
		dockerRunCommand: z.string().trim().min(1, m.compose_enter_docker_run_command())
	});
	const form = createForm(schema, { dockerRunCommand: '' });
	const canConvert = $derived(schema.safeParse(form.data()).success);
	const exampleCommands = [m.compose_example_command_1(), m.compose_example_command_2(), m.compose_example_command_3()];

	function useExample(command: string) {
		form.setValue('dockerRunCommand', command);
	}

	async function handleConvertDockerRun() {
		const data = form.validate();
		if (!data) return;

		converting = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(systemService.convert(data.dockerRunCommand, environmentId)),
			message: m.compose_convert_failed(),
			setLoadingState: (value) => (converting = value),
			onSuccess: async (converted) => {
				onConverted(converted);
				await tick();
				toast.success(m.compose_convert_success());
				form.reset();
				open = false;
			}
		});
	}
</script>

<ResponsiveDialog.Root
	bind:open
	title={m.compose_converter_title()}
	description={m.compose_converter_description()}
	contentClass="sm:max-w-200"
>
	<div class="space-y-4">
		<div class="space-y-2">
			<Label for="dockerRunCommand">{m.docker_run_command()}</Label>
			<Textarea
				id="dockerRunCommand"
				bind:value={form.inputs.dockerRunCommand.value}
				aria-invalid={!!form.inputs.dockerRunCommand.error}
				placeholder={m.compose_docker_run_placeholder()}
				rows={3}
				disabled={converting}
				mono
			/>
			{#if form.inputs.dockerRunCommand.error}
				<p class="text-xs text-destructive">{form.inputs.dockerRunCommand.error}</p>
			{/if}
		</div>

		<div class="space-y-2">
			<Label variant="muted" size="xs">{m.compose_example_commands_label()}</Label>
			<div class="space-y-1">
				{#each exampleCommands as command (command)}
					<ArcaneButton
						action="base"
						tone="ghost"
						class="h-auto w-full justify-start p-2 text-left font-mono text-xs break-all whitespace-normal"
						onclick={() => useExample(command)}
						icon={CopyIcon}
						customLabel={command}
					/>
				{/each}
			</div>
		</div>
	</div>

	{#snippet footer()}
		<ArcaneButton action="cancel" onclick={() => (open = false)} disabled={converting} />
		<ArcaneButton
			action="create"
			disabled={!canConvert || converting}
			onclick={handleConvertDockerRun}
			loading={converting}
			customLabel={m.compose_convert_action()}
			loadingLabel={m.compose_converting()}
		/>
	{/snippet}
</ResponsiveDialog.Root>
