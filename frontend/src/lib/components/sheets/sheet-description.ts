import { m } from '#lib/paraglide/messages.js';
import { formatRelativeTime, type InstantInput } from '#lib/utils/formatting.js';

export function describeExisting(
	parts: (string | null | undefined)[],
	createdAt: InstantInput,
	updatedAt: InstantInput
): string {
	return [
		...parts,
		`${m.common_created()} ${formatRelativeTime(createdAt) || m.common_unknown()}`,
		`${m.common_updated()} ${formatRelativeTime(updatedAt) || m.common_unknown()}`
	]
		.filter(Boolean)
		.join(' · ');
}
