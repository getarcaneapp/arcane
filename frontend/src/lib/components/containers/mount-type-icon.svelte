<script module lang="ts">
	import { m } from '#lib/paraglide/messages.js';

	export function mountTypeLabel(type: string): string {
		if (type === 'bind') return m.containers_mount_type_bind();
		if (type === 'tmpfs') return m.containers_mount_type_tmpfs();
		if (type === 'volume') return m.containers_mount_type_volume();
		return type;
	}
</script>

<script lang="ts">
	import { FolderOpenIcon, TerminalIcon, VolumesIcon } from '#lib/icons/index.js';

	let { type }: { type: string } = $props();
</script>

{#if type === 'volume'}
	<div class="rounded-lg bg-purple/10 p-2"><VolumesIcon class="size-4 text-purple" /></div>
{:else if type === 'bind'}
	<div class="rounded-lg bg-info/10 p-2"><FolderOpenIcon class="size-4 text-info" /></div>
{:else}
	<div class="rounded-lg bg-warning/10 p-2"><TerminalIcon class="size-4 text-warning" /></div>
{/if}
