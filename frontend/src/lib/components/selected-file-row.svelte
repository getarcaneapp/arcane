<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { displaySize } from '@getarcaneapp/ui/file-drop-zone';

	import { CloseIcon } from '#lib/icons/index.js';

	let { file, disabled = false, onRemove }: { file: File; disabled?: boolean; onRemove: () => void } = $props();
</script>

<div class="flex min-w-0 items-center justify-between gap-2 rounded-lg border border-border bg-muted/50 p-3">
	<div class="flex min-w-0 flex-col">
		<span class="text-sm font-medium break-all">{file.name}</span>
		<span class="text-xs text-muted-foreground">{displaySize(file.size)}</span>
	</div>
	<ArcaneButton action="base" tone="ghost" size="icon" onclick={onRemove} {disabled} icon={CloseIcon} />
</div>
