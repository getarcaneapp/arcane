<script lang="ts" module>
	import type { WithChildren, WithoutChildren } from 'bits-ui';
	import type { HTMLAnchorAttributes, HTMLButtonAttributes, MouseEventHandler } from 'svelte/elements';

	import type { IconType } from '#lib/icons/index.js';
	import type { ShortcutKey } from '#lib/utils/navigation.js';

	import type { ArcaneButtonSize, Action, ArcaneButtonHoverEffect, ActionConfig, ArcaneButtonTone } from './variants';

	export type ArcaneButtonPropsWithoutHTML = WithChildren<{
		ref?: HTMLElement | null;
		action: Action;
		size?: ArcaneButtonSize;
		tone?: ArcaneButtonTone;
		hoverEffect?: ArcaneButtonHoverEffect;
		loading?: boolean;
		showLabel?: boolean;
		customLabel?: string;
		loadingLabel?: string;
		icon?: IconType | null;
		shortcut?: ShortcutKey[];
		onClickPromise?: (
			e: MouseEvent & {
				currentTarget: EventTarget & HTMLButtonElement;
			}
		) => Promise<void>;
	}>;

	export type ArcaneAnchorElementProps = ArcaneButtonPropsWithoutHTML &
		WithoutChildren<Omit<HTMLAnchorAttributes, 'href' | 'type'>> & {
			href: HTMLAnchorAttributes['href'];
			type?: never;
			disabled?: HTMLButtonAttributes['disabled'];
		};

	export type ArcaneButtonElementProps = ArcaneButtonPropsWithoutHTML &
		WithoutChildren<Omit<HTMLButtonAttributes, 'type' | 'href'>> & {
			type?: HTMLButtonAttributes['type'];
			href?: never;
			disabled?: HTMLButtonAttributes['disabled'];
		};

	export type ArcaneButtonProps = ArcaneAnchorElementProps | ArcaneButtonElementProps;
</script>

<script lang="ts">
	import { mergeProps, Tooltip } from 'bits-ui';
	import type { Attachment } from 'svelte/attachments';
	import { on } from 'svelte/events';

	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import { cn } from '#lib/utils.js';
	import { matchesShortcutEvent } from '#lib/utils/navigation.js';

	import { buttonTooltip } from './button-tooltip.svelte';
	import { arcaneButtonVariants, actionConfigs } from './variants';

	void arcaneButtonVariants;

	let {
		ref = $bindable(null),
		action,
		size = 'default',
		tone = undefined,
		hoverEffect = undefined,
		href = undefined,
		type = 'button',
		loading = false,
		disabled = false,
		showLabel = true,
		customLabel = undefined,
		loadingLabel = undefined,
		icon = undefined,
		shortcut = undefined,
		tabindex = 0,
		onclick,
		onClickPromise,
		class: className,
		role,
		title,
		'aria-label': ariaLabel,
		children,
		...rest
	}: ArcaneButtonProps = $props();

	let config = $derived(actionConfigs[action] as ActionConfig);
	let displayLabel = $derived(customLabel ?? config.defaultLabel?.());
	let displayLoadingLabel = $derived(loadingLabel ?? config.loadingLabel?.() ?? m.common_processing());
	let isIconOnlyButton = $derived(size === 'icon' || !showLabel);

	let accessibleName = $derived.by(() => {
		if (ariaLabel !== undefined || !isIconOnlyButton) return ariaLabel;
		return (!children && displayLabel) || title || undefined;
	});

	// Icon-only buttons show their name; `title` overrides it. A button already wrapped in a tooltip keeps that one.
	let hasOwnTooltip = $derived('data-tooltip-trigger' in rest);
	let tooltipText = $derived.by(() => {
		if (hasOwnTooltip) return undefined;
		return title ?? (isIconOnlyButton ? accessibleName : undefined);
	});

	// Native `disabled` blocks hover and focus, which would hide the tooltip. Submit and menu triggers rely on it, so they keep it.
	let isDisabled = $derived(!!disabled || loading);
	let isSoftDisabled = $derived(isDisabled && !!tooltipText && !href && type !== 'submit' && !rest['aria-haspopup']);

	let IconComponent = $derived(icon === null ? null : (icon ?? config.IconComponent));

	// The shortcut clicks the button, so disabled and loading block it and hidden buttons (inactive tabs) ignore it.
	function clickOnShortcut(keys: ShortcutKey[]): Attachment<HTMLElement> {
		return (node) =>
			on(window, 'keydown', (event) => {
				if (event.defaultPrevented || userStore.current?.preferences?.keyboardShortcutsEnabled === false) return;
				if (!matchesShortcutEvent(keys, event) || !node.checkVisibility()) return;
				event.preventDefault();
				node.click();
			});
	}
</script>

<Tooltip.Trigger tether={buttonTooltip} payload={tooltipText ?? ''} disabled={!tooltipText} id={rest.id ?? undefined}>
	{#snippet child({ props })}
		<svelte:element
			this={href ? 'a' : 'button'}
			{...mergeProps(props, rest as Record<string, unknown>)}
			data-disabled={rest['data-disabled']}
			title={hasOwnTooltip ? title : undefined}
			aria-describedby={
				[rest['aria-describedby'], tooltipText !== accessibleName && props['aria-describedby']]
					.filter(Boolean)
					.join(' ') || undefined
			}
			data-slot="arcane-button"
			data-action={action}
			type={href ? undefined : type}
			href={href && !disabled ? href : undefined}
			disabled={href ? undefined : isDisabled && !isSoftDisabled}
			aria-disabled={href ? disabled : isSoftDisabled || undefined}
			role={href && disabled ? 'link' : role}
			tabindex={href && disabled ? -1 : tabindex}
			class={cn(
				'relative',
				arcaneButtonVariants({ tone: tone ?? config.tone, size, hoverEffect }),
				isSoftDisabled &&
					'aria-disabled:pointer-events-auto aria-disabled:cursor-not-allowed aria-disabled:active:scale-100',
				className
			)}
			aria-label={accessibleName}
			bind:this={ref}
			{@attach shortcut && clickOnShortcut(shortcut)}
			onclick={async (e: MouseEvent & { currentTarget: EventTarget & HTMLElement }) => {
				if (isSoftDisabled) {
					e.preventDefault();
					e.stopPropagation();
					// Touch has no hover, so a tap shows why the button is unavailable.
					buttonTooltip.open(props['id'] as string);
					return;
				}
				// Closes the tooltip on Enter or Space; a pointer press already closed it.
				(props['onclick'] as MouseEventHandler<HTMLElement>)(e);
				(onclick as MouseEventHandler<HTMLElement> | null | undefined)?.(e);
				if (type === undefined) return;
				if (onClickPromise) {
					loading = true;
					await onClickPromise(e as MouseEvent & { currentTarget: EventTarget & HTMLButtonElement });
					loading = false;
				}
			}}
		>
			{#if type !== undefined && loading}
				<div
					class="absolute inset-0 flex items-center justify-center rounded-inherit bg-background/80"
					aria-hidden="true"
				>
					<Spinner class="size-4" />
				</div>
				<span class="sr-only">{m.common_loading_label({ label: displayLoadingLabel })}</span>
			{/if}

			<span class={cn('flex items-center gap-2 transition-opacity duration-150', loading && 'opacity-0')}>
				{#if IconComponent}
					<IconComponent class="size-4" />
				{/if}
				{#if !isIconOnlyButton && displayLabel}
					{displayLabel}
				{/if}
				{@render children?.()}
			</span>
		</svelte:element>
	{/snippet}
</Tooltip.Trigger>
