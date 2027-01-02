<script lang="ts">
	import * as DropdownMenu from '@getarcaneapp/ui/dropdown-menu';

	import { LayoutListIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	import { isUpdateAllLayout, updateAllLayout, updateAllLayouts } from './update-all-layout';
</script>

<DropdownMenu.Root>
	<DropdownMenu.Trigger title={m.layout_mode()} aria-label={m.layout_mode()}>
		{#snippet child({ props })}
			<button
				{...props}
				type="button"
				class="flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-muted"
			>
				<LayoutListIcon class="size-4" />
			</button>
		{/snippet}
	</DropdownMenu.Trigger>
	<DropdownMenu.Content align="end" class="min-w-48">
		<DropdownMenu.Group>
			<DropdownMenu.Label>{m.layout_mode()}</DropdownMenu.Label>
			<DropdownMenu.RadioGroup
				value={updateAllLayout.current}
				onValueChange={(value) => {
					if (isUpdateAllLayout(value)) updateAllLayout.current = value;
				}}
			>
				{#each updateAllLayouts as layout (layout.value)}
					<DropdownMenu.RadioItem value={layout.value}>{layout.label()}</DropdownMenu.RadioItem>
				{/each}
			</DropdownMenu.RadioGroup>
		</DropdownMenu.Group>
	</DropdownMenu.Content>
</DropdownMenu.Root>
