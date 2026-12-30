<script lang="ts">
	import type { ProjectExportOptions } from '@getarcaneapp/types';
	import * as Alert from '@getarcaneapp/ui/alert';
	import { Spinner } from '@getarcaneapp/ui/spinner';
	import type { Snippet } from 'svelte';

	import { AlertIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		options,
		error,
		children
	}: {
		options: ProjectExportOptions | null;
		error: string | null;
		children: Snippet<[ProjectExportOptions]>;
	} = $props();
</script>

{#if error}
	<Alert.Root variant="destructive">
		<AlertIcon class="size-4" />
		<Alert.Description>{error}</Alert.Description>
	</Alert.Root>
{:else if !options}
	<div class="flex items-center gap-2 text-sm text-muted-foreground">
		<Spinner class="size-4" />
		<span>{m.common_loading()}</span>
	</div>
{:else}
	{@render children(options)}
{/if}
