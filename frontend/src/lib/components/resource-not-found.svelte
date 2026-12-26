<script lang="ts">
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import { AlertIcon, ArrowLeftIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';

	let {
		resource,
		resourceListTitle,
		backHref,
		onRetry
	}: {
		resource: string;
		resourceListTitle: string;
		backHref: string;
		onRetry: () => void;
	} = $props();
</script>

<div class="flex h-full flex-1 flex-col items-center justify-center p-8">
	<Empty.Root class="flex-none">
		<Empty.Header>
			<Empty.Media>
				<AlertIcon class="size-16 text-destructive" aria-hidden="true" />
			</Empty.Media>
			<Empty.Title>{m.common_not_found_title({ resource })}</Empty.Title>
			<Empty.Description>{m.common_not_found_description({ resource: resource.toLowerCase() })}</Empty.Description>
		</Empty.Header>
		<Empty.Content>
			<div class="flex flex-wrap justify-center gap-3">
				<ArcaneButton action="base" href={backHref}>
					<ArrowLeftIcon class="size-4" />
					{m.common_back_to({ resource: resourceListTitle })}
				</ArcaneButton>
				<ArcaneButton action="refresh" customLabel={m.common_retry()} onclick={onRetry} />
			</div>
		</Empty.Content>
	</Empty.Root>
</div>
