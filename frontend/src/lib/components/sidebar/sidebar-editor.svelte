<script lang="ts">
	import { onMount, tick } from 'svelte';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import type { NavigationAccess, NavigationItem } from '#lib/config/navigation-config.js';
	import { ArrowsUpDownIcon, CheckIcon, EyeOffIcon, EyeOnIcon, ResetIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import userStore from '#lib/stores/user-store.svelte.js';
	import {
		getSidebarSections,
		moveSidebarEntry,
		moveSidebarSection,
		saveSidebarSections,
		setSidebarEntriesHidden,
		type SidebarSection
	} from '#lib/utils/sidebar-layout.js';
	import { saveUserPreferences } from '#lib/utils/user-preferences.js';

	type Drag = { kind: 'section' | 'entry'; id: string; sectionId: string; before?: string };

	let { access, onDone }: { access: NavigationAccess; onDone: () => void } = $props();

	const sections = $derived(getSidebarSections(access));
	const visibleSections = $derived(
		sections
			.map((section) => ({
				...section,
				urls: section.entries.map((entry) => entry.url),
				entries: section.entries.filter((entry) => entry.shown.length > 0)
			}))
			.filter((section) => section.available || section.entries.length > 0)
	);
	const layout = $derived(userStore.current?.preferences?.sidebarLayout);
	const customized = $derived(Boolean(layout?.sections.length || layout?.hidden.length));

	let list = $state<HTMLElement | null>(null);
	let drag = $state.raw<Drag | null>(null);

	onMount(() => list?.querySelector<HTMLElement>('[data-sidebar-move]')?.focus());

	function apply(next: SidebarSection[]) {
		if (next !== sections) saveSidebarSections(next);
	}

	function startDrag(event: PointerEvent, next: Drag) {
		if (event.button !== 0) return;
		drag = next;
	}

	function firstBelow(elements: Iterable<HTMLElement>, y: number): HTMLElement | undefined {
		return [...elements].find((element) => {
			const rect = element.getBoundingClientRect();
			return rect.top + rect.height / 2 > y;
		});
	}

	function trackDrag(event: PointerEvent) {
		if (!drag || !list) return;
		const cards = [...list.querySelectorAll<HTMLElement>('[data-sidebar-section]')];
		if (drag.kind === 'section') {
			const next = firstBelow(cards, event.clientY);
			next?.querySelector('[data-sidebar-move]')?.scrollIntoView({ block: 'nearest' });
			drag = { ...drag, before: next?.dataset['sidebarSection'] };
			return;
		}
		const card = cards.findLast((element) => element.getBoundingClientRect().top <= event.clientY) ?? cards[0];
		const sectionId = card?.dataset['sidebarSection'];
		if (!card || !sectionId) return;
		const next = firstBelow(card.querySelectorAll<HTMLElement>('[data-sidebar-entry]'), event.clientY);
		next?.scrollIntoView({ block: 'nearest' });
		drag = { ...drag, sectionId, before: next?.dataset['sidebarEntry'] };
	}

	function endDrag() {
		if (!drag) return;
		const { kind, id, sectionId, before } = drag;
		drag = null;
		if (kind === 'section') apply(moveSidebarSection(sections, id, before));
		else apply(moveSidebarEntry(sections, id, sectionId, before));
	}

	function stepSection(index: number, id: string, up: boolean): SidebarSection[] {
		if (index === (up ? 0 : visibleSections.length - 1)) return sections;
		return moveSidebarSection(sections, id, visibleSections[up ? index - 1 : index + 2]?.id);
	}

	function stepEntry(sectionIndex: number, url: string, up: boolean): SidebarSection[] {
		const section = visibleSections[sectionIndex];
		if (!section) return sections;
		const index = section.entries.findIndex((entry) => entry.url === url);
		if (index !== (up ? 0 : section.entries.length - 1)) {
			return moveSidebarEntry(sections, url, section.id, section.entries[up ? index - 1 : index + 2]?.url);
		}
		const neighbor = visibleSections[up ? sectionIndex - 1 : sectionIndex + 1];
		if (!neighbor) return sections;
		return moveSidebarEntry(sections, url, neighbor.id, up ? undefined : neighbor.entries[0]?.url);
	}

	async function handleKeydown(event: KeyboardEvent, id: string, step: (up: boolean) => SidebarSection[]) {
		if (event.key !== 'ArrowUp' && event.key !== 'ArrowDown') return;
		event.preventDefault();
		apply(step(event.key === 'ArrowUp'));
		await tick();
		list?.querySelector<HTMLElement>(`[data-sidebar-move="${id}"]`)?.focus();
	}
</script>

<svelte:window onpointermove={trackDrag} onpointerup={endDrag} onpointercancel={() => (drag = null)} />

{#snippet dropLine(position: string)}
	<span class={['pointer-events-none absolute inset-x-0 z-10 h-0.5 rounded-full bg-primary', position]}></span>
{/snippet}

{#snippet row(options: {
	name: string;
	icon?: NavigationItem['icon'];
	target: Drag;
	urls: string[];
	hidden: boolean;
	step: (up: boolean) => SidebarSection[];
})}
	{const { name, icon: Icon, target, urls, hidden, step } = $derived(options)}
	{const dimmed = $derived(hidden || drag?.id === target.id)}
	<Sidebar.MenuButton
		data-sidebar-move={target.id}
		class="cursor-grab active:cursor-grabbing"
		aria-label={m.move_name({ name })}
		onpointerdown={(event) => startDrag(event, target)}
		onkeydown={(event) => handleKeydown(event, target.id, step)}
	>
		<ArrowsUpDownIcon class="touch-none text-muted-foreground" aria-hidden="true" />
		{#if Icon}
			<Icon class={dimmed ? 'opacity-50' : undefined} aria-hidden="true" />
		{/if}
		<span class={[!Icon && 'text-sm font-semibold text-muted-foreground', dimmed && 'opacity-50']}>{name}</span>
	</Sidebar.MenuButton>
	{#if urls.length > 0}
		<Sidebar.MenuAction
			type="button"
			aria-label={hidden ? m.show_name({ name }) : m.hide_name({ name })}
			title={hidden ? m.show_name({ name }) : m.hide_name({ name })}
			onclick={() => apply(setSidebarEntriesHidden(sections, urls, !hidden))}
		>
			{#if hidden}
				<EyeOffIcon aria-hidden="true" />
			{:else}
				<EyeOnIcon aria-hidden="true" />
			{/if}
		</Sidebar.MenuAction>
	{/if}
{/snippet}

<Sidebar.Content>
	<div bind:this={list} class={['relative flex flex-col gap-2', drag && 'cursor-grabbing select-none']}>
		{#each visibleSections as section, sectionIndex (section.id)}
			<Sidebar.Group data-sidebar-section={section.id}>
				{#if drag?.kind === 'section' && drag.before === section.id}
					{@render dropLine('-top-1')}
				{/if}
				<Sidebar.Menu>
					<Sidebar.MenuItem>
						{@render row({
							name: section.label,
							target: { kind: 'section', id: section.id, sectionId: section.id, before: section.id },
							urls: section.urls,
							hidden: section.entries.length > 0 && section.entries.every((entry) => entry.hidden),
							step: (up) => stepSection(sectionIndex, section.id, up)
						})}
					</Sidebar.MenuItem>
					{#each section.entries as entry (entry.url)}
						<Sidebar.MenuItem data-sidebar-entry={entry.url}>
							{#if drag?.kind === 'entry' && drag.before === entry.url}
								{@render dropLine('-top-0.5')}
							{/if}
							{@render row({
								name: entry.shown.map((item) => item.title).join(', '),
								icon: entry.shown[0]?.icon,
								target: { kind: 'entry', id: entry.url, sectionId: section.id, before: entry.url },
								urls: [entry.url],
								hidden: entry.hidden,
								step: (up) => stepEntry(sectionIndex, entry.url, up)
							})}
						</Sidebar.MenuItem>
					{/each}
				</Sidebar.Menu>
				{#if drag?.kind === 'entry' && drag.sectionId === section.id && !drag.before}
					{@render dropLine('-bottom-0.5')}
				{/if}
			</Sidebar.Group>
		{/each}
		{#if drag?.kind === 'section' && !drag.before}
			{@render dropLine('-bottom-1')}
		{/if}
	</div>
</Sidebar.Content>
<Sidebar.Footer>
	<div class="flex gap-2">
		<ArcaneButton
			action="base"
			tone="outline"
			class="flex-1"
			icon={ResetIcon}
			customLabel={m.common_reset()}
			disabled={!customized}
			onclick={() => void saveUserPreferences({ sidebarLayout: { sections: [], hidden: [] } })}
		/>
		<ArcaneButton action="base" class="flex-1" icon={CheckIcon} customLabel={m.common_done()} onclick={onDone} />
	</div>
</Sidebar.Footer>
