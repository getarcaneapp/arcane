<script lang="ts">
	import type { Snippet } from 'svelte';

	import * as Card from '#lib/components/ui/card/index.js';
	import type { IconType } from '#lib/icons/index.js';

	interface Props {
		id?: string;
		icon: IconType;
		title: string;
		description?: string;
		empty: boolean;
		emptyMessage: string;
		emptyIcon?: IconType;
		children: Snippet;
		footer?: Snippet;
	}

	let { id, icon, title, description, empty, emptyMessage, emptyIcon: EmptyIcon, children, footer }: Props = $props();
</script>

<Card.Root {id}>
	<Card.Header {icon}>
		<div class="flex flex-col space-y-1.5">
			<Card.Title>
				<h2>{title}</h2>
			</Card.Title>
			{#if description}
				<Card.Description>{description}</Card.Description>
			{/if}
		</div>
	</Card.Header>
	<Card.Content>
		{#if empty}
			<div class="rounded-lg border border-dashed py-12 text-center text-muted-foreground">
				{#if EmptyIcon}
					<div class="mx-auto mb-4 flex size-16 items-center justify-center rounded-full bg-muted/30">
						<EmptyIcon class="size-6" />
					</div>
				{/if}
				<div class="text-sm">{emptyMessage}</div>
			</div>
		{:else}
			{@render children()}
		{/if}
		{@render footer?.()}
	</Card.Content>
</Card.Root>
