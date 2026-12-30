<script lang="ts">
	import { m } from '#lib/paraglide/messages.js';

	import ActionButton, { type ImageCropperActionButtonProps } from './image-cropper-action-button.svelte';
	import { useImageCropperTrigger } from './image-cropper-state.svelte.js';

	let {
		ref = $bindable(null),
		action = 'base',
		size = 'sm',
		customLabel = m.account_change_photo(),
		disabled = false,
		tone = undefined,
		class: className = undefined,
		onclick
	}: ImageCropperActionButtonProps = $props();

	const triggerState = useImageCropperTrigger();
</script>

<ActionButton
	bind:ref
	{action}
	{size}
	{tone}
	{customLabel}
	{disabled}
	class={className}
	{onclick}
	onAction={() => document.getElementById(triggerState.rootState.id)?.click()}
/>
