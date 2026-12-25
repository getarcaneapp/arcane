<script lang="ts">
	import type { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import TextInputWithLabel from '#lib/components/form/text-input-with-label.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import { AddIcon, CloseIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { TelegramDestination } from '#lib/types/ui/notification.js';

	let {
		destinations = $bindable([]),
		errors,
		disabled = false
	}: {
		destinations: TelegramDestination[];
		errors?: z.core.$ZodErrorTree<TelegramDestination[]>;
		disabled?: boolean;
	} = $props();

	function addDestination() {
		destinations.push({ chatId: '', topicId: '' });
	}

	function removeDestination(index: number) {
		destinations.splice(index, 1);
	}
</script>

<SettingsRow
	label={m.notifications_telegram_destinations_label()}
	description={m.notifications_telegram_destinations_help()}
	error={errors?.errors[0]}
	layout="wide"
>
	{#snippet children({ describedBy, errorId })}
		{#each destinations as destination, index (destination)}
			<div class="flex flex-col gap-2 sm:flex-row sm:items-start sm:gap-3">
				<div class="flex-1">
					<TextInputWithLabel
						id={`telegram-chat-id-${index}`}
						value={destination.chatId}
						onChange={(value) => (destination.chatId = value)}
						label={m.notifications_telegram_chat_id_label()}
						placeholder={m.notifications_telegram_chat_id_placeholder()}
						error={errors?.items?.[index]?.properties?.chatId?.errors[0]}
						{disabled}
						aria-describedby={describedBy}
						aria-errormessage={errorId}
					/>
				</div>
				<div class="flex-1">
					<TextInputWithLabel
						id={`telegram-topic-id-${index}`}
						value={destination.topicId}
						onChange={(value) => (destination.topicId = value)}
						label={m.notifications_telegram_topic_id_label()}
						placeholder={m.notifications_telegram_topic_id_placeholder()}
						error={errors?.items?.[index]?.properties?.topicId?.errors[0]}
						{disabled}
						aria-describedby={describedBy}
						aria-errormessage={errorId}
					/>
				</div>
				<ArcaneButton
					action="base"
					tone="ghost"
					size="icon"
					onclick={() => removeDestination(index)}
					disabled={disabled || destinations.length <= 1}
					aria-label={m.common_remove()}
					class="shrink-0 self-end text-destructive hover:text-destructive sm:mt-7 sm:self-auto"
					icon={CloseIcon}
				/>
			</div>
		{/each}
		<ArcaneButton
			action="base"
			tone="outline"
			onclick={addDestination}
			{disabled}
			class="w-fit"
			icon={AddIcon}
			customLabel={m.notifications_telegram_add_destination()}
		/>
	{/snippet}
</SettingsRow>
