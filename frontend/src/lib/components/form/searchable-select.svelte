<script lang="ts">
	import { tick } from 'svelte';
	import type { FormEventHandler } from 'svelte/elements';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import type { Action, ArcaneButtonSize, ArcaneButtonTone } from '#lib/components/arcane-button/index.js';
	import * as Command from '#lib/components/ui/command/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { CheckIcon, ArrowDownIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { cn } from '#lib/utils.js';

	type SearchableSelectItem = {
		value: string;
		label: string;
		disabled?: boolean;
		hint?: string;
		selected?: boolean;
	};

	let {
		items,
		value = $bindable(),
		displayText,
		onSelect,
		oninput,
		isLoading,
		disableSearch = false,
		allowCustomValue = false,
		selectText = m.common_select_option(),
		emptyText = m.common_no_results_found(),
		closeOnSelect = true,
		triggerId,
		placeholder,
		disabled = false,
		action = 'base',
		tone,
		variant = 'outline',
		size = 'sm',
		showCheckboxes = true,
		limit = Infinity,
		class: className,
		'aria-describedby': ariaDescribedby,
		'aria-errormessage': ariaErrormessage
	}: {
		items: SearchableSelectItem[];
		value?: string;
		displayText?: string;
		oninput?: FormEventHandler<HTMLInputElement>;
		onSelect?: (value: string) => void;
		isLoading?: boolean;
		disableSearch?: boolean;
		allowCustomValue?: boolean;
		selectText?: string;
		emptyText?: string;
		closeOnSelect?: boolean;
		triggerId?: string;
		placeholder?: boolean;
		disabled?: boolean;
		action?: Action;
		tone?: ArcaneButtonTone;
		variant?: 'default' | 'destructive' | 'outline' | 'secondary' | 'ghost' | 'link';
		size?: ArcaneButtonSize;
		showCheckboxes?: boolean;
		limit?: number;
		class?: string;
		'aria-describedby'?: string;
		'aria-errormessage'?: string;
	} = $props();

	let open = $state(false);
	let searchText = $state('');
	const filteredItems = $derived.by(() => {
		if (disableSearch || !searchText) return items.slice(0, limit);
		const search = searchText.toLowerCase();
		const matches = items.filter((item) => item.label.toLowerCase().includes(search)).slice(0, limit);
		const custom = searchText.trim();
		if (allowCustomValue && custom && !items.some((item) => item.value === custom)) {
			matches.push({ value: custom, label: custom, hint: m.common_add() });
		}
		return matches;
	});

	const resolvedLabel = $derived.by(() => {
		if (displayText) return displayText;
		const match = items.find((item) => item.value === value);
		if (!match && allowCustomValue && value) return value;
		return match?.label ?? selectText;
	});

	const isPlaceholder = $derived.by(() => {
		if (placeholder !== undefined) return placeholder;
		if (displayText) return false;
		return !value;
	});

	const resolvedTone = $derived.by(() => {
		if (tone) return tone;
		switch (variant) {
			case 'ghost':
				return 'ghost';
			case 'link':
				return 'link';
			case 'destructive':
				return 'outline-destructive';
			case 'default':
				return 'outline-primary';
			case 'secondary':
				return 'outline';
			case 'outline':
			default:
				return 'outline';
		}
	});

	const isCompact = $derived(size === 'sm' || size === 'icon');

	function closeAndFocusTrigger() {
		if (!closeOnSelect) return;
		open = false;
		if (!triggerId) return;
		tick().then(() => {
			document.getElementById(triggerId)?.focus();
		});
	}
</script>

<Popover.Root
	bind:open={
		() => open,
		(value) => {
			open = value;
			if (value) searchText = '';
		}
	}
>
	<Popover.Trigger>
		{#snippet child({ props })}
			<ArcaneButton
				{action}
				tone={resolvedTone}
				{size}
				{...props}
				role="combobox"
				aria-expanded={open}
				aria-invalid={!!ariaErrormessage}
				aria-describedby={ariaDescribedby}
				aria-errormessage={ariaErrormessage}
				{disabled}
				id={triggerId}
				class={cn(
					'[&>span]:flex [&>span]:w-full [&>span]:items-center [&>span]:justify-between',
					isCompact && 'h-8 px-2.5 text-sm',
					isPlaceholder && 'text-muted-foreground',
					className
				)}
			>
				<span class="min-w-0 flex-1 truncate text-left">{resolvedLabel}</span>
				<ArrowDownIcon class="ml-2 size-3 shrink-0 opacity-50" />
			</ArcaneButton>
		{/snippet}
	</Popover.Trigger>
	<Popover.Content class="w-(--bits-popover-anchor-width)">
		<Command.Root shouldFilter={false}>
			{#if !disableSearch}
				<Command.Input placeholder={m.common_search()} bind:value={searchText} {oninput} />
			{/if}
			<Command.Empty>
				{#if isLoading}
					<div class="flex w-full justify-center">
						<Spinner class="size-4" />
					</div>
				{:else}
					{emptyText}
				{/if}
			</Command.Empty>
			<Command.List>
				<Command.Group>
					{#each filteredItems as item (item.value)}
						{@const isSelected = item.selected ?? item.value === value}
						<Command.Item
							value={item.value}
							disabled={item.disabled}
							onSelect={() => {
								if (item.disabled) return;
								if (value !== undefined) value = item.value;
								onSelect?.(item.value);
								closeAndFocusTrigger();
							}}
						>
							{#if showCheckboxes}
								<div
									class={cn(
										'flex size-4 shrink-0 items-center justify-center rounded-sm border border-primary',
										isSelected ? 'bg-primary text-primary-foreground' : 'opacity-50 [&_svg]:invisible'
									)}
								>
									<CheckIcon class="size-6 text-foreground" />
								</div>
							{:else}
								<CheckIcon class={cn('mr-2 size-4', isSelected ? 'opacity-100' : 'opacity-0')} />
							{/if}
							<span class={cn('min-w-0 flex-1 truncate', item.disabled && 'text-muted-foreground')} title={item.label}>
								{item.label}
							</span>
							{#if item.hint}
								<span class="ml-auto text-xs text-muted-foreground">{item.hint}</span>
							{/if}
						</Command.Item>
					{/each}
				</Command.Group>
			</Command.List>
		</Command.Root>
	</Popover.Content>
</Popover.Root>
