<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Input } from '@getarcaneapp/ui/input';
	import { Label } from '@getarcaneapp/ui/label';
	import * as ResponsiveDialog from '@getarcaneapp/ui/responsive-dialog';
	import { z } from 'zod/v4';

	import { m } from '#lib/paraglide/messages.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';

	let {
		open = $bindable(false),
		title = m.custom_accent_color(),
		onApply
	}: {
		open: boolean;
		title?: string;
		onApply: (color: string) => void;
	} = $props();

	const formId = $props.id();
	// The formats the backend stores: hex, a named color, or one of these functions.
	const colorPattern = /^(?:#[0-9a-fA-F]{3,8}|[a-zA-Z]+|(?:rgb|rgba|hsl|hsla|oklch|oklab)\([0-9a-zA-Z%. ,/-]{1,64}\))$/;
	const schema = z.object({
		color: z
			.string()
			.trim()
			.regex(colorPattern)
			.refine((color) => CSS.supports('color', color))
	});
	const form = createForm(schema, { color: '' });
	const validation = $derived(schema.safeParse(form.data()));

	function applyCustomColor() {
		const data = form.validate();
		if (!data) return;
		onApply(data.color);
		open = false;
	}

	function onOpenChange(newOpen: boolean) {
		if (!newOpen) {
			form.reset();
		}
		open = newOpen;
	}
</script>

<ResponsiveDialog.Root
	bind:open
	{onOpenChange}
	{title}
	description={m.custom_accent_color_description()}
	contentClass="sm:max-w-md"
>
	<form id={formId} class="pb-2" onsubmit={preventDefault(applyCustomColor)}>
		<div class="space-y-4">
			<div>
				<Label for="custom-color-input">{m.color_value()}</Label>
				<div class="flex items-center gap-2">
					<div class="w-full">
						<Input
							id="custom-color-input"
							bind:value={form.inputs.color.value}
							placeholder="#3b82f6"
							class="mt-1 flex-1"
						/>
					</div>
					<div
						class={{
							'mt-1 rounded-lg border-1 border-border bg-(--swatch) transition-all duration-200 ease-in-out': true,
							'h-9 w-9': validation.success,
							'h-0 w-0': !validation.success
						}}
						style:--swatch={validation.data?.color}
					></div>
				</div>
			</div>
		</div>
	</form>

	{#snippet footer()}
		<ArcaneButton action="cancel" onclick={() => onOpenChange(false)} />
		<ArcaneButton action="confirm" type="submit" form={formId} disabled={!validation.success} customLabel={m.apply()} />
	{/snippet}
</ResponsiveDialog.Root>
