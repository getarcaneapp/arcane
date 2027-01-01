import type { UserPreferences } from '@getarcaneapp/types';

import { m } from '#lib/paraglide/messages.js';
import { userPreferenceState } from '#lib/utils/user-preferences.js';

type UpdateAllLayout = NonNullable<UserPreferences['updateAllLayout']>;

export const updateAllLayout = userPreferenceState('updateAllLayout', 'classic');

export const updateAllLayouts: { value: UpdateAllLayout; label: () => string }[] = [
	{ value: 'classic', label: m.classic },
	{ value: 'list', label: m.update_all_layout_list },
	{ value: 'log', label: m.update_all_layout_log }
];

export function isUpdateAllLayout(value: string): value is UpdateAllLayout {
	return updateAllLayouts.some((layout) => layout.value === value);
}
