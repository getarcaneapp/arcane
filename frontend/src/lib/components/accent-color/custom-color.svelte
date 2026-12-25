<script lang="ts">
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import * as ResponsiveDialog from '#lib/components/ui/responsive-dialog/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { preventDefault } from '#lib/utils/settings.svelte.js';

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
	let customColorInput = $state('');

	function applyCustomColor() {
		if (!isValidColor(customColorInput)) return;
		onApply(customColorInput);
		open = false;
	}

	function isValidColor(color: string): boolean {
		const testElement = document.createElement('div');
		testElement.style.color = color;
		return testElement.style.color !== '';
	}

	function onOpenChange(newOpen: boolean) {
		if (!newOpen) {
			customColorInput = '';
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
						<Input id="custom-color-input" bind:value={customColorInput} placeholder="#3b82f6" class="mt-1 flex-1" />
					</div>
					<div
						class={{
							'mt-1 rounded-lg border-1 border-border bg-(--swatch) transition-all duration-200 ease-in-out': true,
							'h-9 w-9': isValidColor(customColorInput),
							'h-0 w-0': !isValidColor(customColorInput)
						}}
						style="--swatch: {customColorInput}"
					></div>
				</div>
			</div>
		</div>
	</form>

	{#snippet footer()}
		<ArcaneButton action="cancel" onclick={() => onOpenChange(false)} />
		<ArcaneButton
			action="confirm"
			type="submit"
			form={formId}
			disabled={!customColorInput || !isValidColor(customColorInput)}
			customLabel={m.apply()}
		/>
	{/snippet}
</ResponsiveDialog.Root>
