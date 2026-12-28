<!-- Originally From  https://github.com/pocket-id/pocket-id/blob/main/frontend/src/lib/components/form/form-input.svelte -->
<script lang="ts">
	import { Input } from '@getarcaneapp/ui/input';
	import { Label } from '@getarcaneapp/ui/label';
	import { Switch } from '@getarcaneapp/ui/switch';
	import { Textarea } from '@getarcaneapp/ui/textarea';
	import type { Snippet } from 'svelte';
	import type { HTMLAttributes } from 'svelte/elements';

	import DatePicker from '#lib/components/form/date-picker.svelte';
	import type { FormInput } from '#lib/types/ui/form.js';

	let {
		input = $bindable(),
		label,
		description,
		helpText,
		warningText,
		placeholder,
		disabled = false,
		type = 'text',
		step,
		rows = 3,
		children,
		autocomplete = 'off',
		...restProps
	}: HTMLAttributes<HTMLDivElement> & {
		input?: FormInput<string | boolean | number | Temporal.PlainDate | undefined>;
		label?: string;
		description?: string;
		helpText?: string;
		warningText?: string;
		placeholder?: string;
		disabled?: boolean;
		type?: 'text' | 'password' | 'email' | 'number' | 'checkbox' | 'date' | 'switch' | 'textarea';
		step?: HTMLInputElement['step'];
		rows?: number;
		children?: Snippet;
		autocomplete?: HTMLInputElement['autocomplete'];
	} = $props();

	const id = $derived(label?.toLowerCase().replaceAll(' ', '-'));
</script>

<div {...restProps}>
	{#if label}
		<Label class="mb-0" for={id}>{label}</Label>
	{/if}
	{#if description}
		<p class="mt-1 text-xs text-muted-foreground">{description}</p>
	{/if}
	<div class={label || description ? 'mt-2' : ''}>
		{#if children}
			{@render children()}
		{:else if input}
			{#if type === 'switch'}
				<Switch {id} bind:checked={input.value as boolean} {disabled} />
			{:else if type === 'textarea'}
				<Textarea {id} {placeholder} {rows} bind:value={input.value as string} {disabled} />
			{:else if type === 'date'}
				<DatePicker {id} bind:value={input.value as Temporal.PlainDate} {disabled} />
			{:else}
				<Input {id} {placeholder} {type} {step} bind:value={input.value} {disabled} {autocomplete} />
			{/if}
		{/if}
		{#if input?.error}
			<p class="mt-1 text-xs font-medium text-destructive">{input.error}</p>
		{/if}
		{#if helpText}
			<p class="mt-1 text-xs text-muted-foreground">{helpText}</p>
		{/if}
		{#if warningText}
			<p class="mt-1 text-xs font-semibold text-destructive">{warningText}</p>
		{/if}
	</div>
</div>
