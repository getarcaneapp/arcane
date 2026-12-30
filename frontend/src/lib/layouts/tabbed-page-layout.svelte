<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import * as Tabs from '@getarcaneapp/ui/tabs';
	import { cn } from '@getarcaneapp/ui/utils';
	import type { Snippet } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';

	import { TabBar, type TabItem } from '#lib/components/tab-bar/index.js';
	import { ArrowLeftIcon } from '#lib/icons/index.js';

	interface Props {
		backUrl?: string;
		backLabel?: string;
		tabItems: TabItem[];
		selectedTab: string;
		onTabChange: (value: string) => void;
		headerInfo: Snippet;
		headerActions?: Snippet;
		subHeader?: Snippet;
		tabContent: Snippet<[string]>;
		class?: string;
		showFloatingHeader?: boolean;
	}

	let {
		backUrl,
		backLabel,
		tabItems,
		selectedTab,
		onTabChange,
		headerInfo,
		headerActions,
		subHeader,
		tabContent,
		class: className = '',
		showFloatingHeader
	}: Props = $props();

	const shortViewport = new MediaQuery('max-height: 540px');
	let scrollTop = $state(0);
	const floatingHeaderVisible = $derived(showFloatingHeader ?? (!shortViewport.current && scrollTop > 100));
</script>

{#snippet fullHeader()}
	<div
		class={cn(
			'shrink-0 border-b transition-opacity duration-300',
			floatingHeaderVisible && 'pointer-events-none opacity-0'
		)}
		inert={floatingHeaderVisible || undefined}
		aria-hidden={floatingHeaderVisible || undefined}
	>
		<div class={['@container max-w-full', backUrl && 'px-4 pt-3']}>
			<div class={['flex items-start gap-3', backUrl && '@max-xl:flex-wrap']}>
				<div class={['flex max-w-7-10 min-w-0 items-start gap-2', backUrl && '@max-xl:contents']}>
					{#if backUrl}
						<ArcaneButton action="base" tone="ghost" href={backUrl}>
							<ArrowLeftIcon class="size-4" />
							{backLabel ?? ''}
						</ArcaneButton>
					{/if}
					<div class={['min-w-0', backUrl && '@max-xl:order-last @max-xl:w-full']}>
						{@render headerInfo()}
					</div>
				</div>
				{#if headerActions}
					<div class={['flex flex-1 basis-0 items-center justify-end gap-2', backUrl ? 'min-w-9' : 'min-w-fit']}>
						{@render headerActions()}
					</div>
				{/if}
			</div>

			{#if subHeader}
				{@render subHeader()}
			{/if}

			<div class="mt-4 -mb-px">
				<TabBar items={tabItems} onValueChange={onTabChange} />
			</div>
		</div>
	</div>
{/snippet}

<div class={cn('flex h-full min-h-0 flex-col', className)}>
	<Tabs.Root value={selectedTab} onValueChange={onTabChange} class="flex min-h-0 w-full flex-1 flex-col">
		{#if showFloatingHeader === false}
			{@render fullHeader()}
		{/if}

		{#if floatingHeaderVisible}
			<!-- A full-width, click-through strip centres the bubble. Positioning the bubble itself at
			     left-1/2 would cap its shrink-to-fit width at half the viewport. -->
			<div class="pointer-events-none fixed inset-x-4 top-4 z-(--arcane-z-page-floating) flex justify-center">
				<div
					class="bubble-shadow-lg pointer-events-auto max-w-full rounded-lg border border-border/50 bg-popover/90 px-4 py-3 backdrop-blur-md supports-backdrop-filter:bg-popover/80"
				>
					<div class="flex items-center gap-4">
						<div class="min-w-0">
							{@render headerInfo()}
						</div>
						{#if headerActions}
							<div class="h-4 w-px shrink-0 bg-border"></div>
							<div class="flex min-w-9 flex-1 basis-0 items-center justify-end gap-2">
								{@render headerActions()}
							</div>
						{/if}
					</div>
				</div>
			</div>
		{/if}

		<div
			class={['flex min-h-0 flex-1 flex-col overflow-y-auto', !backUrl && '-mx-2 px-2']}
			onscroll={(event) => (scrollTop = event.currentTarget.scrollTop)}
		>
			{#if showFloatingHeader !== false}
				{@render fullHeader()}
			{/if}
			<div class={['flex min-h-0 flex-1 flex-col py-4 pb-2', backUrl && 'px-1 sm:px-4']}>
				{@render tabContent(selectedTab)}
			</div>
		</div>
	</Tabs.Root>
</div>
