<script lang="ts">
	import { toast } from 'svelte-sonner';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { pluginService } from '#lib/services/plugin-service.js';
	import type { PluginEnvironment } from '#lib/types/ui/plugin.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { hasPermission } from '#lib/utils/auth.js';
	import { destinationEnvironmentId } from '#lib/utils/environments.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import { showPluginReply } from './actions.js';

	let {
		environments,
		pluginId,
		containerId
	}: {
		environments: PluginEnvironment[];
		pluginId: string;
		containerId?: string;
	} = $props();
	let picked = $state('');
	const envId = $derived(destinationEnvironmentId(picked, 'plugins:execute', environments));
	const form = $derived((environments.find(({ id }) => id === envId) ?? environments[0]!).form!);
	const prefix = $props.id();
	const canExecute = $derived(environments.some(({ id }) => id === envId) && hasPermission('plugins:execute', envId));
	let busy = $state(false);
	let output = $state.raw<Record<string, unknown>>();

	async function submit(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
		event.preventDefault();
		if (busy || !canExecute) return;
		const data = new FormData(event.currentTarget);
		const params: Record<string, unknown> = {};
		for (const field of form.fields ?? []) {
			const value = data.get(field.key);
			params[field.key] = field.type === 'number' ? Number(value) : value;
		}
		if (containerId) params['containerId'] = containerId;
		const targetId = envId;
		busy = true;
		output = undefined;
		await handleApiResultWithCallbacks({
			result: await tryCatch(pluginService.call(targetId, pluginId, form.method, params)),
			message: m.common_action_failed(),
			setLoadingState: (loading) => (busy = loading),
			onSuccess: (response) => {
				if (showPluginReply(response, m.common_action_failed(), targetId)) return;
				output = response;
				if (!Object.keys(form.results ?? {}).length) toast.success(m.common_success());
			}
		});
	}
</script>

<form class="space-y-5 rounded-xl border bg-card p-5 text-card-foreground" onsubmit={submit}>
	{#if !busy}
		<EnvironmentDestinationSelect
			variant="field"
			permission="plugins:execute"
			{environments}
			bind:value={
				() => envId,
				(value) => {
					picked = value;
					output = undefined;
				}
			}
		/>
	{/if}
	{#each form.fields ?? [] as field (field.key)}
		<div class="space-y-2">
			<Label for={prefix + field.key}>{field.label}</Label>
			<Input
				id={prefix + field.key}
				name={field.key}
				type={field.type}
				min={field.min}
				step={field.type === 'number' ? 'any' : undefined}
				required
				disabled={busy}
			/>
		</div>
	{/each}
	<ArcaneButton
		action="confirm"
		type="submit"
		customLabel={form.submit}
		aria-busy={busy}
		disabled={!canExecute}
		loading={busy}
	/>
	{#if output && form.results}
		<dl aria-live="polite" class="grid gap-4 border-t pt-4 sm:grid-cols-2">
			{#each Object.entries(form.results) as [key, label] (key)}
				<div class="min-w-0">
					<dt class="text-sm text-muted-foreground">{label}</dt>
					<dd class="text-xl font-semibold break-words tabular-nums">
						{String(output[key] ?? m.common_unavailable())}
					</dd>
				</div>
			{/each}
		</dl>
	{/if}
</form>
