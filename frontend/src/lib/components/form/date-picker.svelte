<script lang="ts">
	import { ArcaneButton } from '@getarcaneapp/ui/arcane-button';
	import { Calendar } from '@getarcaneapp/ui/calendar';
	import * as Popover from '@getarcaneapp/ui/popover';
	import { cn } from '@getarcaneapp/ui/utils';
	import { CalendarDate, type DateValue } from '@internationalized/date';
	import type { HTMLAttributes } from 'svelte/elements';

	import { CalendarIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { getLocale } from '#lib/paraglide/runtime.js';

	type Props = {
		value?: Temporal.PlainDate;
		id?: string;
		disabled?: boolean;
	} & HTMLAttributes<HTMLDivElement>;

	let { value = $bindable(undefined), id, disabled = false, ...restProps }: Props = $props();

	let open = $state(false);

	function toCalendarDate(date: Temporal.PlainDate): CalendarDate {
		return new CalendarDate(date.year, date.month, date.day);
	}

	const calendarDisplayDate = $derived(value ? toCalendarDate(value) : undefined);

	function handleCalendarInteraction(newDateValue?: DateValue) {
		if (newDateValue) {
			value = Temporal.PlainDate.from({ year: newDateValue.year, month: newDateValue.month, day: newDateValue.day });
		} else {
			value = undefined;
		}
		open = false;
	}

	function formatDate(date: Temporal.PlainDate): string {
		return date.toLocaleString(getLocale(), { dateStyle: 'long' });
	}
</script>

<div class="w-full" {...restProps}>
	<Popover.Root {open} onOpenChange={(nextOpen) => (open = nextOpen)}>
		<Popover.Trigger {id} class="w-full">
			{#snippet child({ props })}
				<ArcaneButton
					{...props}
					action="base"
					tone="outline"
					class={cn('w-full justify-start text-left font-normal', !value && 'text-muted-foreground')}
					aria-label={m.select_a_date()}
					icon={CalendarIcon}
					customLabel={value ? formatDate(value) : m.select_a_date()}
					{disabled}
				/>
			{/snippet}
		</Popover.Trigger>
		<Popover.Content class="w-auto" align="start">
			<Calendar
				type="single"
				value={calendarDisplayDate}
				onValueChange={handleCalendarInteraction}
				locale={getLocale()}
				initialFocus
			/>
		</Popover.Content>
	</Popover.Root>
</div>
