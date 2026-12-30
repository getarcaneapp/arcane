<script lang="ts">
	import type { ResolvedPathname } from '$app/types';
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as ArcaneTooltip from '@getarcaneapp/ui/arcane-tooltip';
	import * as ButtonGroup from '@getarcaneapp/ui/button-group';
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';
	import { Spinner } from '@getarcaneapp/ui/spinner';
	import { mergeProps } from 'bits-ui';

	import IfPermitted from '#lib/components/if-permitted.svelte';
	import {
		TerminalIcon,
		TemplateIcon,
		AddIcon,
		ArrowDownIcon as ChevronDown,
		GitBranchIcon
	} from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { templateBtnClass } from '#lib/utils/compose-flow.js';
	import { clickOnShortcut, type ShortcutKey } from '#lib/utils/navigation.js';

	interface Props {
		tooltipOpen: boolean | undefined;
		tooltipVisible: boolean;

		showCreateButton?: boolean;
		createDisabled: boolean;
		createLoading: boolean;
		createLabel?: string;
		createLoadingLabel: string;
		createShortcut?: ShortcutKey[];
		onCreate: () => void;

		itemsDisabled: boolean;
		showUseTemplate?: boolean;
		templateOpen: boolean;
		converterOpen: boolean;
		fromGitHref: ResolvedPathname;

		createTemplateDisabled: boolean;
		createTemplateLoading: boolean;
		onCreateTemplate: () => void;
		createTemplatePermission?: string;
	}

	let {
		tooltipOpen,
		tooltipVisible,
		showCreateButton = true,
		createDisabled,
		createLoading,
		createLabel,
		createLoadingLabel,
		createShortcut,
		onCreate,
		itemsDisabled,
		showUseTemplate = true,
		templateOpen = $bindable(),
		converterOpen = $bindable(),
		fromGitHref,
		createTemplateDisabled,
		createTemplateLoading,
		onCreateTemplate,
		createTemplatePermission
	}: Props = $props();
</script>

{#snippet createTemplateItem()}
	<DropdownMenu.Item disabled={createTemplateDisabled} onclick={onCreateTemplate}>
		{#if createTemplateLoading}
			<Spinner class="size-4" />
		{:else}
			<AddIcon class="size-4" />
		{/if}
		{m.templates_create_template()}
	</DropdownMenu.Item>
{/snippet}

<ButtonGroup.Root>
	{#if showCreateButton}
		<ArcaneTooltip.Root open={tooltipOpen}>
			<ArcaneTooltip.Trigger disabledChild={createDisabled || createLoading}>
				{#snippet child({ props })}
					{const triggerProps = $derived(mergeProps(props, { onclick: onCreate }))}
					<ArcaneButton
						{...triggerProps}
						action="create"
						tone="ghost"
						disabled={createDisabled}
						class={`${templateBtnClass} gap-2 rounded-r-none`}
						loading={createLoading}
						customLabel={createLabel}
						loadingLabel={createLoadingLabel}
						{@attach createShortcut && clickOnShortcut(createShortcut)}
					/>
				{/snippet}
			</ArcaneTooltip.Trigger>
			<ArcaneTooltip.Content class="max-w-70">
				{#if tooltipVisible}
					<p class="mb-1 text-sm font-medium">{m.compose_project_name_tooltip_title()}</p>
					<p class="text-xs text-muted-foreground">{m.compose_project_name_tooltip_description()}</p>
					<p class="mt-1.5 inline-block rounded-xl bg-muted px-1.5 py-0.5 font-mono text-xs">
						{m.compose_project_name_tooltip_example()}
					</p>
				{/if}
			</ArcaneTooltip.Content>
		</ArcaneTooltip.Root>
	{/if}

	<DropdownMenu.Root>
		<DropdownMenu.Trigger>
			{#snippet child({ props })}
				<ArcaneButton
					{...props}
					action="base"
					tone="ghost"
					class={`${templateBtnClass} -ml-px rounded-l-none px-2`}
					icon={ChevronDown}
				/>
			{/snippet}
		</DropdownMenu.Trigger>
		<DropdownMenu.Content align="end" class="min-w-55">
			<DropdownMenu.Group>
				{#if showUseTemplate}
					<DropdownMenu.Item disabled={itemsDisabled} onclick={() => (templateOpen = true)}>
						<TemplateIcon class="size-4" />
						{m.common_use_template()}
					</DropdownMenu.Item>
				{/if}
				<DropdownMenu.Item onclick={() => (converterOpen = true)}>
					<TerminalIcon class="size-4" />
					{m.compose_convert_from_docker_run()}
				</DropdownMenu.Item>
				<DropdownMenu.Item href={fromGitHref}>
					<GitBranchIcon class="size-4" />
					{m.git_from_git_repo()}
				</DropdownMenu.Item>
				{#if createTemplatePermission}
					<IfPermitted perm={createTemplatePermission}>
						<DropdownMenu.Separator />
						{@render createTemplateItem()}
					</IfPermitted>
				{:else}
					<DropdownMenu.Separator />
					{@render createTemplateItem()}
				{/if}
			</DropdownMenu.Group>
		</DropdownMenu.Content>
	</DropdownMenu.Root>
</ButtonGroup.Root>
