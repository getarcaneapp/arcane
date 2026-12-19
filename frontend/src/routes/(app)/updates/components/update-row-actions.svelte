<script lang="ts">
	import type { Snippet } from 'svelte';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import IfPermitted from '#lib/components/if-permitted.svelte';
	import { UpdateIcon, FileTextIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		environmentId,
		hasReleaseNotes,
		onReleaseNotes,
		updateLabel,
		updating,
		onUpdate,
		extraPermissions = [],
		children
	}: {
		environmentId: string;
		hasReleaseNotes: boolean;
		onReleaseNotes: () => void;
		updateLabel: string;
		updating: boolean;
		onUpdate: () => void;
		extraPermissions?: string[];
		children?: Snippet;
	} = $props();
</script>

<IfPermitted perm={['image-updates:read', 'image-updates:apply', ...extraPermissions]} envId={environmentId}>
	<div class="flex items-center justify-end gap-1">
		{#if hasReleaseNotes}
			<IfPermitted perm="image-updates:read" envId={environmentId}>
				<ArcaneButton
					action="base"
					tone="ghost"
					size="icon"
					class="size-7"
					icon={FileTextIcon}
					customLabel={m.image_update_release_notes_button()}
					title={m.image_update_release_notes_button()}
					onclick={onReleaseNotes}
				/>
			</IfPermitted>
		{/if}

		<IfPermitted perm="image-updates:apply" envId={environmentId}>
			<ArcaneButton
				action="base"
				tone="ghost"
				size="icon"
				class="size-7"
				icon={UpdateIcon}
				customLabel={updateLabel}
				title={updateLabel}
				loading={updating}
				onclick={onUpdate}
			/>
		</IfPermitted>

		{@render children?.()}
	</div>
</IfPermitted>
